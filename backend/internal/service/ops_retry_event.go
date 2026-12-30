package service

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
	"github.com/gin-gonic/gin"
)

// OpsRetryDecision records intent. Only a subsequent Forward can confirm NextAccountID.
type OpsRetryDecision struct {
	RuleID        string `json:"rule_id,omitempty"`
	RuleName      string `json:"rule_name,omitempty"`
	RuleSource    string `json:"rule_source,omitempty"`
	RuleDecision  string `json:"rule_decision,omitempty"`
	Action        string `json:"action"`
	RetryCount    int    `json:"retry_count,omitempty"`
	RetryLimit    int    `json:"retry_limit,omitempty"`
	DelayMs       int64  `json:"delay_ms,omitempty"`
	BudgetMs      int64  `json:"budget_ms,omitempty"`
	RetryAfterMs  int64  `json:"retry_after_ms,omitempty"`
	SwitchCount   int    `json:"switch_count,omitempty"`
	MaxSwitches   int    `json:"max_switches,omitempty"`
	NextAccountID int64  `json:"next_account_id,omitempty"`
}

func OpsAttemptEvents(c *gin.Context) []*OpsUpstreamErrorEvent {
	v, _ := c.Get(OpsUpstreamErrorsKey)
	events, _ := v.([]*OpsUpstreamErrorEvent)
	return events
}

var opsRetrySecret = regexp.MustCompile(`(?i)\b(?:bearer\s+[^\s,;"']+|sk-[a-z0-9_-]{6,})`)

func redactOpsRetryText(account *Account, message string) string {
	if message == "" {
		return ""
	}
	message = redactOpenAIAccountErrorText(account, message, true)
	message = opsRetrySecret.ReplaceAllString(message, "[redacted]")
	// Keep structured error codes for diagnostics. The ops storage sanitizer
	// already strips sensitive JSON fields, including nested credentials.
	if json.Valid([]byte(message)) {
		clean, _ := sanitizeErrorBodyForStorage(message, OpsErrorLogQueueBodyMaxBytes)
		return clean
	}
	return logredact.RedactText(message, "api_key", "api-key", "token", "authorization", "cookie")
}

// Never use a raw response, header or error object as a retry summary.
func OpsRetrySummary(account *Account, failure *UpstreamFailoverError, message string) string {
	if strings.TrimSpace(message) == "" {
		message = failure.ClientMessage
	}
	if strings.TrimSpace(message) == "" {
		message = failure.OpenAIClientError["message"]
	}
	if strings.TrimSpace(message) == "" {
		message = string(failure.Reason)
	}
	if message == "" {
		message = http.StatusText(failure.StatusCode)
	}
	if message == "" {
		message = "Upstream request failed"
	}
	message = redactOpsRetryText(account, message)
	return truncateString(strings.Join(strings.Fields(message), " "), 512)
}

// Only attach a decision to an event from this forward. Some failures are
// produced before an HTTP call and have no service-layer error event.
func OpsFailoverEvent(c *gin.Context, start int, account *Account, failure *UpstreamFailoverError) *OpsUpstreamErrorEvent {
	events := OpsAttemptEvents(c)
	var event *OpsUpstreamErrorEvent
	if len(events) > start {
		last := events[len(events)-1]
		if last != nil && (last.AccountID == account.ID || last.AccountID == 0) {
			event = last
		}
	}
	if event == nil {
		status := failure.StatusCode
		if failure.IsCredentialFailure() {
			status = 0
		}
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
			ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
			Kind: "failover", Stage: string(failure.Stage), Scope: string(failure.Scope),
			UpstreamStatusCode: status, Message: failure.ClientMessage,
		})
		events = OpsAttemptEvents(c)
		event = events[len(events)-1]
	}
	event.AccountID = account.ID
	if event.Reason == "" {
		event.Reason = string(failure.Reason)
	}
	event.Message = OpsRetrySummary(account, failure, event.Message)
	event.Detail = redactOpsRetryText(account, event.Detail)
	event.UpstreamResponseBody = redactOpsRetryText(account, event.UpstreamResponseBody)
	event.SkipMonitoring = event.SkipMonitoring || c.GetBool(OpsSkipPassthroughKey)
	event.Decision = &OpsRetryDecision{Action: "stop", RetryAfterMs: failure.UpstreamRetryAfter.Milliseconds()}
	if rule := failure.UpstreamRule; rule != nil {
		event.Decision.RuleID = rule.ID
		event.Decision.RuleName = rule.Name
		event.Decision.RuleSource = rule.Source
	}
	return event
}
