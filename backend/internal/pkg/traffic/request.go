package traffic

import (
	"context"
	"sync"
)

// Request keeps only byte counters, never payloads or a Gin context. A new
// snapshot is taken before asynchronous usage work is queued, so later WS turns
// and recycled handler contexts cannot change an already submitted record.
type Request struct {
	mu    sync.Mutex
	bytes Bytes
}

type requestKey struct{}
type snapshotKey struct{}

func NewRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, requestKey{}, &Request{})
}

func RequestFromContext(ctx context.Context) *Request {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(requestKey{}).(*Request)
	return r
}

func (r *Request) add(account int64, n int, sent bool) {
	if r == nil || n <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if account == 0 {
		if sent {
			r.bytes.ClientSent += int64(n)
		} else {
			r.bytes.ClientReceived += int64(n)
		}
	} else {
		if sent {
			r.bytes.UpstreamSent += int64(n)
		} else {
			r.bytes.UpstreamReceived += int64(n)
		}
	}
}

// Take separates consecutive logical requests on a long-lived connection.
func (r *Request) Take() *Bytes {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.bytes
	r.bytes = Bytes{}
	return &b
}

func Freeze(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	if _, ok := ctx.Value(snapshotKey{}).(*Bytes); ok {
		return ctx
	}
	return context.WithValue(ctx, snapshotKey{}, RequestFromContext(ctx).Take())
}

// CopySnapshot transfers only immutable numbers to a worker's own context.
func CopySnapshot(parent, target context.Context) context.Context {
	if parent == nil {
		return target
	}
	if b, ok := parent.Value(snapshotKey{}).(*Bytes); ok {
		return context.WithValue(target, snapshotKey{}, b)
	}
	return target
}

func Snapshot(ctx context.Context) *Bytes {
	if ctx == nil {
		return nil
	}
	if b, ok := ctx.Value(snapshotKey{}).(*Bytes); ok {
		return b
	}
	return RequestFromContext(ctx).Take()
}

type suppressRequestKey struct{}

// WithoutRequest leaves the daily totals enabled while a pipelined client frame
// waits for its logical turn to be accepted. It is charged to that turn below.
func WithoutRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, suppressRequestKey{}, true)
}
func RecordClientReceived(ctx context.Context, n int) {
	RequestFromContext(ctx).add(0, n, false)
}
