package traffic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"

	"github.com/coder/websocket"
)

type countingReader struct {
	io.Reader
	count func(int)
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.count(n)
	return n, err
}

type countingBody struct {
	io.ReadCloser
	count func(int)
}

func (r *countingBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.count(n)
	return n, err
}
func ReadBody(body io.ReadCloser, count func(int)) io.ReadCloser {
	if body == nil || body == http.NoBody {
		return body
	}
	return &countingBody{ReadCloser: body, count: count}
}

// Sending is measured below request compression, including actual transport
// replays. Do not wrap GetBody above compression: its preview reads aren't IO.
type Transport struct {
	Base           http.RoundTripper
	DecodeResponse func(*http.Response)
}

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	counter := FromContext(req.Context())
	out := req.Clone(req.Context())
	out.Body = ReadBody(req.Body, counter.Send)
	if req.GetBody != nil {
		out.GetBody = func() (io.ReadCloser, error) {
			b, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			return ReadBody(b, counter.Send), nil
		}
	}
	resp, err := t.Base.RoundTrip(out)
	if resp != nil {
		if t.DecodeResponse != nil {
			t.DecodeResponse(resp)
		}
		resp.Body = ReadBody(resp.Body, counter.Receive)
	}
	return resp, err
}

// WSConn also accepts unwrapped connections in callers and existing tests.
// Count at Reader/Writer, rather than len(message) after success, so interrupted
// messages still contribute the application bytes already read or accepted.
type WSConn interface {
	Read(context.Context) (websocket.MessageType, []byte, error)
	Write(context.Context, websocket.MessageType, []byte) error
	Close(websocket.StatusCode, string) error
	CloseNow() error
	SetReadLimit(int64)
	Ping(context.Context) error
}

type WebSocket struct {
	*websocket.Conn
	counter Counter
	request atomic.Pointer[Request]
}

func WrapWebSocket(conn *websocket.Conn, counter Counter) *WebSocket {
	wrapped := &WebSocket{Conn: conn, counter: counter}
	wrapped.request.Store(counter.request)
	wrapped.counter.request = nil
	return wrapped
}
func Accept(w http.ResponseWriter, r *http.Request, opts *websocket.AcceptOptions) (*WebSocket, error) {
	conn, err := websocket.Accept(w, r, opts)
	if err != nil {
		return nil, err
	}
	return WrapWebSocket(conn, FromContext(r.Context())), nil
}
func (c *WebSocket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	kind, r, err := c.Conn.Reader(ctx)
	if err != nil {
		return kind, nil, err
	}
	p, err := io.ReadAll(&countingReader{Reader: r, count: func(n int) { c.count(ctx, n, false) }})
	return kind, p, err
}
func (c *WebSocket) Write(ctx context.Context, kind websocket.MessageType, p []byte) error {
	w, err := c.Conn.Writer(ctx, kind)
	if err != nil {
		return err
	}
	n, writeErr := w.Write(p)
	c.count(ctx, n, true)
	closeErr := w.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Match wsjson.Write's encoding (including its trailing newline).
func WriteJSON(ctx context.Context, c WSConn, value any) error {
	return json.NewEncoder(writerFunc(func(p []byte) (int, error) {
		if err := c.Write(ctx, websocket.MessageText, p); err != nil {
			return 0, err
		}
		return len(p), nil
	})).Encode(value)
}

func IsCountedBody(body io.ReadCloser) bool { _, ok := body.(*countingBody); return ok }

// Binding follows a pool lease, not the connection's original dial request.
// Resolve it when bytes arrive: the pool reader can start while the lease is idle.
func (c *WebSocket) BindRequest(ctx context.Context) {
	c.request.Store(RequestFromContext(ctx))
}
func (c *WebSocket) count(ctx context.Context, n int, sent bool) {
	counter := c.counter
	counter.request = RequestFromContext(ctx)
	if counter.request == nil {
		counter.request = c.request.Load()
	}
	if suppressed, _ := ctx.Value(suppressRequestKey{}).(bool); suppressed {
		counter.request = nil
	}
	counter.add(n, sent)
}
