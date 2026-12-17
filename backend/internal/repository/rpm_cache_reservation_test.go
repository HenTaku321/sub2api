//go:build unit

package repository

import (
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestTryReserveRPMSharedWindow(t *testing.T) {
	ctx := t.Context()
	server := miniredis.RunT(t)
	now := time.Unix(1800000059, 750000000)
	server.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	cache := &RPMCacheImpl{rdb: client}
	_, err := cache.IncrementRPM(ctx, 42) // normal API traffic
	require.NoError(t, err)

	// All contenders race for the same last request of the minute.
	var workers sync.WaitGroup
	var waits [12]time.Duration
	var errs [12]error
	for i := range waits {
		workers.Go(func() { waits[i], errs[i] = cache.TryReserveRPM(ctx, 42, 2) })
	}
	workers.Wait()
	granted := 0
	for i, wait := range waits {
		require.NoError(t, errs[i])
		if wait == 0 {
			granted++
		} else {
			require.Equal(t, 250*time.Millisecond, wait)
		}
	}
	require.Equal(t, 1, granted)
	count, err := cache.GetRPM(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 2, count)

	server.SetTime(now.Add(time.Second))
	wait, err := cache.TryReserveRPM(ctx, 42, 2)
	require.NoError(t, err)
	require.Zero(t, wait)
	key, err := cache.currentMinuteKey(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, rpmKeyTTL, server.TTL(key))
	counts, err := cache.GetRPMBatch(ctx, []int64{42})
	require.NoError(t, err)
	require.Equal(t, 1, counts[42])
}

func TestTryReserveRPMLeavesRoomForPendingAPIRequests(t *testing.T) {
	ctx := t.Context()
	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1800000010, 0))
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	cache := &RPMCacheImpl{rdb: client}
	slots := NewConcurrencyCache(client, 15, 120)
	for _, id := range []string{"api", "probe1" + service.ReservedRPMSlotSuffix, "probe2" + service.ReservedRPMSlotSuffix} {
		ok, err := slots.AcquireAccountSlot(ctx, 42, 3, id)
		require.NoError(t, err)
		require.True(t, ok)
	}
	wait, err := cache.TryReserveRPM(ctx, 42, 2)
	require.NoError(t, err)
	require.Zero(t, wait)
	wait, err = cache.TryReserveRPM(ctx, 42, 2)
	require.NoError(t, err)
	require.Positive(t, wait)
	require.NoError(t, slots.ReleaseAccountSlot(ctx, 42, "api"))
	count, err := cache.IncrementRPM(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	wait, err = cache.TryReserveRPM(ctx, 42, 2)
	require.NoError(t, err)
	require.Equal(t, 50*time.Second, wait)
}
