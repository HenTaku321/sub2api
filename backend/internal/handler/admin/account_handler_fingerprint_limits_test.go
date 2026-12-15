//go:build unit

package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type fingerprintLimitRepo struct {
	service.AccountRepository
	account *service.Account
}

func (r fingerprintLimitRepo) GetByID(context.Context, int64) (*service.Account, error) {
	return r.account, nil
}

type fingerprintLimitUpstream struct {
	service.HTTPUpstream
	started chan struct{}
	finish  chan struct{}
}

func (u *fingerprintLimitUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.started <- struct{}{}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-u.finish:
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"output_text":"short reply","status":"completed"}`))}, nil
	}
}

func TestAccountHandlerFingerprintSharesCapacity(t *testing.T) {
	for _, tc := range []struct {
		used, capacity int
		warmup         bool
	}{{0, 1, false}, {99, 100, true}, {1, 3, false}} {
		t.Run(fmt.Sprintf("%d_of_%d", tc.used, tc.capacity), func(t *testing.T) {
			server := miniredis.RunT(t)
			server.SetTime(time.Unix(1800000010, 0))
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			defer client.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cache := repository.NewConcurrencyCache(client, 15, 120)
			slots := service.NewConcurrencyService(cache)
			rpm := repository.NewRPMCache(client)
			account := &service.Account{
				ID: 42, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: tc.capacity,
				Extra: map[string]any{"base_rpm": 120}, Credentials: map[string]any{"api_key": "dummy", "base_url": "https://relay.example"},
			}
			for range tc.used {
				slot, err := slots.AcquireAccountSlot(ctx, account.ID, tc.capacity)
				require.NoError(t, err)
				require.True(t, slot.Acquired)
				defer slot.ReleaseFunc()
			}
			_, err := rpm.IncrementRPM(ctx, account.ID)
			require.NoError(t, err)
			repo := fingerprintLimitRepo{account: account}
			cfg := &config.Config{}
			up := &fingerprintLimitUpstream{started: make(chan struct{}, 4), finish: make(chan struct{}, 4)}
			gw := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, cfg, nil, slots, nil, nil, nil, up, nil, nil, nil, nil, nil, nil, nil, nil)
			gw.SetRPMCache(rpm)
			svc := service.NewAccountTestService(repo, nil, nil, nil, nil, up, cfg, nil)
			svc.SetOpenAIGatewayService(gw)
			h := &AccountHandler{accountTestService: svc, concurrencyService: slots, rpmCache: rpm}
			router := gin.New()
			router.POST("/api/v1/admin/accounts/:id/test", h.Test)
			rec := httptest.NewRecorder()
			body := fmt.Sprintf(`{"model_id":"gpt-5.4","mode":"fingerprint","fingerprint_concurrent":true,"fingerprint_warmup":%t}`, tc.warmup)
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/admin/accounts/42/test", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			done := make(chan struct{})
			go func() { defer close(done); router.ServeHTTP(rec, req) }()
			defer func() { cancel(); <-done }()

			// Hold requests in flight and check Redis before allowing a response.
			calls := 0
			check := func(inFlight int) {
				t.Helper()
				busy, err := cache.GetAccountConcurrency(ctx, account.ID)
				require.NoError(t, err)
				require.Equal(t, tc.used+inFlight, busy)
				count, err := rpm.GetRPM(ctx, account.ID)
				require.NoError(t, err)
				require.Equal(t, 1+calls, count)
			}
			run := func(n int) {
				t.Helper()
				for range n {
					select {
					case <-up.started:
						calls++
					case <-done:
						t.Fatal(rec.Body.String())
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
				check(n)
				for range n {
					up.finish <- struct{}{}
				}
			}
			if tc.warmup {
				run(1)
			}
			for remaining := 3; remaining > 0; {
				n := min(remaining, tc.capacity-tc.used)
				run(n)
				remaining -= n
			}
			<-done
			require.Contains(t, rec.Body.String(), `"type":"test_complete"`)
			check(0)
		})
	}
}
