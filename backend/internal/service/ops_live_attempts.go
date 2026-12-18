package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type liveAttemptStore interface {
	Put(context.Context, string, []byte) error
	Remove(context.Context, string) error
	List(context.Context) ([]string, int64, error)
	Touch(context.Context)
}

// Use an allowlist for both list endpoints. Never enqueue response bodies,
// reported headers, raw request data, URLs, or pointers to mutable decisions.
func OpsAttemptSummaries(events []*OpsUpstreamErrorEvent) []*OpsUpstreamErrorEvent {
	events = VisibleOpsUpstreamErrors(events)
	skip := max(0, len(events)-opsUpstreamErrorsMaxEvents)
	out := make([]*OpsUpstreamErrorEvent, 0, len(events)-skip)
	for _, ev := range events[skip:] {
		a := &OpsUpstreamErrorEvent{AtUnixMs: ev.AtUnixMs, StartedAtMs: ev.StartedAtMs, AccountID: ev.AccountID, AccountName: truncateString(ev.AccountName, 128), UpstreamModel: truncateString(ev.UpstreamModel, 256), UpstreamStatusCode: ev.UpstreamStatusCode, Kind: truncateString(ev.Kind, 64), Message: truncateString(redactOpsRetryText(nil, ev.Message), 512), DroppedEarlierAttempts: ev.DroppedEarlierAttempts}
		if ev.Decision != nil {
			d := *ev.Decision
			a.Decision = &d
		}
		out = append(out, a)
	}
	if skip > 0 {
		out[0].DroppedEarlierAttempts += skip
	}
	return out
}

const liveKey = "ops_live_attempts"

var liveSlots = make(chan struct{}, 256)

type liveRequest struct {
	svc     *OpsService
	meta    func() OpsErrorLog
	started time.Time
	trace   *liveTrace
}
type liveTrace struct {
	id     string
	update chan *OpsErrorLog
	done   chan struct{}
	once   sync.Once
	queued bool
}

func (t *liveTrace) stop() {
	if t != nil {
		t.once.Do(func() { close(t.done) })
	}
}
func liveState(c *gin.Context) *liveRequest {
	if c == nil {
		return nil
	}
	v, _ := c.Get(liveKey)
	s, _ := v.(*liveRequest)
	return s
}
func currentLiveTrace(c *gin.Context) *liveTrace {
	if s := liveState(c); s != nil {
		return s.trace
	}
	return nil
}

// Publishing shares the Ops settings snapshot. The admin read endpoint also
// checks the current switch, so disabling realtime hides all instances at once.
func (s *OpsService) livePublishingEnabled(ctx context.Context) bool {
	snapshot := s.runtimeSettings.Load()
	return s.IsMonitoringEnabled(ctx) && (snapshot == nil || !snapshot.realtimeDisabled)
}

func (s *OpsService) WatchAttempts(c *gin.Context, meta func() OpsErrorLog) {
	if s != nil && s.liveStore != nil && s.livePublishingEnabled(c.Request.Context()) {
		c.Set(liveKey, &liveRequest{svc: s, meta: meta, started: time.Now()})
	}
}
func ResetOpsLiveTurn(c *gin.Context) {
	if s := liveState(c); s != nil {
		if t := s.trace; t != nil && !t.queued {
			t.stop()
		}
		s.trace = nil
		s.started = time.Now()
	}
}
func AttachOpsTrace(c *gin.Context, entry *OpsInsertErrorLogInput, stream *OpsStreamError) {
	t := currentLiveTrace(c)
	if stream != nil && stream.Turn > 0 {
		t = stream.live
	}
	if t != nil && !t.queued {
		entry.AttemptTraceID = t.id
		entry.live = t
		t.queued = true
	}
}
func (e *OpsInsertErrorLogInput) FinishLive() {
	if e != nil {
		e.live.stop()
	}
}
func PublishOpsAttempts(c *gin.Context) {
	s := liveState(c)
	if s == nil {
		return
	}
	events := OpsAttemptEvents(c)
	if c.GetBool(OpsSkipPassthroughKey) || len(events) == 0 || events[len(events)-1] == nil || events[len(events)-1].SkipMonitoring {
		if s.trace != nil {
			s.trace.stop()
			s.trace = nil
		}
		return
	}
	if s.trace == nil {
		t := &liveTrace{id: uuid.NewString(), update: make(chan *OpsErrorLog, 1), done: make(chan struct{})}
		s.trace = t
		select {
		case liveSlots <- struct{}{}:
			go s.svc.runTrace(t)
		default:
			t.stop()
			return
		}
	}
	t := s.trace
	select {
	case <-t.done:
		return
	default:
	}
	events[len(events)-1].StartedAtMs = s.started.UnixMilli()
	row := s.meta()
	row.AttemptTraceID = t.id
	row.CreatedAt = s.started
	row.Attempts = OpsAttemptSummaries(events)
	last := row.Attempts[len(row.Attempts)-1]
	row.AccountID = &last.AccountID
	row.AccountName = last.AccountName
	row.StatusCode = last.UpstreamStatusCode
	row.Message = last.Message
	row.UpstreamModel = last.UpstreamModel
	outcome := "live"
	row.Outcome = &outcome
	row.Phase = "upstream"
	row.Type = "upstream_error"
	row.Owner = "provider"
	row.Source = "upstream_http"
	row.Severity = "P2"
	if events[len(events)-1].Stage == string(GatewayFailureStageAccountAuth) {
		row.Phase = string(GatewayFailureStageAccountAuth)
		row.Source = "gateway"
	}
	if last.Kind == "cyber" {
		row.Type = "cyber_policy"
		row.Phase = "request"
	}
	select {
	case <-t.update:
	default:
	}
	select {
	case t.update <- &row:
	default:
	}
}

// A single bounded publisher serializes updates, renewal and cleanup for a
// trace. Slow/unavailable Redis never blocks forwarding or retry timers.
func (s *OpsService) runTrace(t *liveTrace) {
	defer func() { <-liveSlots }()
	var last []byte
	defer func() {
		if last != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = s.liveStore.Remove(ctx, t.id)
		}
	}()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-t.done:
			return
		case row := <-t.update:
			var err error
			last, err = json.Marshal(row)
			if err != nil || len(last) > opsUpstreamErrorsQueueMaxBytes {
				return
			}
		case <-tick.C:
			if last == nil {
				continue
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		enabled := s.livePublishingEnabled(ctx)
		if enabled {
			_ = s.liveStore.Put(ctx, t.id, last)
		}
		cancel()
		if !enabled {
			return
		}
	}
}
func (s *OpsService) AttemptsStored() {
	if s.liveStore == nil || !s.livePublishingEnabled(context.Background()) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	s.liveStore.Touch(ctx)
}

type OpsLiveList struct {
	Enabled  bool           `json:"enabled"`
	Revision int64          `json:"revision"`
	Items    []*OpsErrorLog `json:"items"`
}

func (s *OpsService) LiveErrors(ctx context.Context, f *OpsErrorLogFilter) OpsLiveList {
	out := OpsLiveList{Items: []*OpsErrorLog{}}
	if f == nil {
		f = &OpsErrorLogFilter{}
	}
	if s.liveStore == nil || !s.IsRealtimeMonitoringEnabled(ctx) {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	data, revision, err := s.liveStore.List(ctx)
	if err != nil {
		return out
	}
	out.Enabled = true
	out.Revision = revision
	for _, raw := range data {
		var row OpsErrorLog
		if json.Unmarshal([]byte(raw), &row) == nil && liveMatches(&row, f) {
			out.Items = append(out.Items, &row)
		}
	}
	slices.SortStableFunc(out.Items, func(a, b *OpsErrorLog) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}
func liveMatches(r *OpsErrorLog, f *OpsErrorLogFilter) bool {
	eq := func(x, y *int64) bool { return x == nil || (y != nil && *x == *y) }
	if f.StartTime != nil && r.CreatedAt.Before(*f.StartTime) || f.EndTime != nil && !r.CreatedAt.Before(*f.EndTime) || (f.Outcome != "all" && f.Outcome != "" && f.Outcome != "live") {
		return false
	}
	if !eq(f.UserID, r.UserID) || !eq(f.APIKeyID, r.APIKeyID) || !eq(f.GroupID, r.GroupID) || f.Platform != "" && f.Platform != r.Platform || f.Model != "" && f.Model != r.Model || f.Phase != "" && f.Phase != r.Phase {
		return false
	}
	if f.Owner != "" && r.Owner != f.Owner || f.Source != "" && r.Source != f.Source || f.Resolved != nil && *f.Resolved || f.UserQuery != "" && !strings.Contains(strings.ToLower(r.UserEmail), strings.ToLower(f.UserQuery)) {
		return false
	}
	if len(f.ErrorPhasesAny) > 0 && !slices.Contains(f.ErrorPhasesAny, r.Phase) || len(f.ErrorTypesAny) > 0 && !slices.Contains(f.ErrorTypesAny, r.Type) {
		return false
	}
	q := strings.ToLower(f.Query)
	matchText := strings.Contains(strings.ToLower(r.RequestID+" "+r.ClientRequestID), q)
	matchEvent := false
	for _, a := range r.Attempts {
		if a == nil {
			continue
		}
		if eq(f.AccountID, &a.AccountID) && (len(f.StatusCodes) == 0 || slices.Contains(f.StatusCodes, a.UpstreamStatusCode)) {
			matchEvent = true
		}
		matchText = matchText || strings.Contains(strings.ToLower(a.Message), q)
	}
	return matchText && matchEvent
}
