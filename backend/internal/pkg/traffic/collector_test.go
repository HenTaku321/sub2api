package traffic

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestTrafficMetadataCollectionDelayed(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		age     time.Duration
		missing bool
		want    bool
	}{
		{name: "no snapshots", missing: true, want: true},
		{name: "fresh despite historical warning"},
		{name: "heartbeat boundary", age: HeartbeatTimeout},
		{name: "heartbeat expired", age: HeartbeatTimeout + time.Nanosecond, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updated := now.Add(-tc.age)
			meta := Metadata{UpdatedAt: &updated, Stale: true}
			if tc.missing {
				meta.UpdatedAt = nil
			}
			if got := meta.CollectionDelayed(now); got != tc.want {
				t.Fatalf("CollectionDelayed = %v, want %v", got, tc.want)
			}
		})
	}
}

type memoryStore struct {
	rows            map[string]map[bucketKey]Bytes
	failAfterCommit bool
	stopped         bool
	batches         int
	lastRows        int
}

func (m *memoryStore) Initialize(context.Context, string) (Metadata, error) { return Metadata{}, nil }
func (m *memoryStore) Save(_ context.Context, id string, rows []Bucket, stopped bool) error {
	if m.rows == nil {
		m.rows = make(map[string]map[bucketKey]Bytes)
	}
	if m.rows[id] == nil {
		m.rows[id] = make(map[bucketKey]Bytes)
	}
	m.batches++
	m.lastRows = len(rows)
	for _, row := range rows {
		key := bucketKey{row.Date, row.AccountID}
		old := m.rows[id][key]
		m.rows[id][key] = Bytes{max(old.ClientReceived, row.ClientReceived), max(old.ClientSent, row.ClientSent), max(old.UpstreamReceived, row.UpstreamReceived), max(old.UpstreamSent, row.UpstreamSent)}
	}
	m.stopped = stopped
	if m.failAfterCommit {
		m.failAfterCommit = false
		return errors.New("connection lost after commit")
	}
	return nil
}
func (m *memoryStore) total() Bytes {
	var total Bytes
	for _, rows := range m.rows {
		for _, b := range rows {
			total.ClientReceived += b.ClientReceived
			total.ClientSent += b.ClientSent
			total.UpstreamReceived += b.UpstreamReceived
			total.UpstreamSent += b.UpstreamSent
		}
	}
	return total
}
func TestTrafficSnapshotsRetryRestartAndInstances(t *testing.T) {
	store := &memoryStore{failAfterCommit: true}
	first := NewCollector(store, time.UTC)
	first.Client().Receive(100)
	first.Client().Send(200)
	first.Upstream(1).Send(90)
	first.Upstream(1).Receive(30) // failed attempt
	first.Upstream(2).Send(90)
	first.Upstream(2).Receive(180)
	if err := first.Flush(context.Background(), false); err == nil {
		t.Fatal("expected ambiguous write failure")
	}
	first.Upstream(2).Receive(20)
	if err := first.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got, want := store.total(), (Bytes{100, 200, 230, 180}); got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if err := first.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.lastRows != 0 {
		t.Fatal("unchanged buckets were unnecessarily rewritten")
	}
	// A restarted or second process starts from zero with a fresh instance key.
	second := NewCollector(store, time.UTC)
	second.Client().Receive(40)
	if err := second.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.total().ClientReceived != 140 {
		t.Fatal("instance snapshots overwrote one another")
	}
}
func TestTrafficConcurrentCountersAndShutdown(t *testing.T) {
	store := &memoryStore{}
	collector := NewCollector(store, time.UTC)
	collector.Start()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 1000 {
				collector.Client().Send(3)
				collector.Upstream(9).Receive(5)
			}
		}()
	}
	wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := collector.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got := store.total(); got.ClientSent != 60000 || got.UpstreamReceived != 100000 || !store.stopped {
		t.Fatalf("bad shutdown snapshot %+v", got)
	}
}
func TestTrafficDailyBucketsUseFrozenTimezone(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{}
	collector := NewCollector(store, loc)
	a := time.Date(2026, 12, 1, 4, 59, 59, 0, time.UTC)
	collector.now = func() time.Time { return a }
	collector.Upstream(7).Receive(20)
	a = a.Add(time.Second)
	collector.Upstream(7).Receive(30)
	if err := collector.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if store.rows[collector.instance][bucketKey{"2026-11-30", 7}].UpstreamReceived != 20 || store.rows[collector.instance][bucketKey{"2026-12-01", 7}].UpstreamReceived != 30 {
		t.Fatal("midnight/month boundary lost")
	}
	var nilCollector *Collector
	nilCollector.Client().Send(1)
	nilCollector.Upstream(7).Receive(1)
}

func TestTrafficIdleDaysArePrunedAfterPersistence(t *testing.T) {
	store := &memoryStore{}
	collector := NewCollector(store, time.UTC)
	now := time.Date(2026, 12, 8, 23, 59, 59, 0, time.UTC)
	collector.now = func() time.Time { return now }
	collector.Upstream(7).Send(20)
	if err := collector.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	collector.Upstream(7).Send(30)
	if err := collector.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(collector.buckets) != 2 {
		t.Fatal("previous day must remain through midnight")
	}
	// A tiny backward clock correction still adds to the existing snapshot.
	now = now.Add(-time.Second)
	collector.Upstream(7).Send(5)
	if err := collector.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 3)
	if err := collector.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(collector.buckets) != 0 || len(collector.persisted) != 0 {
		t.Fatal("unchanged old days leaked in memory")
	}
	if store.total().UpstreamSent != 55 {
		t.Fatalf("lost bytes at day boundary: %+v", store.total())
	}
}
