package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountRetryClientConn struct {
	next   []byte
	writes [][]byte
}

func (c *accountRetryClientConn) Read(context.Context) (coderws.MessageType, []byte, error) {
	if c.next == nil {
		return coderws.MessageText, nil, io.EOF
	}
	message := c.next
	c.next = nil
	return coderws.MessageText, message, nil
}
func (c *accountRetryClientConn) Write(_ context.Context, _ coderws.MessageType, message []byte) error {
	c.writes = append(c.writes, append([]byte(nil), message...))
	return nil
}
func (*accountRetryClientConn) Close(coderws.StatusCode, string) error { return nil }
func (*accountRetryClientConn) CloseNow() error                        { return nil }
func (*accountRetryClientConn) SetReadLimit(int64)                     {}
func (*accountRetryClientConn) Ping(context.Context) error             { return nil }

func TestAccountRetryNativeWebSocketNeverReplaysFirstTurnAfterContinuation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, continuation := range []bool{false, true} {
		name := "first_turn_can_retry"
		if continuation {
			name = "later_turn_without_replay_history_stops"
		}
		t.Run(name, func(t *testing.T) {
			cfg := newOpenAIWSV2TestConfig()
			cfg.Gateway.OpenAIWS.MinIdlePerAccount = 0
			cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
			cfg.Security.URLAllowlist.Enabled = false
			upstream := &openAIWSCaptureConn{}
			client := &accountRetryClientConn{}
			if continuation {
				upstream.events = append(upstream.events, []byte(`{"type":"response.completed","response":{"id":"resp_first","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`))
				client.next = []byte(`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_first","input":"second turn"}`)
			}
			upstream.events = append(upstream.events, []byte(`{"type":"error","status":503,"error":{"type":"server_error","message":"try later"}}`))
			pool := newOpenAIWSConnPool(cfg)
			pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: upstream})
			t.Cleanup(pool.Close)
			svc := &OpenAIGatewayService{
				cfg: cfg, cache: &stubGatewayCache{}, httpUpstream: &httpUpstreamRecorder{},
				openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool,
			}
			account := &Account{
				ID: 5501, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
				Status: StatusActive, Schedulable: true, Concurrency: 1,
				Credentials: map[string]any{"api_key": "sk-test", "same_account_retry_enabled": true, "pool_mode_retry_status_codes": []any{float64(503)}},
				Extra:       map[string]any{"responses_websockets_v2_enabled": true},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil).WithContext(ctx)
			err := svc.ProxyResponsesWebSocketFromClient(ctx, c, client, account, "sk-test", []byte(`{"type":"response.create","model":"gpt-5.1","input":"first turn"}`), nil)
			var failure *UpstreamFailoverError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, http.StatusServiceUnavailable, failure.StatusCode)
			require.True(t, failure.RetryableOnSameAccount)
			retryPayload, currentTurn := OpenAIWSCurrentTurnRetryPayload(err)
			require.Equal(t, continuation, currentTurn)
			require.Empty(t, retryPayload, "an unsafe continuation must never fall back to the original first message")
			if continuation {
				require.Len(t, client.writes, 1, "only the successful first turn is visible to the client")
			} else {
				require.Empty(t, client.writes, "configured errors must reach the retry loop before client output")
			}
		})
	}
}
