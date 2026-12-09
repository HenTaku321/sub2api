package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountRetryConfiguredBudgetAndCancel(t *testing.T) {
	account := &service.Account{Credentials: map[string]any{"same_account_retry_enabled": true, "pool_mode_retry_count": float64(1), "pool_mode_retry_status_codes": []any{float64(503)}, "same_account_retry_interval_seconds": float64(600)}}
	failure := &service.UpstreamFailoverError{StatusCode: 503, RetryableOnSameAccount: true, SameAccountRetryDeadline: time.Now().Add(time.Hour), SameAccountRetryMax: 9}
	account.ApplySameAccountRetryPolicy(failure)
	require.True(t, wsSameAccountRetryAllowed(account, failure, 0))
	require.False(t, wsSameAccountRetryAllowed(account, failure, 1))
	require.Equal(t, 10*time.Minute, sameAccountRetryDelayFor(failure, 1))
	// Shorten only the test wait; the production delay was checked above.
	failure.SameAccountRetryDelay = time.Nanosecond
	fs := NewFailoverState(1, false)
	mock := &mockTempUnscheduler{}
	require.Equal(t, FailoverContinue, fs.HandleFailoverError(context.Background(), mock, 1, "openai", 1, failure))
	require.Zero(t, fs.SwitchCount)
	require.Equal(t, FailoverContinue, fs.HandleFailoverError(context.Background(), mock, 1, "openai", 1, failure))
	require.Equal(t, 1, fs.SwitchCount)
	require.Equal(t, 1, fs.SameAccountRetryCount[1])
	require.Equal(t, FailoverExhausted, fs.HandleSelectionExhausted(context.Background()), "configured budgets must not resurrect 503 accounts")
	account.Credentials["pool_mode_retry_count"] = float64(0)
	disabled := &service.UpstreamFailoverError{StatusCode: 503, RetryableOnSameAccount: true}
	account.ApplySameAccountRetryPolicy(disabled)
	require.False(t, disabled.RetryableOnSameAccount)
	fs.LastFailoverErr = disabled
	require.Equal(t, FailoverExhausted, fs.HandleSelectionExhausted(context.Background()))

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	require.False(t, waitForAccountRetry(ctx, nil, time.Hour))
	require.Less(t, time.Since(start), time.Second)
}

func TestAccountRetryHeartbeatEndsWithProtocolError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, protocol := range []string{"responses", "chat", "messages", "gemini"} {
		t.Run(protocol, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+protocol, nil)
			stop := service.StartAccountRetrySSEKeepalive(c, time.Millisecond)
			time.Sleep(20 * time.Millisecond)
			stop()
			require.True(t, service.StopOpenAICompactSSEKeepaliveCommitted(c))
			require.True(t, gatewayStreamHasOnlyHeartbeats(c))
			require.Equal(t, -1, service.OpenAICompactKeepaliveAdjustedWrittenSize(c))
			failure := &service.UpstreamFailoverError{StatusCode: 503}
			h := &GatewayHandler{}
			switch protocol {
			case "responses":
				h.handleResponsesFailoverExhausted(c, failure, false)
				require.Contains(t, rec.Body.String(), "response.failed")
			case "chat":
				h.handleCCFailoverExhausted(c, failure, false)
			case "messages":
				h.handleStreamingAwareError(c, 503, "upstream_error", "failed", false)
			case "gemini":
				googleError(c, 503, "failed")
			}
			require.Contains(t, rec.Body.String(), "data:")
			require.Contains(t, rec.Body.String(), "error")
			require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
			require.False(t, gatewayStreamHasOnlyHeartbeats(c))
		})
	}
}
