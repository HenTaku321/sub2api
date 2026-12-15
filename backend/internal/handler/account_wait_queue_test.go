package handler

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestAccountWaitQueuePinnedStaysQueued(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	svc := service.NewConcurrencyService(repository.NewConcurrencyCache(client, 15, 120))
	active, err := svc.AcquireAccountSlot(ctx, 42, 1)
	require.NoError(t, err)
	require.True(t, active.Acquired)
	t.Cleanup(active.ReleaseFunc)
	helper := NewConcurrencyHelper(svc, SSEPingFormatNone, 0)
	plan := &service.AccountWaitPlan{AccountID: 42, MaxConcurrency: 1, MaxWaiting: 1, Timeout: 5 * time.Second}
	c, rec := newHelperTestContext(http.MethodPost, "/v1/messages")
	route := &accountWaitRouting{pinned: true}
	calls := 0
	_, _, err = route.selectNext(ctx, nil, func(context.Context, map[int64]struct{}) (*service.AccountSelectionResult, service.OpenAIAccountScheduleDecision, error) {
		calls++
		return &service.AccountSelectionResult{Account: &service.Account{ID: 42}, WaitPlan: plan}, service.OpenAIAccountScheduleDecision{}, nil
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		started := false
		release, waitErr := helper.waitForAccount(c, 42, plan, false, &started, route)
		if release != nil {
			release()
		}
		done <- waitErr
	}()
	require.Eventually(t, func() bool {
		count, err := svc.GetAccountWaitingCount(ctx, 42)
		return err == nil && count == 1
	}, time.Second, 5*time.Millisecond)
	other, _ := newHelperTestContext(http.MethodPost, "/v1/messages")
	_, err = helper.AcquireAccountSlotWithWaitPlan(other, 42, plan, false, new(bool))
	require.ErrorAs(t, err, new(*WaitQueueFullError))
	notified, err := svc.RerouteAccountWaitQueue(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 1, notified)
	require.Eventually(t, func() bool { return !server.Exists("wait:reroute:account:42") }, time.Second, 5*time.Millisecond)
	count, err := svc.GetAccountWaitingCount(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	active.ReleaseFunc()
	select {
	case err := <-done:
		require.NoError(t, err)
		require.Equal(t, 1, calls, "pinned waiter must not reselect even on admin notification")
		require.Empty(t, rec.Body.String())
	case <-time.After(3 * time.Second):
		t.Fatal("waiter failed to acquire the original slot")
	}
}

func TestAccountWaitQueueDisconnectReleasesTicket(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	svc := service.NewConcurrencyService(repository.NewConcurrencyCache(client, 15, 120))
	active, err := svc.AcquireAccountSlot(ctx, 42, 1)
	require.NoError(t, err)
	require.True(t, active.Acquired)
	defer active.ReleaseFunc()
	c, _ := newHelperTestContext(http.MethodPost, "/v1/messages")
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.Request = c.Request.WithContext(reqCtx)
	helper := NewConcurrencyHelper(svc, SSEPingFormatNone, 0)
	plan := &service.AccountWaitPlan{AccountID: 42, MaxConcurrency: 1, MaxWaiting: 1, Timeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() {
		_, err := helper.AcquireAccountSlotWithWaitPlan(c, 42, plan, false, new(bool))
		done <- err
	}()
	require.Eventually(t, func() bool {
		count, err := svc.GetAccountWaitingCount(ctx, 42)
		return err == nil && count == 1
	}, time.Second, 5*time.Millisecond)
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("disconnected waiter still polling")
	}
	count, err := svc.GetAccountWaitingCount(ctx, 42)
	require.NoError(t, err)
	require.Zero(t, count)
	notified, err := svc.RerouteAccountWaitQueue(ctx, 42)
	require.NoError(t, err)
	require.Zero(t, notified)
}
