package traffic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestTrafficRequestRetriesAndFrozenTurns(t *testing.T) {
	ctx := NewRequest(context.Background())
	var col *Collector
	client := FromContext(WithCounter(ctx, col.Client()))
	client.Receive(10)
	client.Send(20)
	for _, id := range []int64{1, 2} {
		c := FromContext(WithCounter(ctx, col.Upstream(id)))
		c.Send(12)
		c.Receive(30)
	}
	first := Freeze(ctx)
	client.Receive(3)
	client.Send(4)
	second := Freeze(ctx)
	require.Equal(t, &Bytes{10, 20, 60, 24}, Snapshot(CopySnapshot(first, context.Background())))
	require.Equal(t, &Bytes{3, 4, 0, 0}, Snapshot(second))
	require.Equal(t, Snapshot(first), Snapshot(Freeze(first)), "copying a snapshot must not consume the next turn")
	require.Nil(t, Snapshot(Freeze(context.Background())))
}

func TestTrafficRequestConcurrentCounters(t *testing.T) {
	ctx := NewRequest(context.Background())
	var col *Collector
	counter := FromContext(WithCounter(ctx, col.Upstream(1)))
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 1000 {
				counter.Send(2)
				counter.Receive(3)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, &Bytes{UpstreamReceived: 24000, UpstreamSent: 16000}, Snapshot(ctx))
}

func TestTrafficRequestWebSocketRebindAndPrefetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			kind, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if c.Write(r.Context(), kind, b) != nil {
				return
			}
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, strings.Replace(srv.URL, "http", "ws", 1), nil)
	require.NoError(t, err)
	var col *Collector
	first, second := NewRequest(ctx), NewRequest(ctx)
	wrapped := WrapWebSocket(conn, FromContext(WithCounter(first, col.Upstream(9))))
	defer wrapped.CloseNow()
	for i, req := range []context.Context{first, second} {
		wrapped.BindRequest(req)
		payload := strings.Repeat("x", i+3)
		require.NoError(t, wrapped.Write(ctx, websocket.MessageText, []byte(payload)))
		_, b, err := wrapped.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, payload, string(b))
		wrapped.BindRequest(nil)
	}
	require.Equal(t, &Bytes{UpstreamSent: 3, UpstreamReceived: 3}, Snapshot(first))
	require.Equal(t, &Bytes{UpstreamSent: 4, UpstreamReceived: 4}, Snapshot(second))
	// Prefetched client frame: daily counting continues, request attribution waits.
	wrapped = WrapWebSocket(conn, FromContext(WithCounter(second, col.Client())))
	require.NoError(t, wrapped.Write(WithoutRequest(ctx), websocket.MessageText, []byte("next")))
	_, b, err := wrapped.Read(WithoutRequest(ctx))
	require.NoError(t, err)
	require.Equal(t, &Bytes{}, Snapshot(second))
	RecordClientReceived(second, len(b))
	require.Equal(t, &Bytes{ClientReceived: 4}, Snapshot(second))
}

func TestTrafficRequestTransportPartialResponse(t *testing.T) {
	var col *Collector
	ctx := NewRequest(context.Background())
	req, _ := http.NewRequestWithContext(WithCounter(ctx, col.Upstream(3)), "POST", "http://test", strings.NewReader("req"))
	tr := Transport{Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_, err := io.Copy(io.Discard, r.Body)
		require.NoError(t, err)
		return &http.Response{Body: io.NopCloser(strings.NewReader("partial body"))}, nil
	})}
	resp, err := tr.RoundTrip(req)
	require.NoError(t, err)
	_, err = io.CopyN(io.Discard, resp.Body, 7)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, &Bytes{UpstreamSent: 3, UpstreamReceived: 7}, Snapshot(ctx))
}
