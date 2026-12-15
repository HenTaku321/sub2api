package service

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Call only for real upstream HTTP errors after the protocol's cyber check,
// before any retry, protocol fallback or account-health side effect. In-band
// HTTP 200 stream errors and WebSocket events do not go through this path.
func (s *OpenAIGatewayService) applyUpstreamErrorRule(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, body []byte) *UpstreamFailoverError {
	if resp.StatusCode != http.StatusBadRequest || account == nil || account.Platform != PlatformOpenAI || s == nil || s.settingService == nil {
		return nil
	}
	set := s.settingService.upstreamRules.current.Load()
	if set == nil || len(set.rules) == 0 {
		return nil
	}
	body = s.redactAgentIdentitySensitiveBody(ctx, account, body)
	rule, message := set.match(getOpenAIGroupIDFromContext(c), account.ID, body)
	if rule == nil {
		return nil
	}
	payload := openAIPassthroughClientErrorPayload(account, body, "invalid_request_error", message, "Upstream rejected the request")
	failure := &UpstreamFailoverError{
		StatusCode: resp.StatusCode, ResponseBody: body, ResponseHeaders: resp.Header.Clone(),
		Reason: "openai_upstream_error_rule", Scope: GatewayFailureScopeRequest,
		NextAccountAction: NextAccountRetry, UpstreamRule: rule,
		ClientStatusCode: resp.StatusCode, ClientMessage: payload["message"], OpenAIClientError: payload,
	}
	if rule.Action == "return" || ctx.Err() != nil {
		failure.NextAccountAction = NextAccountStop
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
		UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: resp.Header.Get("x-request-id"),
		Kind: "http_error", Reason: string(failure.Reason), Message: failure.ClientMessage, Detail: rule.Name + " (" + rule.Action + ")",
	})
	return failure
}
