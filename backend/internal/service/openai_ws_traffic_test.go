package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Hold the first terminal write while the client pipelines its next request.
// This reproduces the window in which a socket read belongs to the next turn,
// while the previous turn still has uncounted output.
type trafficTerminalGate struct {
	traffic.WSConn
	started  chan struct{}
	release  chan struct{}
	prefetch chan struct{}
}

func (c *trafficTerminalGate) Read(ctx context.Context) (coderws.MessageType, []byte, error) {
	kind, payload, err := c.WSConn.Read(ctx)
	if err == nil {
		select {
		case c.prefetch <- struct{}{}:
		default:
		}
	}
	return kind, payload, err
}

func (c *trafficTerminalGate) Write(ctx context.Context, kind coderws.MessageType, payload []byte) error {
	if strings.Contains(string(payload), `"response.completed"`) && strings.Contains(string(payload), `"resp_1"`) {
		close(c.started)
		select {
		case <-c.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.WSConn.Write(ctx, kind, payload)
}

func TestOpenAIWSPassthroughTrafficIncludesTerminalAndSeparatesPipelinedTurns(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	upstreamRequests := make(chan []byte, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for turn := 1; turn <= 2; turn++ {
			_, payload, err := conn.Read(ctx)
			if err != nil {
				return
			}
			upstreamRequests <- payload
			for _, event := range []string{"created", "completed"} {
				body := fmt.Sprintf(`{"type":"response.%s","response":{"id":"resp_%d","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`, event, turn)
				if conn.Write(ctx, coderws.MessageText, []byte(body)) != nil {
					return
				}
			}
		}
		_, _, _ = conn.Read(ctx)
	}))
	defer upstream.Close()

	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 5
	svc := newPassthroughLifecycleService(cfg, nil)
	svc.openaiWSPassthroughDialer = newDefaultOpenAIWSClientDialer()
	account := passthroughLifecycleAccount()
	account.Credentials["base_url"] = upstream.URL
	gate := &trafficTerminalGate{started: make(chan struct{}), release: make(chan struct{}), prefetch: make(chan struct{}, 1)}
	snapshots := make(chan *traffic.Bytes, 2)
	serverDone := make(chan error, 1)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var collector *traffic.Collector
		requestCtx := traffic.WithCounter(traffic.NewRequest(ctx), collector.Client())
		r = r.WithContext(requestCtx)
		conn, err := traffic.Accept(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.CloseNow()
		_, first, err := conn.Read(requestCtx)
		if err != nil {
			serverDone <- err
			return
		}
		gate.WSConn = conn
		ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ginCtx.Request = r
		hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, _ *OpenAIForwardResult, _ error) {
			snapshots <- traffic.Snapshot(traffic.Freeze(requestCtx))
		}}
		serverDone <- svc.ProxyResponsesWebSocketFromClient(requestCtx, ginCtx, gate, account, "sk-test", first, hooks)
	}))
	defer gateway.Close()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(gateway.URL, "http"), nil)
	require.NoError(t, err)
	defer client.CloseNow()

	requests := []string{
		`{"type":"response.create","model":"gpt-5.1","input":"first"}`,
		`{"type":"response.create","model":"gpt-5.1","input":"second request is longer"}`,
	}
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(requests[0])))
	_, firstCreated, err := client.Read(ctx)
	require.NoError(t, err)
	select {
	case <-gate.started:
	case <-ctx.Done():
		t.Fatal("first terminal write did not start")
	}
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(requests[1])))
	select {
	case <-gate.prefetch:
	case <-ctx.Done():
		t.Fatal("next request was not prefetched")
	}
	close(gate.release)

	for turn := 0; turn < 2; turn++ {
		clientBytes := len(firstCreated)
		if turn == 1 {
			_, created, err := client.Read(ctx)
			require.NoError(t, err)
			clientBytes = len(created)
		}
		_, terminal, err := client.Read(ctx)
		require.NoError(t, err)
		clientBytes += len(terminal)
		select {
		case snapshot := <-snapshots:
			require.Equal(t, int64(len(requests[turn])), snapshot.ClientReceived)
			require.Equal(t, int64(clientBytes), snapshot.ClientSent, "terminal write must precede the snapshot")
			require.Equal(t, int64(clientBytes), snapshot.UpstreamReceived)
			require.Equal(t, int64(len(<-upstreamRequests)), snapshot.UpstreamSent)
		case <-ctx.Done():
			t.Fatal("turn traffic snapshot missing")
		}
	}
	_ = client.Close(coderws.StatusNormalClosure, "done")
	select {
	case <-serverDone:
	case <-ctx.Done():
		t.Fatal("relay did not finish")
	}
}
