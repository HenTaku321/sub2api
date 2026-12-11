// Package traffic counts application payload bytes independently of billing logs.
package traffic

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	FlushInterval    = 15 * time.Second
	HeartbeatTimeout = 3 * FlushInterval
)

type Bytes struct {
	ClientReceived   int64 `json:"client_received_bytes"`
	ClientSent       int64 `json:"client_sent_bytes"`
	UpstreamReceived int64 `json:"upstream_received_bytes"`
	UpstreamSent     int64 `json:"upstream_sent_bytes"`
}

type Bucket struct {
	Date      string
	AccountID int64 // 0 is the client-facing side; positive IDs are upstream accounts.
	Bytes
}

type Metadata struct {
	StartedAt time.Time  `json:"started_at"`
	UpdatedAt *time.Time `json:"updated_at"`
	Timezone  string     `json:"timezone"`
	Stale     bool       `json:"stale"`
	Today     string     `json:"today"`
}

// CollectionDelayed excludes historical instance failures from current freshness.
func (m Metadata) CollectionDelayed(now time.Time) bool {
	return m.UpdatedAt == nil || now.Sub(*m.UpdatedAt) > HeartbeatTimeout
}

type Store interface {
	Initialize(context.Context, string) (Metadata, error)
	Save(context.Context, string, []Bucket, bool) error
}

// Each process has a fresh instance ID. Snapshots contain cumulative values, so
// retrying an ambiguously committed batch cannot count the same bytes twice.
type Collector struct {
	store     Store
	instance  string
	location  *time.Location
	now       func() time.Time
	mu        sync.Mutex
	buckets   map[bucketKey]Bytes
	persisted map[bucketKey]Bytes
	flushMu   sync.Mutex
	stop      chan struct{}
	done      chan struct{}
	stopOnce  sync.Once
}

type bucketKey struct {
	date    string
	account int64
}

func NewCollector(store Store, location *time.Location) *Collector {
	return &Collector{store: store, instance: uuid.NewString(), location: location, now: time.Now, buckets: make(map[bucketKey]Bytes), persisted: make(map[bucketKey]Bytes), stop: make(chan struct{}), done: make(chan struct{})}
}

func (c *Collector) Start() {
	go func() {
		defer close(c.done)
		ticker := time.NewTicker(FlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				if err := c.Flush(ctx, false); err != nil {
					slog.Warn("traffic_flush_failed", "error", err)
				}
				cancel()
			case <-c.stop:
				return
			}
		}
	}()
}

// Stop must run after gateway/background producers, and before the database closes.
func (c *Collector) Stop(ctx context.Context) error {
	c.stopOnce.Do(func() { close(c.stop) })
	select {
	case <-c.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	return c.Flush(ctx, true)
}

func (c *Collector) Flush(ctx context.Context, stopped bool) error {
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	c.mu.Lock()
	rows := make([]Bucket, 0, len(c.buckets))
	for key, value := range c.buckets {
		if value != c.persisted[key] {
			rows = append(rows, Bucket{Date: key.date, AccountID: key.account, Bytes: value})
		}
	}
	c.mu.Unlock()
	if err := c.store.Save(ctx, c.instance, rows, stopped); err != nil {
		return err
	}
	c.mu.Lock()
	for _, row := range rows {
		c.persisted[bucketKey{row.Date, row.AccountID}] = row.Bytes
	}
	// Keep yesterday through midnight (including small clock corrections). Sample
	// the clock under the same lock as writers, so a delayed writer cannot revive
	// an already pruned day with a zero-based cumulative snapshot.
	cutoff := c.now().In(c.location).AddDate(0, 0, -1).Format(time.DateOnly)
	for key, value := range c.buckets {
		if key.date < cutoff && value == c.persisted[key] {
			delete(c.buckets, key)
			delete(c.persisted, key)
		}
	}
	c.mu.Unlock()
	return nil
}

// Counter is safe to retain on pooled connections: it belongs to the account,
// not the request that happened to create the connection.
type Counter struct {
	collector *Collector
	account   int64
	request   *Request
}

func (c *Collector) Client() Counter { return Counter{collector: c} }
func (c *Collector) Upstream(account int64) Counter {
	if account <= 0 {
		return Counter{}
	}
	return Counter{collector: c, account: account}
}
func (c Counter) Receive(n int) { c.add(n, false) }
func (c Counter) Send(n int)    { c.add(n, true) }
func (c Counter) add(n int, sent bool) {
	c.request.add(c.account, n, sent)
	if c.collector == nil || n <= 0 {
		return
	}
	col := c.collector
	col.mu.Lock()
	key := bucketKey{col.now().In(col.location).Format(time.DateOnly), c.account}
	b := col.buckets[key]
	if c.account == 0 {
		if sent {
			b.ClientSent += int64(n)
		} else {
			b.ClientReceived += int64(n)
		}
	} else {
		if sent {
			b.UpstreamSent += int64(n)
		} else {
			b.UpstreamReceived += int64(n)
		}
	}
	col.buckets[key] = b
	col.mu.Unlock()
}

type counterKey struct{}

func WithCounter(ctx context.Context, counter Counter) context.Context {
	counter.request = RequestFromContext(ctx)
	return context.WithValue(ctx, counterKey{}, counter)
}
func FromContext(ctx context.Context) Counter {
	if ctx == nil {
		return Counter{}
	}
	counter, _ := ctx.Value(counterKey{}).(Counter)
	return counter
}
