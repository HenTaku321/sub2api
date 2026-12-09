//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type configuredRetryUpstream struct {
	*astraProCapturedUpstream
	afterFirst    func()
	authorization []string
}

func (u *configuredRetryUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	u.mu.Lock()
	u.authorization = append(u.authorization, req.Header.Get("Authorization"))
	u.mu.Unlock()
	resp, err := u.astraProCapturedUpstream.Do(req, proxy, id, concurrency)
	if u.afterFirst != nil {
		fn := u.afterFirst
		u.afterFirst = nil
		fn()
	}
	return resp, err
}

func TestAccountRetryResponsesUsesOneBudgetAndOriginalAccount(t *testing.T) {
	upstream := &configuredRetryUpstream{astraProCapturedUpstream: newAstraProCapturedUpstream(capacityShedHTTPOverloadResponse(""), capacityShedHTTPOverloadResponse(""), astra200())}
	h := newOpenAIResponsesFailoverTestHandler(t, upstream, func(accounts []service.Account) {
		accounts[0].Credentials["same_account_retry_enabled"] = true
		accounts[0].Credentials["pool_mode_retry_count"] = float64(1)
		accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{float64(503)}
		accounts[0].Credentials["same_account_retry_interval_seconds"] = float64(1)
		// The pool would now prefer account 2; the pending retry must remain on 1.
		upstream.afterFirst = func() { accounts[0].Priority = 99 }
	})
	c, rec := newAstraProFailoverContext(t, astraProRequestBody)
	start := time.Now()
	h.Responses(c)
	_, ids, bodies := upstream.snapshot()
	require.Equal(t, []int64{1, 1, 2}, ids)
	require.Equal(t, bodies[0], bodies[1], "retry must replay the same request")
	require.GreaterOrEqual(t, time.Since(start), time.Second)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestAccountRetryResponsesLongWaitStopsOnDisconnect(t *testing.T) {
	upstream := newAstraProCapturedUpstream(capacityShedHTTPOverloadResponse(""), astra200())
	h := newOpenAIResponsesFailoverTestHandler(t, upstream, func(accounts []service.Account) {
		accounts[0].Credentials["same_account_retry_enabled"] = true
		accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{float64(503)}
		accounts[0].Credentials["same_account_retry_interval_seconds"] = float64(600)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	c, _ := newOpenAIResponsesFailoverTestContext(t, ctx)
	start := time.Now()
	h.Responses(c)
	_, ids, _ := upstream.snapshot()
	require.Equal(t, []int64{1}, ids)
	require.Less(t, time.Since(start), 2*time.Second)
}

func TestAccountRetryWebSocketRefreshesAccountAfterWaiting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, unavailable := range []bool{false, true} {
		name := "refresh_credentials"
		if unavailable {
			name = "disabled_account_falls_back"
		}
		t.Run(name, func(t *testing.T) {
			success := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_retry\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")),
			}
			upstream := &configuredRetryUpstream{astraProCapturedUpstream: newAstraProCapturedUpstream(capacityShedHTTPOverloadResponse(""), success)}
			accounts := []service.Account{
				{
					ID: 1, Name: "retry", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Concurrency: 2,
					Credentials: map[string]any{
						"api_key": "sk-old", "base_url": "http://127.0.0.1:1", "pool_mode": true,
						"same_account_retry_enabled": true, "pool_mode_retry_count": 1,
						"pool_mode_retry_status_codes": []any{float64(503)}, "same_account_retry_interval_seconds": 1,
					},
					Extra: map[string]any{"openai_apikey_responses_websockets_v2_enabled": true, "openai_apikey_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge},
				},
				{
					ID: 2, Name: "fallback", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Concurrency: 2, Priority: 1,
					Credentials: map[string]any{"api_key": "sk-fallback", "base_url": "http://127.0.0.1:1"},
					Extra:       map[string]any{"openai_apikey_responses_websockets_v2_enabled": true, "openai_apikey_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge},
				},
			}
			upstream.afterFirst = func() {
				accounts[0].Priority = 99
				accounts[0].Schedulable = !unavailable
				// Replace the snapshot: an inner-loop retry would retain sk-old.
				credentials := make(map[string]any, len(accounts[0].Credentials))
				for key, value := range accounts[0].Credentials {
					credentials[key] = value
				}
				credentials["api_key"] = "sk-refreshed"
				accounts[0].Credentials = credentials
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Default.RateMultiplier = 1
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			cache := &concurrencyCacheMock{
				acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
				acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
			}
			concurrency := service.NewConcurrencyService(cache)
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(
				&openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}, nil, nil, nil, nil, nil, nil,
				cfg, nil, concurrency, service.NewBillingService(cfg, nil), nil, billing, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
			)
			h := &OpenAIGatewayHandler{
				gatewayService: gateway, billingCacheService: billing, apiKeyService: &service.APIKeyService{},
				concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second), maxAccountSwitches: 2,
			}
			groupID := int64(3133)
			apiKey := &service.APIKey{
				ID: 99, GroupID: &groupID, User: &service.User{ID: 100, Status: service.StatusActive},
				Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive},
			}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), apiKey)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 1})
				c.Next()
			})
			handlerDone := make(chan struct{})
			router.GET("/openai/v1/responses", func(c *gin.Context) {
				defer close(handlerDone)
				h.ResponsesWebSocket(c)
			})
			server := httptest.NewServer(router)
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/openai/v1/responses", nil)
			require.NoError(t, err)
			defer func() { _ = conn.CloseNow() }()
			start := time.Now()
			require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"hello"}`)))
			for {
				_, message, err := conn.Read(ctx)
				require.NoError(t, err)
				event := gjson.GetBytes(message, "type").String()
				require.NotContains(t, []string{"error", "response.failed"}, event, string(message))
				if event == "response.completed" {
					break
				}
			}
			require.GreaterOrEqual(t, time.Since(start), time.Second)
			_ = conn.CloseNow()
			select {
			case <-handlerDone:
			case <-ctx.Done():
				t.Fatal("websocket handler did not finish")
			}
			_, ids, _ := upstream.snapshot()
			upstream.mu.Lock()
			authorization := append([]string(nil), upstream.authorization...)
			upstream.mu.Unlock()
			if unavailable {
				require.Equal(t, []int64{1, 2}, ids)
				require.Equal(t, []string{"Bearer sk-old", "Bearer sk-fallback"}, authorization)
			} else {
				require.Equal(t, []int64{1, 1}, ids)
				require.Equal(t, []string{"Bearer sk-old", "Bearer sk-refreshed"}, authorization)
			}
			require.GreaterOrEqual(t, atomic.LoadInt32(&cache.releaseAccountCalled), int32(2))
		})
	}
}
