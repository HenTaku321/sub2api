package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// opsCyberPolicyKey 在 gin context 中携带 cyber_policy 命中标记。
// 由 gateway 服务层在检测到上游 error.code=="cyber_policy" 时设置，
// handler 在 Forward 返回后读取以触发风控记录、邮件与 tokens=0 用量行。
const opsCyberPolicyKey = "ops_cyber_policy"

// errOpenAICyberPolicyForwarded 表示 cyber_policy 已按当前端点格式透传给客户端
// （error 已写出/下发）。compat 路径 ForwardAsChatCompletions / ForwardAsAnthropic 出口
// 据此丢弃 result 并返回该哨兵，使 handler 落入 tokens=0 免费用量行（对齐 /v1/responses），
// 既不计费、也不 failover、不重复写响应。
var errOpenAICyberPolicyForwarded = errors.New("openai cyber_policy forwarded to client")

// CyberPolicyMark 记录一次 cyber_policy 硬阻断的上游证据。
type CyberPolicyMark struct {
	Code           string // 固定 "cyber_policy"
	Message        string // 上游 error.message
	Body           string // 上游 response.failed / 400 原始 body（已截断；未脱敏，ops_error 落库由 sanitizeErrorBodyForStorage、风控日志由 redactContentModerationSecrets 统一脱敏）
	UpstreamStatus int    // 上游 HTTP 状态（流式=200，非流式=400）
	UpstreamInTok  int    // 上游已报 input tokens（如有）
	UpstreamOutTok int    // 上游已报 output tokens（如有）
}

// MarkOpsCyberPolicy 记录 cyber 标记；首个写入生效，后续忽略（同一 turn 只记一次）。
// WS 多轮场景由 handler 在每个 turn 结束后调用 ClearOpsCyberPolicy 重置。
func MarkOpsCyberPolicy(c *gin.Context, mark CyberPolicyMark) {
	if c == nil {
		return
	}
	if GetOpsCyberPolicy(c) != nil {
		return
	}
	mark.Code = "cyber_policy"
	mark.Message = strings.TrimSpace(mark.Message)
	mark.Body = strings.TrimSpace(mark.Body)
	c.Set(opsCyberPolicyKey, &mark)
}

// GetOpsCyberPolicy 返回 cyber 标记，未命中（或已被 Clear）返回 nil。
func GetOpsCyberPolicy(c *gin.Context) *CyberPolicyMark {
	if c == nil {
		return nil
	}
	if v, ok := c.Get(opsCyberPolicyKey); ok {
		if m, ok := v.(*CyberPolicyMark); ok && m != nil {
			return m
		}
	}
	return nil
}

// ClearOpsCyberPolicy 清除 cyber 标记（typed-nil 覆盖；gin context 无并发安全的
// 删除原语，Set 走内部锁，与异步 GetOpsCyberPolicy 不构成 data race）。
// 仅 WS 多轮路径在 turn 收尾调用；HTTP 单请求路径不调用（context 随请求销毁，
// 且中间件 shouldSkipOpsErrorLogForCyber 依赖标记防双写）。
// WS 路径 clear 发生在中间件收尾之前，连接响应状态为 101，不触发中间件 status>=400
// 落库分支，故无双写/漏写。
func ClearOpsCyberPolicy(c *gin.Context) {
	if c == nil {
		return
	}
	c.Set(opsCyberPolicyKey, (*CyberPolicyMark)(nil))
}

// detectOpenAICyberPolicy 精确识别 cyber_policy（对齐 codex api_bridge.rs:145 /
// sse/responses.rs:529）。命中返回 (true, "cyber_policy", message)。
func detectOpenAICyberPolicy(payload []byte) (bool, string, string) {
	for _, prefix := range []string{"error.", "response.error.", ""} {
		if !strings.EqualFold(strings.TrimSpace(gjson.GetBytes(payload, prefix+"code").String()), "cyber_policy") {
			continue
		}
		msg := strings.TrimSpace(gjson.GetBytes(payload, prefix+"message").String())
		if msg == "" {
			msg = extractOpenAISSEErrorMessage(payload)
		}
		return true, "cyber_policy", msg
	}
	return false, "", ""
}

func markOpenAICyberPolicyEvent(c *gin.Context, payload []byte, upstreamStatus int, usage *OpenAIUsage) bool {
	hit, code, message := detectOpenAICyberPolicy(payload)
	if !hit {
		return false
	}
	mark := CyberPolicyMark{
		Code:           code,
		Message:        message,
		Body:           truncateString(string(payload), 4096),
		UpstreamStatus: upstreamStatus,
	}
	if usage == nil {
		if parsed, ok := extractOpenAIUsageFromJSONBytes(payload); ok {
			usage = &parsed
		}
	}
	if usage != nil {
		mark.UpstreamInTok = usage.InputTokens
		mark.UpstreamOutTok = usage.OutputTokens
	}
	MarkOpsCyberPolicy(c, mark)
	return true
}

func openAICyberClientMessage(account *Account, message string) string {
	if msg := sanitizeOpenAIPassthroughClientErrorText(account, message); msg != "" {
		return msg
	}
	return "Request blocked by upstream cyber-security policy"
}

func markCCStreamCyberPolicy(c *gin.Context, payload string, status int, usage *OpenAIUsage) bool {
	// Skip normal token deltas, but accept flat errors without an "error" envelope.
	return strings.Contains(payload, `"code"`) && markOpenAICyberPolicyEvent(c, []byte(payload), status, usage)
}

// Some relays answer a streaming request with a single JSON error instead of
// SSE. Only accept a complete, structured policy rejection as an extra frame.
func bareOpenAICyberWarning(line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") || !strings.Contains(line, `"code"`) || !gjson.Valid(line) {
		return false
	}
	hit, _, _ := detectOpenAICyberPolicy([]byte(line))
	return hit
}

func extractOpenAIStreamDataLine(line string) (string, bool) {
	if data, ok := extractOpenAISSEDataLine(line); ok {
		return data, true
	}
	if bareOpenAICyberWarning(line) {
		return strings.TrimSpace(line), true
	}
	return "", false
}

func writeOpenAICompatCyberPolicyResponse(c *gin.Context, account *Account, status int, body []byte, writeError compatErrorWriter) bool {
	if !markOpenAICyberPolicyEvent(c, body, status, nil) {
		return false
	}
	mark := GetOpsCyberPolicy(c)
	msg := openAICyberClientMessage(account, mark.Message)
	setOpsUpstreamError(c, status, msg, truncateString(mark.Body, 2048))
	c.Writer.Header().Del("Retry-After")
	writeError(c, http.StatusBadRequest, "invalid_request_error", msg)
	return true
}

// A proxy may wrap a policy rejection in a retryable 429/5xx or a successful
// SSE transport. Keep that status for ops only. Never expose review details,
// retry headers or arbitrary upstream fields to a different downstream user.
func writeOpenAICyberPolicyResponse(c *gin.Context, account *Account, status int, payload []byte) bool {
	if !markOpenAICyberPolicyEvent(c, payload, status, nil) {
		return false
	}
	writeMarkedOpenAICyberPolicyResponse(c, account, GetOpsCyberPolicy(c))
	return true
}

func writeMarkedOpenAICyberPolicyResponse(c *gin.Context, account *Account, mark *CyberPolicyMark) {
	msg := openAICyberClientMessage(account, mark.Message)
	setOpsUpstreamError(c, mark.UpstreamStatus, msg, truncateString(mark.Body, 2048))
	MarkResponseCommitted(c)
	StopOpenAIImagesJSONKeepaliveCommitted(c)
	if StopOpenAICompactSSEKeepaliveCommitted(c) || gatewaySSEStarted(c) {
		writeOpenAICompactSSEFailureWithCode(c, http.StatusBadRequest, mark.Code, msg)
		return
	}
	writeOpenAIPassthroughErrorHeaders(c.Writer.Header(), nil)
	c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
		"type": "invalid_request_error", "code": mark.Code, "message": msg,
	}})
}

// HTTP bridge and failed WebSocket handshakes share the same client event.
func relayOpenAICyberPolicyHTTPError(c *gin.Context, account *Account, status int, payload []byte, write func([]byte) error) bool {
	if !markOpenAICyberPolicyEvent(c, payload, status, nil) {
		return false
	}
	mark := GetOpsCyberPolicy(c)
	event, _ := json.Marshal(gin.H{
		"type": "error", "sequence_number": 0, "status": http.StatusBadRequest,
		"error": gin.H{"type": "invalid_request_error", "code": mark.Code, "message": openAICyberClientMessage(account, mark.Message)},
	})
	if write(event) == nil {
		markOpenAIWSClientVisibleFailure(c, "error", event)
	}
	return true
}
