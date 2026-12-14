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

func TestAccountWaitQueueClearStopsPolling(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	svc := service.NewConcurrencyService(repository.NewConcurrencyCache(client, 15, 120))
	active, err := svc.AcquireAccountSlot(ctx, 42, 1)
	require.NoError(t, err)
	require.True(t, active.Acquired)
	defer active.ReleaseFunc()
	helper := NewConcurrencyHelper(svc, SSEPingFormatNone, 0)
	plan := &service.AccountWaitPlan{AccountID: 42, MaxConcurrency: 1, MaxWaiting: 1, Timeout: 5 * time.Second}
	c, rec := newHelperTestContext(http.MethodPost, "/v1/messages")
	done := make(chan error, 1)
	go func() {
		started := false
		release, waitErr := helper.AcquireAccountSlotWithWaitPlan(c, 42, plan, false, &started)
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
	cleared, err := svc.ClearAccountWaitQueue(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 1, cleared)
	select {
	case err := <-done:
		require.ErrorIs(t, err, service.ErrAccountWaitQueueCleared)
		(&GatewayHandler{}).handleConcurrencyError(c, err, "account", false)
		require.Equal(t, http.StatusTooManyRequests, rec.Code)
		require.Contains(t, rec.Body.String(), "gateway_queue_cleared")
	case <-time.After(3 * time.Second):
		t.Fatal("cleared waiter still polling")
	}
}

func TestAccountWaitQueueClearAfterStreamStarted(t *testing.T) {
	c, rec := newHelperTestContext(http.MethodPost, "/v1/messages")
	c.Header("Content-Type", "text/event-stream")
	_, err := c.Writer.WriteString(string(SSEPingFormatClaude))
	require.NoError(t, err)
	c.Writer.Flush()
	(&GatewayHandler{}).handleConcurrencyError(c, service.ErrAccountWaitQueueCleared, "account", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "gateway_queue_cleared")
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
	cleared, err := svc.ClearAccountWaitQueue(ctx, 42)
	require.NoError(t, err)
	require.Zero(t, cleared)
}
