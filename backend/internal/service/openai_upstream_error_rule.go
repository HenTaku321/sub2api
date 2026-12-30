package service

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

func (e *UpstreamFailoverError) HasCustomUpstreamRule() bool {
	return e != nil && e.UpstreamRule != nil && e.UpstreamRule.Source != "built_in"
}

// Pin one immutable snapshot to the client request, including protocol
// fallbacks and subsequent attempts on a different account.
func (s *OpenAIGatewayService) openAIHTTPRuleSnapshot(c *gin.Context) *upstreamErrorRuleSet {
	const key = "openai_http_rule_snapshot"
	if s == nil || s.settingService == nil {
		return nil
	}
	if c != nil {
		if v, ok := c.Get(key); ok {
			return v.(*upstreamErrorRuleSet)
		}
	}
	set := s.settingService.upstreamRules.current.Load()
	if c != nil {
		c.Set(key, set)
	}
	return set
}

// Only real upstream HTTP errors enter this function. Eligibility and health
// handling stay with the forwarding path; the handler enforces the switch
// budget *after* any allowed same-account retries.
func (s *OpenAIGatewayService) withBuiltInHTTPRule(c *gin.Context, account *Account, failure *UpstreamFailoverError, secondary bool) *UpstreamFailoverError {
	if account == nil || account.Platform != PlatformOpenAI || failure == nil || failure.UpstreamRule != nil || failure.StatusCode < 400 || failure.StatusCode > 599 {
		return failure
	}
	body := failure.ResponseBody
	id := builtInOpenAIHTTPRuleID(account, failure.StatusCode, extractUpstreamErrorMessage(body), body, failure, secondary)
	failure.UpstreamRule = builtInUpstreamRule(s.openAIHTTPRuleSnapshot(c), id).match()
	return failure
}

// handleErrorResponse is also used for synthetic compact errors. Only the
// real HTTP callers opt into classifying its secondary failover.
func (s *OpenAIGatewayService) handleHTTPErrorResponse(ctx context.Context, resp *http.Response, c *gin.Context, account *Account, requestBody []byte, model string) (*OpenAIForwardResult, error) {
	result, err := s.handleErrorResponse(ctx, resp, c, account, requestBody, model)
	if failure, ok := err.(*UpstreamFailoverError); ok {
		return result, s.withBuiltInHTTPRule(c, account, failure, true)
	}
	return result, err
}

// Call only for real upstream HTTP errors after the protocol's cyber check,
// before any retry, protocol fallback or account-health side effect. In-band
// HTTP 200 stream errors and WebSocket events do not go through this path.
func (s *OpenAIGatewayService) applyUpstreamErrorRule(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, body []byte, models ...string) *UpstreamFailoverError {
	if resp.StatusCode < 400 || resp.StatusCode > 599 || account == nil || account.Platform != PlatformOpenAI {
		return nil
	}
	set := s.openAIHTTPRuleSnapshot(c)
	if set == nil || len(set.rules) == 0 || protectedOpenAIHTTPRule(account, resp.StatusCode, body, models...) {
		return nil
	}
	body = s.redactAgentIdentitySensitiveBody(ctx, account, body)
	rule, message := set.match(getOpenAIGroupIDFromContext(c), account.ID, resp.StatusCode, body)
	if rule == nil {
		return nil
	}
	// Request-filtered recovery has its own destination and replay admission.
	// A custom switch cannot turn an unrecognized or ineligible signal into
	// an ordinary replay across the account pool.
	if rule.Action == "switch" && resp.StatusCode == http.StatusBadRequest && isOpenAIRequestFiltered(body) {
		if _, native := ctx.Value(requestFilteredKey{}).(bool); !native || s.OpenAIRequestFilteredHost(account) == "" || !s.requestFilteredSignal(c, body) {
			return nil
		}
	}
	// The original 400 override deliberately bypasses health processing.
	// New statuses override routing only, not credential/limit/model state.
	if resp.StatusCode != http.StatusBadRequest {
		images := OpenAIImagesEndpointFromContext(ctx)
		switch {
		case images && account.Type == AccountTypeAPIKey && isOpenAIImagesInsufficientBalance(body):
			s.coolOpenAIImagesInsufficientBalance(ctx, account)
		case images && account.IsOpenAIOAuthLike() && isOpenAIImagesMainModelError(resp.StatusCode, body):
			// Main model failures must not cool the image model.
		default:
			s.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, body, firstRequestedModel(models))
		}
	}
	errType := "invalid_request_error"
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		errType = "authentication_error"
	case http.StatusForbidden:
		errType = "permission_error"
	case http.StatusNotFound:
		errType = "not_found_error"
	case http.StatusTooManyRequests:
		errType = "rate_limit_error"
	default:
		if resp.StatusCode >= 500 {
			errType = "server_error"
		}
	}
	payload := openAIPassthroughClientErrorPayload(account, body, errType, message, "Upstream rejected the request")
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
