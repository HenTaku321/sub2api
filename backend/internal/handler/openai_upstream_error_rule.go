package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// One budget per client request, shared by all accounts but keyed by rule ID.
type upstreamRuleBudget struct {
	counts    map[string]int
	last      *zap.Logger
	completed bool
}

func (b *upstreamRuleBudget) allow(log *zap.Logger, accountID int64, failure *service.UpstreamFailoverError, total, maxSwitches int) bool {
	rule := failure.UpstreamRule
	if rule == nil {
		return failure.ShouldRetryNextAccount()
	}
	if b.counts == nil {
		b.counts = make(map[string]int)
	}
	decision := "switch"
	switch {
	case !failure.ShouldRetryNextAccount():
		decision = "return"
	case total >= maxSwitches:
		decision = "gateway_limit"
	case rule.MaxSwitches > 0 && b.counts[rule.ID] >= rule.MaxSwitches:
		decision = "rule_limit"
	default:
		b.counts[rule.ID]++
	}
	b.last = log.With(
		zap.String("rule_id", rule.ID),
		zap.String("rule_name", rule.Name),
		zap.Int64("account_id", accountID),
		zap.Int("upstream_status", failure.StatusCode),
		zap.Int("rule_switches", b.counts[rule.ID]),
		zap.String("decision", decision),
	)
	b.last.Info("openai.upstream_error_rule_matched")
	return decision == "switch"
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
