package handler

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const opsForwardIncompleteKey = "ops_openai_forward_incomplete"

// One trace per HTTP request. A planned retry can actually route to a different
// account. Keep that score pending until we know which accounts were abandoned.
type openAIRetryTrace struct {
	rules   upstreamRuleBudget
	ctx     *gin.Context
	start   int
	event   *service.OpsUpstreamErrorEvent
	pending map[int64]openAIPendingFailure
	// When a rule denies rotation, scheduler fallback from an ineligible
	// same-account retry target must not silently send to a different account.
	strictRetry *openAIPendingFailure
}

type openAIPendingFailure struct {
	account *service.Account
	model   string
	failure *service.UpstreamFailoverError
}

func (t *openAIRetryTrace) begin(c *gin.Context, account *service.Account) {
	t.ctx = c
	t.strictRetry = nil
	if t.event != nil {
		t.event.Decision.NextAccountID = account.ID
		service.PublishOpsAttempts(c)
		t.event = nil
	}
	// A fresh attempt supersedes the previous outcome for this account.
	delete(t.pending, account.ID)
	t.start = len(service.OpsAttemptEvents(c))
}

func (t *openAIRetryTrace) rejectRetryAlternate(selection *service.AccountSelectionResult, err error) *service.UpstreamFailoverError {
	p := t.strictRetry
	if p == nil || (err == nil && selection != nil && selection.Account != nil && selection.Account.ID == p.account.ID) {
		return nil
	}
	if release := selectionReleaseFunc(selection); release != nil {
		release()
	}
	if t.event != nil {
		t.event.Decision.Action = "stop"
		t.event.Decision.RuleDecision = "retry_account_unavailable"
	}
	return p.failure
}

func (t *openAIRetryTrace) forwarded(c *gin.Context, account *service.Account, result *service.OpenAIForwardResult, err error) {
	t.rules.completed = err == nil
	if service.GetOpsCyberPolicy(c) != nil {
		return
	}
	incomplete := err != nil || (result != nil && result.ClientDisconnect) || !result.SucceededForScheduling()
	if incomplete || t.pending != nil || t.start > 0 {
		c.Set(opsForwardIncompleteKey, incomplete)
	}
	if err == nil {
		return
	}
	var failure *service.UpstreamFailoverError
	if !errors.As(err, &failure) || failure == nil || (result != nil && result.ImageCount > 0) {
		return
	}
	t.event = service.OpsFailoverEvent(c, t.start, account, failure)
}

func (t *openAIRetryTrace) track(account *service.Account, model string, failure *service.UpstreamFailoverError) {
	// The account policy may have just parsed Retry-After from the response.
	if t.event != nil {
		t.event.Decision.RetryAfterMs = failure.UpstreamRetryAfter.Milliseconds()
	}
	if !failure.ShouldReportAccountScheduleFailure() || failure.Reason == service.OpenAIAlphaSearchRejectedReason {
		return
	}
	if t.pending == nil {
		t.pending = make(map[int64]openAIPendingFailure)
	}
	t.pending[account.ID] = openAIPendingFailure{account, model, failure}
}

type openAIScheduleReporter interface {
	ReportOpenAIAccountScheduleResult(*service.Account, string, bool, *int, ...error) bool
}

// Explicit switches exclude this account from future selection. Report at once
// so normal health breaker timing is preserved, including when the pool runs out.
func (t *openAIRetryTrace) abandon(reporter openAIScheduleReporter, id int64) {
	if p, ok := t.pending[id]; ok {
		delete(t.pending, id)
		reporter.ReportOpenAIAccountScheduleResult(p.account, p.model, false, nil, p.failure)
	}
}

func (t *openAIRetryTrace) finish(c *gin.Context, reporter openAIScheduleReporter) {
	defer t.rules.finish(c)
	if c.Request.Context().Err() != nil {
		if t.event != nil {
			t.event.Decision.Action = "canceled"
		}
		return
	}
	for id := range t.pending {
		t.abandon(reporter, id)
	}
}

func retryCause(f *service.UpstreamFailoverError) string {
	switch {
	case f.Reason != "":
		return string(f.Reason)
	case f.RequestScopedTransient:
		return "request_transient"
	case f.IsCredentialFailure():
		return "account_auth"
	case f.RetryableOnSameAccount:
		return "retry_exhausted"
	default:
		return "upstream_error"
	}
}

func retryLogFields(account *service.Account, f *service.UpstreamFailoverError, count, limit int, delay, budget time.Duration) []zap.Field {
	return appendUpstreamRetryAfterField([]zap.Field{
		zap.Int64("account_id", account.ID), zap.Int("upstream_status", f.StatusCode),
		zap.Int("retry_limit", limit), zap.Int("retry_count", count),
		zap.Duration("retry_delay", delay), zap.Duration("retry_budget_remaining", budget),
	}, f)
}

func (t *openAIRetryTrace) wait(ctx context.Context, c *gin.Context, log *zap.Logger, name string, selection *service.AccountSelectionResult, f *service.UpstreamFailoverError, count, limit int) bool {
	delay := sameAccountRetryDelayFor(f, count)
	budget := sameAccountRetryBudgetRemaining(f)
	limit = sameAccountRetryLogLimit(f, limit)
	if ev := t.event; ev != nil {
		d := ev.Decision
		d.Action, d.RetryCount, d.RetryLimit = "retry", count, limit
		if d.RuleID != "" {
			d.RuleDecision = "same_account_retry"
		}
		d.DelayMs, d.BudgetMs = delay.Milliseconds(), budget.Milliseconds()
		if !ev.SkipMonitoring {
			fields := retryLogFields(selection.Account, f, count, limit, delay, budget)
			if d.RuleID != "" {
				fields = append(fields, zap.String("rule_id", d.RuleID), zap.String("rule_name", d.RuleName), zap.String("rule_source", d.RuleSource), zap.String("decision", d.RuleDecision))
			}
			log.Warn(name, append(fields, zap.String("upstream_summary", ev.Message))...)
		}
	}
	service.PublishOpsAttempts(c)
	if rule := f.UpstreamRule; rule != nil && rule.Source == "built_in" &&
		(rule.Action == "return" || (rule.MaxSwitches > 0 && t.rules.counts[rule.Source+":"+rule.ID] >= rule.MaxSwitches)) {
		t.strictRetry = &openAIPendingFailure{account: selection.Account, failure: f}
	}
	service.SetOpenAIAccountRetryTarget(ctx, selection, f.AccountRetryConfigured || t.strictRetry != nil)
	if !waitForAccountRetry(ctx, c, delay) {
		if t.event != nil {
			t.event.Decision.Action = "canceled"
		}
		c.Set(opsForwardIncompleteKey, true)
		return false
	}
	return true
}

func (t *openAIRetryTrace) switching(log *zap.Logger, name string, fields []zap.Field, f *service.UpstreamFailoverError, count, limit int) {
	ev := t.event
	if ev == nil || ev.SkipMonitoring {
		return
	}
	ev.Decision.Action = "switch"
	ev.Decision.SwitchCount, ev.Decision.MaxSwitches = count, limit
	if ev.Reason == "" {
		ev.Reason = retryCause(f)
	}
	service.PublishOpsAttempts(t.ctx)
	log.Warn(name, append(fields, zap.String("switch_reason", ev.Reason), zap.String("upstream_summary", ev.Message))...)
}
