package repository

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestGatewayCachePriorityFailback(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewGatewayCache(client).(service.OpenAIPriorityFailbackCache)
	reserve := func(group int64, session, model string, restart bool) bool {
		t.Helper()
		ok, err := cache.ReserveOpenAIPriorityFailback(context.Background(), group, session, model, 5*time.Minute, restart)
		require.NoError(t, err)
		return ok
	}
	require.False(t, reserve(1, "session", "model", true))
	require.True(t, reserve(2, "session", "model", false))
	require.True(t, reserve(1, "other", "model", false))
	require.True(t, reserve(1, "session", "other", false))
	mr.FastForward(4 * time.Minute)
	require.False(t, reserve(1, "session", "model", false))
	mr.FastForward(time.Minute)
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			ok, err := cache.ReserveOpenAIPriorityFailback(context.Background(), 1, "session", "model", 5*time.Minute, false)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, winners.Load())
	mr.FastForward(3 * time.Minute)
	require.False(t, reserve(1, "session", "model", true))
	mr.FastForward(2 * time.Minute)
	require.False(t, reserve(1, "session", "model", false))
	mr.FastForward(3 * time.Minute)
	require.True(t, reserve(1, "session", "model", false))
}
