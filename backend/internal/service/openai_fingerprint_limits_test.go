//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type fingerprintRPMStub struct {
	RPMCache
	reserve func(int64, int) (time.Duration, error)
}

func (r fingerprintRPMStub) TryReserveRPM(_ context.Context, id int64, limit int) (time.Duration, error) {
	return r.reserve(id, limit)
}

func TestAccountFingerprintWaitsWithoutHoldingSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		account := &Account{ID: 42, Concurrency: 1, Extra: map[string]any{"base_rpm": 1, "rpm_strategy": "sticky_exempt"}}
		svc, upstream := newFingerprintTestService(account, newJSONResponse(429, ""))
		cache := &stubConcurrencyCacheForTest{}
		calls := 0
		rpm := fingerprintRPMStub{reserve: func(id int64, limit int) (time.Duration, error) {
			if id != account.ID || limit != 1 {
				t.Errorf("unexpected RPM reservation for account %d with limit %d", id, limit)
			}
			calls++
			if calls == 1 {
				return time.Minute, nil
			}
			return 0, nil
		}}
		svc.openaiGatewayService = &OpenAIGatewayService{concurrencyService: NewConcurrencyService(cache), rpmCache: rpm}
		done := make(chan error, 1)
		go func() {
			_, err := svc.requestFingerprintSample(httptest.NewRequest(http.MethodPost, "/", nil), account, &fingerprintSample{}, "")
			done <- err
		}()
		synctest.Wait()
		require.Zero(t, calls, "a full account must not spend RPM")
		require.Empty(t, upstream.requests)
		cache.acquireResult = true
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, 1, calls)
		require.Empty(t, upstream.requests)
		require.Equal(t, []int64{42}, cache.releasedAccountIDs, "release the slot before waiting for RPM")
		require.ErrorContains(t, <-done, "429")
		require.Equal(t, 2, calls)
		require.Len(t, upstream.requests, 1)
		require.Equal(t, []int64{42, 42}, cache.releasedAccountIDs, "release again after an upstream error")
	})
}

func TestAccountFingerprintCancelOrFailClosed(t *testing.T) {
	for _, tc := range []string{"canceled", "deadline", "cache error", "missing RPM", "missing concurrency"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				account := &Account{ID: 42, Concurrency: 1, Extra: map[string]any{"base_rpm": 1}}
				svc, upstream := newFingerprintTestService(account)
				cache := &stubConcurrencyCacheForTest{acquireResult: true}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				gw := &OpenAIGatewayService{concurrencyService: NewConcurrencyService(cache)}
				gw.rpmCache = fingerprintRPMStub{reserve: func(int64, int) (time.Duration, error) {
					switch tc {
					case "canceled":
						cancel()
					case "cache error":
						return 0, errors.New("private redis error")
					}
					return time.Minute, nil
				}}
				if tc == "missing RPM" {
					gw.rpmCache = nil
				}
				if tc == "missing concurrency" {
					gw.concurrencyService = nil
				}
				svc.openaiGatewayService = gw
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
				_, err := svc.requestFingerprintSample(req, account, &fingerprintSample{}, "")
				require.Error(t, err)
				require.Empty(t, upstream.requests)
				switch tc {
				case "canceled":
					require.ErrorIs(t, err, context.Canceled)
					require.Len(t, cache.releasedAccountIDs, 1)
				case "deadline":
					require.ErrorContains(t, err, "timed out waiting")
				case "cache error":
					require.NotContains(t, err.Error(), "private redis error")
					require.Len(t, cache.releasedAccountIDs, 1)
				default:
					require.ErrorContains(t, err, "service unavailable")
				}
			})
		})
	}
}
