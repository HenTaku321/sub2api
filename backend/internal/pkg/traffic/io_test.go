package traffic

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTrafficTransportReplaysAndPartialReads(t *testing.T) {
	store := &memoryStore{}
	col := NewCollector(store, time.UTC)
	req, _ := http.NewRequest(http.MethodPost, "http://test/", strings.NewReader("hello"))
	req = req.WithContext(WithCounter(req.Context(), col.Upstream(1)))
	// Local inspection / compression preview must not count as a send.
	preview, _ := req.GetBody()
	_, _ = io.Copy(io.Discard, preview)
	_ = preview.Close()
	transport := Transport{Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		replay, _ := r.GetBody()
		_, _ = io.Copy(io.Discard, replay)
		_ = replay.Close()
		return &http.Response{Body: io.NopCloser(strings.NewReader("1234567890"))}, nil
	})}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	_, _ = io.ReadFull(resp.Body, got)
	_ = resp.Body.Close()
	if err := col.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if result := store.total(); result.UpstreamSent != 10 || result.UpstreamReceived != 4 {
		t.Fatalf("partial read/replay mismatch: %+v", result)
	}
}
func TestTrafficWebSocketCountsPayloadAndJSONNewline(t *testing.T) {
	store := &memoryStore{}
	col := NewCollector(store, time.UTC)
	serverDone := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(WithCounter(r.Context(), col.Client()))
		conn, err := Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
		if err != nil {
			serverDone <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		kind, p, err := conn.Read(ctx)
		if err != nil {
			serverDone <- err
			return
		}
		if err = conn.Write(ctx, kind, p); err != nil {
			serverDone <- err
			return
		}
		serverDone <- WriteJSON(ctx, conn, map[string]int{"n": 1})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, strings.Replace(srv.URL, "http", "ws", 1), &websocket.DialOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.CloseNow() }()
	payload := bytes.Repeat([]byte("hello"), 1000)
	if err := client.Write(ctx, websocket.MessageBinary, payload); err != nil {
		t.Fatal(err)
	}
	_, echo, err := client.Read(ctx)
	if err != nil || !bytes.Equal(echo, payload) {
		t.Fatalf("echo failed: %v", err)
	}
	_, encoded, err := client.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "{\"n\":1}\n" {
		t.Fatalf("JSON encoding changed: %q", encoded)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
	if err := col.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := store.total(); got.ClientReceived != 5000 || got.ClientSent != 5008 {
		t.Fatalf("WS bytes %+v", got)
	}
}

type interruptedTrafficBody struct{}

func (interruptedTrafficBody) Read(p []byte) (int, error) {
	return copy(p, "partial"), io.ErrUnexpectedEOF
}
func (interruptedTrafficBody) Close() error { return nil }

func TestTrafficBodyCountsBytesReturnedWithAnError(t *testing.T) {
	store := &memoryStore{}
	col := NewCollector(store, time.UTC)
	body := ReadBody(interruptedTrafficBody{}, col.Upstream(7).Receive)
	data, err := io.ReadAll(body)
	if err != io.ErrUnexpectedEOF || string(data) != "partial" {
		t.Fatalf("body behavior changed: %q %v", data, err)
	}
	if err := col.Flush(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := store.total().UpstreamReceived; got != 7 {
		t.Fatalf("partial response lost: %d", got)
	}
}
