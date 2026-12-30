//go:build unit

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
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type retryReportSpy struct{ ids []int64 }

func (s *retryReportSpy) ReportOpenAIAccountScheduleResult(a *service.Account, _ string, _ bool, _ *int, _ ...error) bool {
	s.ids = append(s.ids, a.ID)
	return false
}

func TestOpenAIRetryTraceScoresOncePerRequestAndAccount(t *testing.T) {
	a, b := &service.Account{ID: 1}, &service.Account{ID: 2}
	failure := &service.UpstreamFailoverError{StatusCode: 503, RetryableOnSameAccount: true}
	for _, tc := range []struct {
		name                           string
		recover, cancel, switchAccount bool
		want                           []int64
	}{
		{name: "recovered", recover: true}, {name: "canceled", cancel: true},
		{name: "exhausted", want: []int64{1}}, {name: "reselected", switchAccount: true, want: []int64{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c, _ := newOpenAIResponsesFailoverTestContext(t, ctx)
			var trace openAIRetryTrace
			var spy retryReportSpy
			for i := 0; i < 9; i++ {
				trace.begin(c, a)
				trace.track(a, "model", failure)
			}
			require.Empty(t, spy.ids)
			switch {
			case tc.recover:
				trace.begin(c, a)
			case tc.cancel:
				cancel()
			case tc.switchAccount:
				trace.begin(c, b)
			default:
				trace.abandon(&spy, a.ID)
			}
			trace.finish(c, &spy)
			require.Equal(t, tc.want, spy.ids)
		})
	}
	for _, f := range []*service.UpstreamFailoverError{
		{RequestScopedTransient: true}, {ConnectionResetBeforeOutput: true},
		{Stage: service.GatewayFailureStageRequestCompatibility}, {UpstreamRule: &service.UpstreamErrorRuleMatch{Source: "custom"}},
	} {
		require.False(t, f.ShouldReportAccountScheduleFailure())
	}
	require.True(t, (&service.UpstreamFailoverError{Stage: service.GatewayFailureStageAccountAuth, Scope: service.GatewayFailureScopeAccount}).ShouldReportAccountScheduleFailure())
}

func TestOpenAIRetryTraceResponses(t *testing.T) {
	upstream := newAstraProCapturedUpstream(capacityShedHTTPOverloadResponse("10"), capacityShedSSEOverloadResponse("315"), astra200())
	h := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newAstraProFailoverContext(t, astraProRequestBody)
	h.Responses(c)
	_, ids, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 1, 2}, ids)
	require.Equal(t, http.StatusOK, rec.Code)
	require.False(t, c.GetBool(opsForwardIncompleteKey))
	var decisions []*service.OpsRetryDecision
	for _, ev := range service.OpsAttemptEvents(c) {
		if ev.Decision != nil {
			decisions = append(decisions, ev.Decision)
		}
	}
	require.Len(t, decisions, 2)
	require.Equal(t, "retry", decisions[0].Action)
	require.EqualValues(t, 1, decisions[0].NextAccountID)
	require.Positive(t, decisions[0].DelayMs)
	require.Equal(t, "switch", decisions[1].Action)
	require.EqualValues(t, 2, decisions[1].NextAccountID)
}

func TestOpenAIRetryTraceSummaryAndCancellation(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 2)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops))
	sink, logs := observer.New(zap.WarnLevel)
	router.POST("/v1/responses", func(c *gin.Context) {
		ctx, cancel := context.WithCancel(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		a := &service.Account{ID: 12, Credentials: map[string]any{
			"api_key": "local-example-key", "base_url": "https://test.example",
			"same_account_retry_enabled": true, "same_account_retry_interval_seconds": 2,
		}}
		var trace openAIRetryTrace
		var spy retryReportSpy
		trace.begin(c, a)
		c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{
			AccountID: 12, UpstreamStatusCode: 429, Message: "busy local-example-key test.example Bearer some-secret",
			Detail: "busy local-example-key Bearer some-secret", UpstreamResponseBody: `{"error":{"message":"test.example local-example-key","code":"rate_limit"}}`,
		}})
		f := &service.UpstreamFailoverError{RetryableOnSameAccount: true, StatusCode: 429, ResponseHeaders: http.Header{"Retry-After": []string{"10"}}}
		trace.forwarded(c, a, nil, f)
		a.ApplySameAccountRetryPolicy(f)
		trace.track(a, "x", f)
		_, _ = c.Writer.WriteString(": keepalive\n\n")
		cancel()
		require.False(t, trace.wait(ctx, c, zap.New(sink), "same_account_retry", &service.AccountSelectionResult{Account: a}, f, 1, 3))
		trace.finish(c, &spy)
		require.Empty(t, spy.ids)
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", nil))
	require.Equal(t, 200, rec.Code)
	require.EqualValues(t, 1, OpsErrorLogQueueLength())
	entry := (<-opsErrorLogQueue).entry
	require.Equal(t, "failed", entry.Outcome)
	require.Equal(t, 200, entry.StatusCode)
	require.NotNil(t, entry.UpstreamErrorsJSON)
	require.Contains(t, *entry.UpstreamErrorsJSON, `"action":"canceled"`)
	require.NotContains(t, *entry.UpstreamErrorsJSON, "next_account_id")
	require.Contains(t, *entry.UpstreamErrorsJSON, `"retry_after_ms":10000`)
	require.Contains(t, *entry.UpstreamErrorsJSON, "rate_limit")
	require.NotNil(t, entry.UpstreamErrorDetail)
	require.Equal(t, 1, logs.Len())
	fields := logs.All()[0].ContextMap()
	require.Equal(t, 10*time.Second, fields["retry_delay"])
	require.Contains(t, fields["upstream_summary"], "busy")
	for _, secret := range []string{"local-example-key", "test.example", "some-secret"} {
		require.NotContains(t, *entry.UpstreamErrorsJSON, secret)
		require.NotContains(t, *entry.UpstreamErrorDetail, secret)
		require.NotContains(t, fields["upstream_summary"], secret)
	}
}

func TestOpenAIRetryTraceFallsBackToSafeStatus(t *testing.T) {
	c, _ := newOpenAIResponsesFailoverTestContext(t, context.Background())
	a := &service.Account{ID: 3}
	f := &service.UpstreamFailoverError{StatusCode: 503, ResponseBody: []byte("do not log raw response")}
	ev := service.OpsFailoverEvent(c, 0, a, f)
	require.Equal(t, "Service Unavailable", ev.Message)
	require.Empty(t, ev.Detail)
	require.Empty(t, ev.UpstreamResponseBody)
	f.Stage = service.GatewayFailureStageAccountAuth
	f.Reason = "credential_unavailable"
	ev = service.OpsFailoverEvent(c, 1, a, f)
	require.Zero(t, ev.UpstreamStatusCode)
	require.Equal(t, "credential_unavailable", ev.Message)
}

func TestOpenAIRetryTraceRejectsAlternate(t *testing.T) {
	c, _ := newOpenAIResponsesFailoverTestContext(t, context.Background())
	original := &service.Account{ID: 11, Platform: service.PlatformOpenAI}
	f := &service.UpstreamFailoverError{StatusCode: 429, RetryableOnSameAccount: true, SameAccountRetryDelay: time.Millisecond, UpstreamRule: &service.UpstreamErrorRuleMatch{ID: "capacity_or_rate_limit", Source: "built_in", Action: "return"}}
	var trace openAIRetryTrace
	trace.begin(c, original)
	trace.forwarded(c, original, nil, f)
	sel := &service.AccountSelectionResult{Account: original}
	require.True(t, trace.wait(c.Request.Context(), c, zap.NewNop(), "retry", sel, f, 1, 1))
	require.Nil(t, trace.rejectRetryAlternate(sel, nil))
	releases := 0
	alternate := &service.AccountSelectionResult{Account: &service.Account{ID: 12}, Acquired: true, ReleaseFunc: func() { releases++ }}
	require.Same(t, f, trace.rejectRetryAlternate(alternate, nil))
	require.Equal(t, 1, releases)
	require.Equal(t, "stop", trace.event.Decision.Action)
	require.Equal(t, "retry_account_unavailable", trace.event.Decision.RuleDecision)
	require.Empty(t, trace.rules.counts)
	trace.begin(c, original)
	require.Nil(t, trace.rejectRetryAlternate(alternate, nil))
}
