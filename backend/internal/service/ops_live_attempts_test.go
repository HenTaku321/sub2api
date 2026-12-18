package service

import (
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpsLiveSummaries(t *testing.T) {
	ev := &OpsUpstreamErrorEvent{AccountID: 861, UpstreamStatusCode: 403, Message: "Bearer abcdefg", Detail: "private", ReportedHeaders: map[string]string{"header": "private"}, UpstreamURL: "private", Decision: &OpsRetryDecision{Action: "retry", NextAccountID: 862}}
	out := OpsAttemptSummaries([]*OpsUpstreamErrorEvent{ev, {AccountID: 862, SkipMonitoring: true}, {AccountID: 863, UpstreamStatusCode: 429, Message: "rate limit"}})
	require.Len(t, out, 2)
	require.Zero(t, out[0].Decision.NextAccountID)
	require.EqualValues(t, 862, ev.Decision.NextAccountID)
	ev.Decision.Action = "stop"
	require.Equal(t, "retry", out[0].Decision.Action)
	data, _ := json.Marshal(out)
	require.NotContains(t, string(data), "private")
	require.NotContains(t, string(data), "abcdefg")
	row := &OpsErrorLog{Attempts: out}
	acct := int64(861)
	filter := &OpsErrorLogFilter{AccountID: &acct, StatusCodes: []int{429}}
	require.False(t, liveMatches(row, filter))
	acct = 863
	filter.Query = "Rate"
	require.True(t, liveMatches(row, filter))
}

type liveRecorder struct {
	put  chan []byte
	done chan string
}

func (r *liveRecorder) Put(_ context.Context, _ string, v []byte) error { r.put <- v; return nil }
func (r *liveRecorder) Remove(_ context.Context, id string) error       { r.done <- id; return nil }
func (r *liveRecorder) Touch(context.Context)                           {}
func (r *liveRecorder) List(context.Context) ([]string, int64, error)   { return nil, 0, nil }
func TestOpsLiveTraceLifecycle(t *testing.T) {
	store := &liveRecorder{make(chan []byte, 4), make(chan string, 4)}
	svc := &OpsService{liveStore: store}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	svc.WatchAttempts(c, func() OpsErrorLog { return OpsErrorLog{RequestID: "duplicate"} })
	var previous string
	for i := 1; i <= 2; i++ {
		BeginOpsStreamTurn(c, i)
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{AccountID: 1, Message: "timeout"})
		var row OpsErrorLog
		select {
		case raw := <-store.put:
			require.NoError(t, json.Unmarshal(raw, &row))
		case <-time.After(time.Second):
			t.Fatal("missing live entry")
		}
		require.NotEmpty(t, row.AttemptTraceID)
		require.NotEqual(t, previous, row.AttemptTraceID)
		previous = row.AttemptTraceID
		entry := &OpsInsertErrorLogInput{}
		AttachOpsTrace(c, entry, nil)
		require.Equal(t, row.AttemptTraceID, entry.AttemptTraceID)
		entry.FinishLive()
		select {
		case id := <-store.done:
			require.Equal(t, previous, id)
		case <-time.After(time.Second):
			t.Fatal("missing cleanup")
		}
	}
}
