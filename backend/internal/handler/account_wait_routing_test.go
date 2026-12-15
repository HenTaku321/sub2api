//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestAccountWaitQueueGatewaySessionTransfer(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := service.WithAccountRetryState(context.WithValue(context.Background(), ctxkey.ForcePlatform, service.PlatformAnthropic))
	slots := service.NewConcurrencyService(repository.NewConcurrencyCache(client, 15, 120))
	sticky := repository.NewGatewayCache(client)
	sessions := repository.NewSessionLimitCache(client, 5)
	accounts := preContentAccounts(2)
	for i := range accounts {
		accounts[i].Platform = service.PlatformAnthropic
		accounts[i].Type = service.AccountTypeOAuth
		accounts[i].Extra = map[string]any{"max_sessions": 2}
	}
	a, b := accounts[0].ID, accounts[1].ID
	const hash = "gateway-wait"
	require.NoError(t, sticky.SetSessionAccountID(ctx, 0, hash, a, time.Hour))
	active, err := slots.AcquireAccountSlot(ctx, a, 1)
	require.NoError(t, err)
	require.True(t, active.Acquired)
	defer active.ReleaseFunc()
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.Scheduling = config.GatewaySchedulingConfig{
		LoadBatchEnabled: true, StickySessionMaxWaiting: 1, FallbackMaxWaiting: 1,
		StickySessionWaitTimeout: time.Second, FallbackWaitTimeout: time.Second,
	}
	repo := &grokCredentialHandlerRepo{accounts: accounts}
	gw := service.NewGatewayService(repo, nil, nil, nil, nil, nil, nil, sticky, cfg, nil, slots,
		nil, nil, nil, nil, nil, nil, nil, sessions, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	var route accountWaitRouting
	defer route.close()
	pick := func() *service.AccountSelectionResult {
		sel, err := route.selectGateway(gw, ctx, nil, hash, "", nil, "", 0)
		require.NoError(t, err)
		require.NotNil(t, sel)
		return sel
	}
	service.SetAccountRetryTarget(ctx, a)
	retry := pick()
	require.NotNil(t, retry.WaitPlan)
	require.True(t, retry.WaitPlan.Pinned)
	require.False(t, route.tryReroute(ctx, a))
	original := pick()
	require.Equal(t, a, original.Account.ID)
	require.NotNil(t, original.WaitPlan)
	checkSession := func(id int64, want bool) {
		active, err := sessions.IsSessionActive(ctx, id, hash)
		require.NoError(t, err)
		require.Equal(t, want, active)
	}
	checkSession(a, true)
	c, _ := newHelperTestContext(http.MethodPost, "/v1/messages")
	c.Request = c.Request.WithContext(ctx)
	helper := NewConcurrencyHelper(slots, SSEPingFormatNone, 0)
	_, err = helper.waitForAccount(c, a, original.WaitPlan, false, new(bool), &route)
	require.ErrorIs(t, err, errAccountRescheduled)
	next := pick()
	require.True(t, next.Acquired)
	defer next.ReleaseFunc()
	require.Equal(t, b, next.Account.ID)
	require.NoError(t, next.SelectionCtx.Err())
	checkSession(a, false)
	checkSession(b, true)
	bound, err := sticky.GetSessionAccountID(ctx, 0, hash)
	require.NoError(t, err)
	require.Equal(t, a, bound)
	require.NoError(t, gw.BindAdmittedSession(ctx, nil, hash, next))
	bound, err = sticky.GetSessionAccountID(ctx, 0, hash)
	require.NoError(t, err)
	require.Equal(t, b, bound)
}

type queueHeartbeatRecorder struct {
	*httptest.ResponseRecorder
	flushed chan struct{}
}

func (r *queueHeartbeatRecorder) Flush() {
	r.ResponseRecorder.Flush()
	select {
	case r.flushed <- struct{}{}:
	default:
	}
}

func TestAccountWaitQueueOpenAIReroutesOnce(t *testing.T) {
	for _, mode := range []string{"sticky", "queue full", "manual", "automatic", "short wait", "no alternative", "third account", "concurrent rebind"} {
		t.Run(mode, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			ctx := context.Background()
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			cache := repository.NewConcurrencyCache(client, 15, 120)
			slots := service.NewConcurrencyService(cache)
			sticky := repository.NewGatewayCache(client)
			groupID := int64(9101)
			const session = "queue-test"
			key := "openai:" + service.DeriveSessionHashFromSeed(session)
			accounts := preContentAccounts(2)
			if mode == "third account" {
				accounts = preContentAccounts(3)
			}
			a, b := accounts[0].ID, accounts[1].ID
			require.NoError(t, sticky.SetSessionAccountID(ctx, groupID, key, a, time.Hour))
			reserve := func(id int64) func() {
				s, err := slots.AcquireAccountSlot(ctx, id, 1)
				require.NoError(t, err)
				require.True(t, s.Acquired)
				return s.ReleaseFunc
			}
			releaseA := reserve(a)
			want := b
			if mode == "third account" {
				defer reserve(b)()
				want = accounts[2].ID
			}
			var releaseB func()
			if mode == "manual" || mode == "automatic" || mode == "short wait" || mode == "no alternative" || mode == "concurrent rebind" {
				releaseB = reserve(b)
			}
			if mode == "queue full" {
				w, err := slots.BeginAccountWait(ctx, a, 1)
				require.NoError(t, err)
				require.NotNil(t, w)
				defer w.Close()
			}
			repo := &grokCredentialHandlerRepo{accounts: accounts}
			upstream := &preContentFailoverUpstream{respond: func(int) (*http.Response, error) {
				return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
			}}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.Scheduling = config.GatewaySchedulingConfig{
				LoadBatchEnabled: mode != "queue full" && mode != "third account", StickySessionMaxWaiting: 1, FallbackMaxWaiting: 1,
				StickySessionWaitTimeout: 5 * time.Second, FallbackWaitTimeout: 5 * time.Second,
			}
			if mode == "short wait" {
				cfg.Gateway.Scheduling.StickySessionWaitTimeout = time.Second
				cfg.Gateway.Scheduling.FallbackWaitTimeout = time.Second
			}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gw := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, sticky, cfg, nil, slots,
				service.NewBillingService(cfg, nil), nil, billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gw, slots, billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			h.concurrencyHelper.pingInterval = 10 * time.Millisecond
			apiKey := &service.APIKey{ID: 9102, GroupID: &groupID,
				User:  &service.User{ID: 9103, Status: service.StatusActive},
				Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, AllowMessagesDispatch: true},
			}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), apiKey)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
			})
			router.POST("/v1/messages", h.Messages)
			router.POST("/v1/responses", h.Responses)
			rec := &queueHeartbeatRecorder{httptest.NewRecorder(), make(chan struct{}, 1)}
			path, body := "/v1/responses", `{"model":"gpt-5.4","input":"hello","stream":true}`
			if mode == "sticky" || mode == "no alternative" {
				path, body = "/v1/messages", `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true}`
			}
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("session-id", session)
			done := make(chan struct{})
			go func() { defer close(done); router.ServeHTTP(rec, req) }()
			if releaseB != nil {
				select {
				case <-rec.flushed:
				case <-time.After(time.Second):
					t.Fatal("no heartbeat while waiting")
				}
				count, err := slots.GetAccountWaitingCount(ctx, a)
				require.NoError(t, err)
				require.Equal(t, 1, count)
				require.GreaterOrEqual(t, repo.selectorCalls(), 2)
				require.Zero(t, upstream.calls())
				bound, err := sticky.GetSessionAccountID(ctx, groupID, key)
				require.NoError(t, err)
				require.Equal(t, a, bound)
				if mode == "concurrent rebind" {
					require.NoError(t, sticky.SetSessionAccountID(ctx, groupID, key, 9999, time.Hour))
				}
				if mode != "no alternative" {
					releaseB()
				}
				if mode != "automatic" && mode != "short wait" {
					notified, err := slots.RerouteAccountWaitQueue(ctx, a)
					require.NoError(t, err)
					require.Equal(t, 1, notified)
				}
				if mode == "no alternative" {
					require.Eventually(t, func() bool {
						return repo.selectorCalls() >= 3
					}, time.Second, 5*time.Millisecond)
					want = a
					releaseA()
				}
			}
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				t.Fatal("queued request stuck")
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "answer from second account")
			require.NotContains(t, rec.Body.String(), "event: error")
			require.Equal(t, []int64{want}, upstream.hits)
			if releaseB != nil {
				require.Contains(t, rec.Body.String(), string(SSEPingFormatComment))
			}
			bound, err := sticky.GetSessionAccountID(ctx, groupID, key)
			require.NoError(t, err)
			if mode == "concurrent rebind" {
				require.EqualValues(t, 9999, bound)
			} else {
				require.Equal(t, want, bound)
			}
			users, err := cache.GetUserConcurrency(ctx, apiKey.User.ID)
			require.NoError(t, err)
			require.Zero(t, users)
			count, err := cache.GetAccountConcurrency(ctx, want)
			require.NoError(t, err)
			require.Zero(t, count)
			waiting, err := slots.GetAccountWaitingCount(ctx, a)
			require.NoError(t, err)
			if mode == "queue full" {
				require.Equal(t, 1, waiting)
			} else {
				require.Zero(t, waiting)
			}
		})
	}
}
