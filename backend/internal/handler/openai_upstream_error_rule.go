package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// One budget per client request, shared by all accounts and keyed by source and ID.
type upstreamRuleBudget struct {
	counts    map[string]int
	last      *zap.Logger
	completed bool
}

// Called only after retry eligibility, replay safety and any same-account
// retry window have been resolved. A refused switch consumes no budget.
func (t *openAIRetryTrace) allowSwitch(log *zap.Logger, account *service.Account, failure *service.UpstreamFailoverError, total, maxSwitches int, guard func() string) bool {
	decision := t.rules.decide(log, account.ID, failure, total, maxSwitches, guard)
	if failure.UpstreamRule != nil && t.event != nil {
		t.event.Decision.RuleDecision = decision
	}
	return decision == "switch"
}

func (h *OpenAIGatewayHandler) allowAccountSwitch(t *openAIRetryTrace, log *zap.Logger, account *service.Account, failure *service.UpstreamFailoverError, total, maxSwitches int, oauth *service.OpenAIOAuth429FailoverState) bool {
	return t.allowSwitch(log, account, failure, total, maxSwitches, func() string {
		if oauth != nil && h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failure, total+1, oauth) {
			return "oauth_limit"
		}
		return ""
	})
}

// The guard holds existing per-path limits. Do not invoke it for an otherwise
// blocked switch: it can update request-local routing state.
func (b *upstreamRuleBudget) decide(log *zap.Logger, accountID int64, failure *service.UpstreamFailoverError, total, maxSwitches int, guard func() string) string {
	rule := failure.UpstreamRule
	var key, decision string
	if rule != nil {
		key = rule.Source + ":" + rule.ID
	}
	switch {
	case rule != nil && rule.Source == "built_in" && rule.Action == "return":
		decision = "disabled"
	case !failure.ShouldRetryNextAccount() || (rule != nil && rule.Action == "return"):
		decision = "return"
	case total >= maxSwitches:
		decision = "gateway_limit"
	case rule != nil && rule.MaxSwitches > 0 && b.counts[key] >= rule.MaxSwitches:
		decision = "rule_limit"
	}
	if decision == "" && guard != nil {
		decision = guard()
	}
	if decision == "" {
		decision = "switch"
	}
	if rule == nil {
		return decision
	}
	if decision == "switch" {
		if b.counts == nil {
			b.counts = make(map[string]int)
		}
		b.counts[key]++
	}
	b.last = log.With(
		zap.String("rule_source", rule.Source),
		zap.String("rule_id", rule.ID),
		zap.String("rule_name", rule.Name),
		zap.Int64("account_id", accountID),
		zap.Int("upstream_status", failure.StatusCode),
		zap.Int("rule_switches", b.counts[key]),
		zap.String("decision", decision),
	)
	b.last.Info("openai.upstream_error_rule_matched")
	return decision
}

func (b *upstreamRuleBudget) finish(c *gin.Context) {
	if b.last == nil {
		return
	}
	outcome := "error"
	if b.completed {
		outcome = "completed"
	} else if c.Request != nil && c.Request.Context().Err() != nil {
		outcome = "canceled"
	}
	b.last.Info("openai.upstream_error_rule_result", zap.String("outcome", outcome), zap.Int("client_status", c.Writer.Status()))
}

func upstreamRuleClientError(f *service.UpstreamFailoverError) (int, string) {
	status := f.ClientStatusCode
	if status < 400 || status > 599 {
		status = 400
	}
	switch status {
	case 401:
		return status, "authentication_error"
	case 403:
		return status, "permission_error"
	case 404:
		return status, "not_found_error"
	case 429:
		return status, "rate_limit_error"
	}
	if status >= 500 {
		return status, "api_error"
	}
	return status, "invalid_request_error"
}
