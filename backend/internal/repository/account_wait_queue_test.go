package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestAccountWaitQueueClearAcrossInstances(t *testing.T) {
	server := miniredis.RunT(t)
	instance := func() *service.ConcurrencyService {
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		return service.NewConcurrencyService(NewConcurrencyCache(client, 15, 120))
	}
	gateway, admin := instance(), instance()
	ctx := context.Background()
	running, err := gateway.AcquireAccountSlot(ctx, 10, 1)
	require.NoError(t, err)
	require.True(t, running.Acquired)
	enqueue := func(id int64) *service.AccountWait {
		waiter, err := gateway.BeginAccountWait(ctx, id, 2)
		require.NoError(t, err)
		require.NotNil(t, waiter)
		return waiter
	}
	first, second, other := enqueue(10), enqueue(10), enqueue(11)
	defer other.Close()
	full, err := gateway.BeginAccountWait(ctx, 10, 2)
	require.NoError(t, err)
	require.Nil(t, full)
	blocked, err := first.TryAcquire(ctx, 1)
	require.NoError(t, err)
	require.False(t, blocked.Acquired)

	cleared, err := admin.ClearAccountWaitQueue(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 2, cleared)
	counts, err := admin.GetAccountWaitingCountBatch(ctx, []int64{10, 11})
	require.NoError(t, err)
	require.Equal(t, map[int64]int{10: 0, 11: 1}, counts)
	active, err := admin.GetAccountConcurrencyBatch(ctx, []int64{10})
	require.NoError(t, err)
	require.Equal(t, 1, active[10])

	next := enqueue(10)
	second.Close() // late disconnect must not subtract from the new queue
	running.ReleaseFunc()
	_, err = first.TryAcquire(ctx, 1) // even a free slot cannot revive a cleared ticket
	require.ErrorIs(t, err, service.ErrAccountWaitQueueCleared)
	first.Close()
	count, err := gateway.GetAccountWaitingCount(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	admitted, err := next.TryAcquire(ctx, 1)
	require.NoError(t, err)
	require.True(t, admitted.Acquired)
	defer admitted.ReleaseFunc()
	cleared, err = admin.ClearAccountWaitQueue(ctx, 10)
	require.NoError(t, err)
	require.Zero(t, cleared, "admission removes the ticket before Close")
	next.Close()
	loads, err := gateway.GetAccountsLoadBatchFresh(ctx, []service.AccountWithConcurrency{{ID: 10, MaxConcurrency: 1}})
	require.NoError(t, err)
	require.Equal(t, 1, loads[10].CurrentConcurrency)
	require.Zero(t, loads[10].WaitingCount)
}

func TestAccountWaitQueueStartupPreservesLiveTicketsUntilExpiry(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	cache := NewConcurrencyCache(client, 15, 10).(*concurrencyCache)
	require.NoError(t, client.Set(ctx, accountWaitKey(9), 3, time.Minute).Err())
	ok, err := cache.EnqueueAccountWait(ctx, 10, 1, "other-1")
	require.NoError(t, err)
	require.True(t, ok)
	server.FastForward(5 * time.Second)
	for range 2 { // both the legacy sweep and subsequent index-only startup
		require.NoError(t, client.Set(ctx, accountWaitKey(10), 7, time.Minute).Err())
		require.NoError(t, cache.CleanupStaleProcessSlots(ctx, "new-"))
		require.False(t, server.Exists(accountWaitKey(9)))
		count, err := cache.GetAccountWaitingCount(ctx, 10)
		require.NoError(t, err)
		require.Equal(t, 1, count)
		require.Equal(t, 10*time.Second, server.TTL(accountWaitKey(10)))
		ok, err = cache.EnqueueAccountWait(ctx, 10, 1, "new-1")
		require.NoError(t, err)
		require.False(t, ok)
	}
	server.FastForward(11 * time.Second)
	require.False(t, server.Exists(accountWaitKey(10)))
	require.False(t, server.Exists(accountWaitTicketsKey(10)))
}
