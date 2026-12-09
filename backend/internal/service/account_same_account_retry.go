package service

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// MaxSameAccountRetryIntervalSeconds bounds configuration before converting to
// time.Duration. The stored unit is seconds; the admin UI accepts h/m/s.
const MaxSameAccountRetryIntervalSeconds = 24 * 60 * 60

// IsSameAccountRetryEnabled keeps legacy pool accounts opted in, while allowing
// OAuth and ordinary API accounts to opt in without changing pool-mode health
// handling. An explicit false also disables pool-mode status-code retries.
func (a *Account) IsSameAccountRetryEnabled() bool {
	if a == nil {
		return false
	}
	if enabled, ok := a.Credentials["same_account_retry_enabled"].(bool); ok {
		return enabled
	}
	return a.IsPoolMode()
}

// HasSameAccountRetryPolicy distinguishes explicit settings from legacy built-in
// recovery (OAuth retry windows, transport repairs, etc.).
func (a *Account) HasSameAccountRetryPolicy() bool {
	if a == nil {
		return false
	}
	if _, ok := a.Credentials["same_account_retry_enabled"].(bool); ok {
		return true
	}
	return a.GetSameAccountRetryInterval() > 0
}

func (a *Account) ShouldRetryOnSameAccount(statusCode int) bool {
	return a.IsSameAccountRetryEnabled() && statusCode >= 400 && statusCode <= 599 &&
		a.GetPoolModeRetryCount() > 0 && a.IsPoolModeRetryableStatus(statusCode)
}

// Zero means retain the existing delay policy, not a tight retry loop.
func (a *Account) GetSameAccountRetryInterval() time.Duration {
	if a == nil || !a.IsSameAccountRetryEnabled() {
		return 0
	}
	var seconds int64
	switch v := a.Credentials["same_account_retry_interval_seconds"].(type) {
	case int:
		seconds = int64(v)
	case int64:
		seconds = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v != math.Trunc(v) {
			return 0
		}
		if v > MaxSameAccountRetryIntervalSeconds {
			return MaxSameAccountRetryIntervalSeconds * time.Second
		}
		seconds = int64(v)
	case json.Number:
		seconds, _ = v.Int64()
	case string:
		seconds, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	}
	if seconds <= 0 {
		return 0
	}
	if seconds > MaxSameAccountRetryIntervalSeconds {
		seconds = MaxSameAccountRetryIntervalSeconds
	}
	return time.Duration(seconds) * time.Second
}

// ApplySameAccountRetryPolicy makes explicitly configured HTTP-code retries use
// one count and delay budget. It never promotes a terminal/disabled-account
// error to a retryable error. Services decide whether replay is safe first.
func (a *Account) ApplySameAccountRetryPolicy(failure *UpstreamFailoverError) {
	if failure == nil || !a.HasSameAccountRetryPolicy() {
		return
	}
	// Also mark disabled/unmatched policies so the generic 503 recovery loop
	// cannot resurrect an account and create an extra retry budget.
	failure.AccountRetryConfigured = true
	if !a.ShouldRetryOnSameAccount(failure.StatusCode) {
		failure.RetryableOnSameAccount = false
		return
	}
	if !failure.ShouldRetryNextAccount() || failure.IsCredentialFailure() {
		failure.RetryableOnSameAccount = false
		return
	}
	if !failure.RetryableOnSameAccount {
		return
	}
	failure.SameAccountRetryDeadline = time.Time{}
	failure.SameAccountRetryMax = 0
	if delay := a.GetSameAccountRetryInterval(); delay > 0 {
		if upstreamDelay, ok := parseUpstreamRetryAfterDelay(failure.ResponseHeaders, failure.ResponseBody); ok && upstreamDelay > failure.UpstreamRetryAfter {
			failure.UpstreamRetryAfter = upstreamDelay
		}
		// Retry-After is a minimum, so a configured shorter interval must not
		// cause another request before the upstream permits it.
		if delay < failure.UpstreamRetryAfter {
			delay = failure.UpstreamRetryAfter
		}
		failure.SameAccountRetryDelay = delay
	}
}
