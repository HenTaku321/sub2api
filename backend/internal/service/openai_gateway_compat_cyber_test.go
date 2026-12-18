package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAICyberPolicyStopsTokenEstimationAndEmbeddingFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const warning = `{"error":{"code":"cyber_policy","message":"Policy blocked: input_tokens not found","misalignment":"private review"}}`
	for _, tc := range []struct {
		name, endpoint, body string
		status               int
	}{
		{"input_tokens", "/v1/responses/input_tokens", `{"model":"gpt-5.4","input":"hello"}`, 404},
		{"count_tokens", "/v1/messages/count_tokens", `{"model":"gpt-5.4","max_tokens":1024,"messages":[{"role":"user","content":"hello"}]}`, 404},
		{"embeddings_rate_limit", "/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello"}`, 429},
		{"embeddings_error", "/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello"}`, 503},
		{"embeddings_json", "/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello"}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := newOpenAIRejectedFieldTestResponse(tc.status, warning)
			response.Header.Set("Retry-After", "20")
			upstream := &httpUpstreamRecorder{resp: response}
			svc := newOpenAIRejectedFieldTestService(upstream)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.endpoint, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			var err error
			switch tc.endpoint {
			case "/v1/responses/input_tokens":
				err = svc.ForwardResponsesInputTokens(c.Request.Context(), c, compatCyberOAuthAccount(), []byte(tc.body))
			case "/v1/messages/count_tokens":
				err = svc.ForwardCountTokensAsAnthropic(c.Request.Context(), c, compatCyberOAuthAccount(), []byte(tc.body), "")
			case "/v1/embeddings":
				var result *OpenAIForwardResult
				result, err = svc.ForwardEmbeddings(c.Request.Context(), c, newOpenAIRejectedFieldTestAccount(), []byte(tc.body), "")
				require.Nil(t, result)
			}
			require.ErrorIs(t, err, errOpenAICyberPolicyForwarded)
			require.Len(t, upstream.bodies, 1)
			mark := GetOpsCyberPolicy(c)
			require.NotNil(t, mark)
			require.Equal(t, tc.status, mark.UpstreamStatus)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Empty(t, rec.Header().Get("Retry-After"))
			require.Equal(t, 1, strings.Count(rec.Body.String(), "Policy blocked"))
			require.NotContains(t, rec.Body.String(), "private review")
			require.False(t, gjson.Get(rec.Body.String(), "input_tokens").Exists())
		})
	}
}

func TestOpenAICyberPolicyStopsAllResponsesRetries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const warning = `{"error":{"code":"cyber_policy","message":"prompt_cache_breakpoint is not supported on this model. Policy blocked","misalignment":"private review"}}`
	const event = `{"type":"error","error":{"code":"cyber_policy","message":"Policy blocked"},"usage":{"input_tokens":3}}`
	const late = `{"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","message":"try again"}}}`
	for _, mode := range []string{"native", "passthrough"} {
		for _, tc := range []struct {
			name    string
			status  int
			payload string
			stream  bool
		}{
			{"blocked", 403, `{"message":"该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session"}`, false},
			{"plain", 503, "Cyber warning", false},
			{"message_sse", 200, "data: " + `{"error":{"message":"Cyber warning"}}` + "\n\ndata: " + late + "\n\n", true},
			{"field_repair", 400, warning, false},
			{"rate_limit", 429, warning, false},
			{"proxy_error", 503, warning, false},
			{"json_success_wrapper", 200, warning, false},
			{"json_during_stream", 200, warning, true},
			{"untyped_sse", 200, "data: " + warning + "\n\ndata: " + late + "\n\n", true},
			{"untyped_buffered_sse", 200, "data: " + warning + "\n\ndata: " + late + "\n\n", false},
			{"buffered_sse", 200, "data: " + event + "\n\ndata: " + late + "\n\n", false},
			{"streaming_sse", 200, "data: " + event + "\n\ndata: " + late + "\n\n", true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				response := newOpenAIRejectedFieldTestResponse(tc.status, tc.payload)
				response.Header.Set("Retry-After", "20")
				if strings.HasPrefix(tc.payload, "data:") {
					response.Header.Set("Content-Type", "text/event-stream")
				}
				upstream := &httpUpstreamRecorder{responses: []*http.Response{response, newOpenAIRejectedFieldTestResponse(200, "{}")}}
				account := newOpenAIRejectedFieldTestAccount()
				account.Extra["openai_passthrough"] = mode == "passthrough"
				account.Credentials["pool_mode"] = true
				account.Credentials["pool_mode_retry_count"] = float64(3)
				account.Credentials["pool_mode_retry_status_codes"] = []any{float64(400), float64(429), float64(503)}
				body := []byte(`{"model":"gpt-5.5","input":"hi","prompt_cache_breakpoint":true,"stream":false}`)
				if tc.stream {
					body = bytes.Replace(body, []byte("false"), []byte("true"), 1)
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				result, err := newOpenAIRejectedFieldTestService(upstream).Forward(context.Background(), c, account, body)
				require.Error(t, err)
				require.Nil(t, result)
				var failover *UpstreamFailoverError
				require.False(t, errors.As(err, &failover))
				require.Len(t, upstream.bodies, 1)
				mark := GetOpsCyberPolicy(c)
				require.NotNil(t, mark)
				require.Equal(t, tc.status, mark.UpstreamStatus)
				if tc.name == "blocked" || tc.name == "plain" || tc.name == "message_sse" {
					require.False(t, mark.IsPolicyHit())
					require.NotContains(t, rec.Body.String(), "try again")
					if tc.name == "blocked" {
						require.Equal(t, 403, rec.Code)
						require.Contains(t, rec.Body.String(), "网络安全")
					} else {
						require.Contains(t, rec.Body.String(), "Cyber warning")
					}
					return
				}
				require.Contains(t, rec.Body.String(), "cyber_policy")
				require.Equal(t, 1, strings.Count(rec.Body.String(), "Policy blocked"))
				require.NotContains(t, rec.Body.String(), "private review")
				require.NotContains(t, rec.Body.String(), "try again")
				if !tc.stream {
					require.Equal(t, http.StatusBadRequest, rec.Code)
					require.Empty(t, rec.Header().Get("Retry-After"))
					require.Equal(t, "cyber_policy", gjson.Get(rec.Body.String(), "error.code").String())
				}
			})
		}
	}
}

// compatCyberOAuthAccount 是 compat cyber 测试共用的 OAuth 账号。
func compatCyberOAuthAccount() *Account {
	return &Account{
		ID:          1,
		Name:        "openai-oauth",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Concurrency: 1,
		Credentials: map[string]any{
			"access_token":       "oauth-token",
			"chatgpt_account_id": "chatgpt-acc",
		},
	}
}

// compatCyberUpstreamSSE 构造上游 responses SSE：response.created 后 response.failed(cyber_policy)。
func compatCyberUpstreamSSE() string {
	return strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_cyber","model":"gpt-5.5","status":"in_progress","output":[]}}`,
		"",
		`event: response.failed`,
		`data: {"type":"response.failed","response":{"id":"resp_cyber","object":"response","model":"gpt-5.5","status":"failed","output":[],"error":{"code":"cyber_policy","message":"flagged for cyber policy"}}}`,
		"",
	}, "\n")
}

func compatCyberUpstreamRecorder() *httpUpstreamRecorder {
	return &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "x-request-id": []string{"rid_cyber"}},
		Body:       io.NopCloser(strings.NewReader(compatCyberUpstreamSSE())),
	}}
}

// C-1: chat completions 非流式客户端（buffered 路径）cyber 命中——不 failover、标记已设、
// 以 chat 错误格式回写、丢弃 result（使 handler 落入 tokens=0 免费用量行而非 RecordUsage 扣费）。
func TestForwardAsChatCompletions_BufferedCyberPolicyNoFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"gpt-5.5","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	svc := &OpenAIGatewayService{httpUpstream: compatCyberUpstreamRecorder()}

	result, err := svc.ForwardAsChatCompletions(context.Background(), c, compatCyberOAuthAccount(), body, "", "gpt-5.5")
	require.Error(t, err)
	require.Nil(t, result, "cyber must drop result so handler writes tokens=0 free row, not RecordUsage")
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr), "cyber must NOT trigger failover")
	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark, "cyber mark must be set for handler-side recording")
	require.Equal(t, "cyber_policy", mark.Code)
	require.True(t, c.Writer.Written(), "cyber error must be written to client (passthrough)")
}

// I-1: chat completions 流式客户端 cyber 命中——result 必须被丢弃（返回 nil），
// 使 handler forwardErrored 分支走 tokens=0 免费行，而非 RecordUsage(CyberBlocked) 扣费。
func TestForwardAsChatCompletions_StreamCyberPolicyDropsResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"gpt-5.5","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	svc := &OpenAIGatewayService{httpUpstream: compatCyberUpstreamRecorder()}

	result, err := svc.ForwardAsChatCompletions(context.Background(), c, compatCyberOAuthAccount(), body, "", "gpt-5.5")
	require.Error(t, err)
	require.Nil(t, result, "cyber must drop result so handler does not bill via RecordUsage")
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr), "cyber must NOT trigger failover")
	require.NotNil(t, GetOpsCyberPolicy(c), "cyber mark must be set")
	require.Contains(t, rec.Body.String(), "data: [DONE]", "stream must terminate with [DONE]")
}

// anthropic 非流式客户端（buffered 路径）cyber 命中——不 failover、标记已设、以 anthropic 错误格式回写、丢弃 result。
func TestForwardAsAnthropic_BufferedCyberPolicyNoFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"gpt-5.5","max_tokens":1024,"messages":[{"role":"user","content":"hi"}],"stream":false}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	svc := &OpenAIGatewayService{httpUpstream: compatCyberUpstreamRecorder()}

	result, err := svc.ForwardAsAnthropic(context.Background(), c, compatCyberOAuthAccount(), body, "", "gpt-5.5")
	require.Error(t, err)
	require.Nil(t, result, "cyber must drop result so handler writes tokens=0 free row")
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr), "cyber must NOT trigger failover")
	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark, "cyber mark must be set")
	require.Equal(t, "cyber_policy", mark.Code)
	require.True(t, c.Writer.Written(), "anthropic cyber error must be written to client")
	require.Contains(t, rec.Body.String(), `"type":"error"`, "must use anthropic error envelope")
}

// anthropic 流式客户端 cyber 命中——不 failover、标记已设、下发 anthropic SSE error 事件、丢弃 result。
func TestForwardAsAnthropic_StreamCyberPolicyNoFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"gpt-5.5","max_tokens":1024,"messages":[{"role":"user","content":"hi"}],"stream":true}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	svc := &OpenAIGatewayService{httpUpstream: compatCyberUpstreamRecorder()}

	result, err := svc.ForwardAsAnthropic(context.Background(), c, compatCyberOAuthAccount(), body, "", "gpt-5.5")
	require.Error(t, err)
	require.Nil(t, result, "cyber must drop result so handler does not bill via RecordUsage")
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr), "cyber must NOT trigger failover")
	require.NotNil(t, GetOpsCyberPolicy(c), "cyber mark must be set")
	require.Contains(t, rec.Body.String(), "event: error", "must emit anthropic SSE error event")
}

func TestOpenAICyberPolicyRedactionAcrossProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const message = "Policy blocked at compat.example for acct-test (owner@example.test)"
	const masked = "Policy blocked at [upstream] for [redacted] ([redacted])"
	const rejection = `{"code":"cyber_policy","message":"` + message + `","misalignment":"private review"}`
	const bare = `{"type":"error","error":` + rejection + `}`
	const failed = `{"type":"response.failed","response":{"id":"resp_123","status":"failed","error":` + rejection + `}}`
	for _, tc := range []struct{ name, setting, want string }{
		{"default", "", masked}, {"enabled", "true", masked}, {"disabled", "false", message},
	} {
		for _, path := range []string{"http", "messages", "chat", "sse", "sse_bare", "passthrough", "passthrough_bare", "ws_handshake", "ws_stream", "ws_buffered"} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				svc := newOpenAIRejectedFieldTestService(nil)
				account := newOpenAIRejectedFieldTestAccount()
				if strings.HasPrefix(path, "ws_") && path != "ws_handshake" {
					svc, account = newSafetyReviewForwardV2Service(t, failed)
					account.Credentials["base_url"] = "https://compat.example"
				}
				account.Credentials["chatgpt_account_id"] = "acct-test"
				account.Credentials["email"] = "owner@example.test"
				if tc.setting != "" {
					repo := &openAIFastPolicyRepoStub{values: map[string]string{SettingKeyCyberPolicyRedactionEnabled: tc.setting}}
					svc.settingService = NewSettingService(repo, svc.cfg)
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)
				ctx := c.Request.Context()
				switch path {
				case "http", "messages", "chat":
					c.Header("Retry-After", "20")
					if path == "http" {
						require.True(t, svc.writeOpenAICyberPolicyResponse(c, account, 429, []byte(bare)))
					} else {
						writer := writeAnthropicError
						if path == "chat" {
							writer = writeChatCompletionsError
						}
						require.True(t, svc.writeOpenAICompatCyberPolicyResponse(c, account, 429, []byte(bare), writer))
					}
					require.Equal(t, http.StatusBadRequest, rec.Code)
					require.Empty(t, rec.Header().Get("Retry-After"))
					require.Equal(t, masked, c.GetString(OpsUpstreamErrorMessageKey))
				case "ws_handshake":
					require.True(t, svc.relayOpenAICyberPolicyHTTPError(c, account, 503, []byte(bare), func(payload []byte) error {
						_, err := rec.Write(payload)
						return err
					}))
				case "ws_stream", "ws_buffered":
					c.Request.Header.Set("User-Agent", "codex_cli_rs/0.98.0")
					body := `{"model":"gpt-5.1","stream":` + strconv.FormatBool(path == "ws_stream") + `,"input":"hello"}`
					_, _ = svc.Forward(ctx, c, account, []byte(body))
				default:
					frame := failed
					if strings.HasSuffix(path, "_bare") {
						account.Type = AccountTypeOAuth
						frame = bare
					}
					resp := newOpenAIRejectedFieldTestResponse(200, "data: "+frame+"\n\n")
					resp.Header.Set("Content-Type", "text/event-stream")
					if strings.HasPrefix(path, "passthrough") {
						_, _ = svc.handleStreamingResponsePassthrough(ctx, resp, c, account, time.Now(), "gpt-5.1", "gpt-5.1")
					} else {
						_, _ = svc.handleStreamingResponse(ctx, resp, c, account, time.Now(), "gpt-5.1", "gpt-5.1")
					}
					require.Contains(t, rec.Body.String(), "response.failed")
				}
				mark := GetOpsCyberPolicy(c)
				require.NotNil(t, mark)
				require.Equal(t, message, mark.Message)
				require.Contains(t, rec.Body.String(), tc.want)
				require.NotContains(t, rec.Body.String(), "private review")
				require.Equal(t, 1, strings.Count(rec.Body.String(), "Policy blocked"))
			})
		}
	}
}

func TestOpenAICyberPolicyRedactionScope(t *testing.T) {
	account := newOpenAIRejectedFieldTestAccount()
	account.Credentials["access_token"] = "dummy-token"
	repo := &fakeSettingRepo{vals: map[string]string{SettingKeyCyberPolicyRedactionEnabled: "false"}}
	svc := &OpenAIGatewayService{settingService: NewSettingService(repo, &config.Config{})}
	const raw = `{"type":"error","code":"cyber_policy","message":"blocked at compat.example sk-test dummy-token ?key=private"}`
	payload := []byte(raw)
	got := svc.sanitizeOpenAICyberPolicyPayloadForClient(nil, account, payload)
	require.Equal(t, "blocked at compat.example [redacted] [redacted] ?key=***", gjson.GetBytes(got, "message").String())
	require.Equal(t, raw, string(payload))
	nonCyber := bytes.Replace(payload, []byte("cyber_policy"), []byte("rate_limit_exceeded"), 1)
	require.Equal(t, nonCyber, svc.sanitizeOpenAICyberPolicyPayloadForClient(nil, account, nonCyber))
}
