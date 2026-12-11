package service

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type stubRPMCache struct {
	mu          sync.Mutex
	counts      map[int64]int
	increments  map[int64]int
	batchCalled int
}

func (c *stubRPMCache) IncrementRPM(_ context.Context, accountID int64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = make(map[int64]int)
	}
	if c.increments == nil {
		c.increments = make(map[int64]int)
	}
	c.counts[accountID]++
	c.increments[accountID]++
	return c.counts[accountID], nil
}

func (c *stubRPMCache) GetRPM(_ context.Context, accountID int64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[accountID], nil
}

func (c *stubRPMCache) GetRPMBatch(_ context.Context, accountIDs []int64) (map[int64]int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.batchCalled++
	out := make(map[int64]int, len(accountIDs))
	for _, id := range accountIDs {
		out[id] = c.counts[id]
	}
	return out, nil
}

func TestGatewayService_IsAccountSchedulableForRPM_AllPlatforms(t *testing.T) {
	rpmCache := &stubRPMCache{counts: map[int64]int{
		1: 10, // at base_rpm=10 -> yellow (sticky only)
		2: 12, // at base_rpm+buffer=12 -> red (blocked)
		3: 5,  // below base_rpm=10 -> green
	}}
	svc := &GatewayService{rpmCache: rpmCache}
	ctx := context.Background()

	accYellow := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeAPIKey, Extra: map[string]any{"base_rpm": 10}}
	accRed := &Account{ID: 2, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{"base_rpm": 10}}
	accGreen := &Account{ID: 3, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Extra: map[string]any{"base_rpm": 10}}

	ctx = svc.withRPMPrefetch(ctx, []Account{*accYellow, *accRed, *accGreen})
	require.Equal(t, 1, rpmCache.batchCalled)

	require.False(t, svc.isAccountSchedulableForRPM(ctx, accYellow, false))
	require.True(t, svc.isAccountSchedulableForRPM(ctx, accYellow, true))
	require.False(t, svc.isAccountSchedulableForRPM(ctx, accRed, true))
	require.False(t, svc.isAccountSchedulableForRPM(ctx, accRed, false))
	require.True(t, svc.isAccountSchedulableForRPM(ctx, accGreen, false))
}

func TestOpenAIGatewayService_IsAccountSchedulableForRPM_AndReportResult(t *testing.T) {
	rpmCache := &stubRPMCache{counts: map[int64]int{
		10: 10, // yellow for base_rpm=10, floor buffer=2
		11: 12, // red for base_rpm=10, floor buffer=2
		12: 9,  // green
		13: 50, // sticky_exempt -> yellow even when far over base_rpm
	}}
	svc := &OpenAIGatewayService{}
	svc.SetRPMCache(rpmCache)
	ctx := context.Background()

	accYellow := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"base_rpm": 10}}
	accRed := &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"base_rpm": 10}}
	accGreen := &Account{ID: 12, Platform: PlatformGrok, Type: AccountTypeAPIKey, Extra: map[string]any{"base_rpm": 10}}
	accStickyExempt := &Account{ID: 13, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"base_rpm": 10, "rpm_strategy": "sticky_exempt"}}
	accUnlimited := &Account{ID: 14, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

	ctx = svc.withRPMPrefetch(ctx, []Account{*accYellow, *accRed, *accGreen, *accStickyExempt, *accUnlimited})
	require.Equal(t, 1, rpmCache.batchCalled)

	require.False(t, svc.isAccountSchedulableForRPM(ctx, accYellow, false))
	require.True(t, svc.isAccountSchedulableForRPM(ctx, accYellow, true))
	require.False(t, svc.isAccountSchedulableForRPM(ctx, accRed, true))
	require.True(t, svc.isAccountSchedulableForRPM(ctx, accGreen, false))
	require.False(t, svc.isAccountSchedulableForRPM(ctx, accStickyExempt, false))
	require.True(t, svc.isAccountSchedulableForRPM(ctx, accStickyExempt, true))
	require.True(t, svc.isAccountSchedulableForRPM(ctx, accUnlimited, false))

	// ReportOpenAIAccountScheduleResult should increment RPM only on success and when base_rpm > 0.
	svc.ReportOpenAIAccountScheduleResult(accGreen, "gpt-5.1", false, nil)
	require.Equal(t, 0, rpmCache.increments[accGreen.ID])

	svc.ReportOpenAIAccountScheduleResult(accGreen, "gpt-5.1", true, nil)
	require.Equal(t, 1, rpmCache.increments[accGreen.ID])

	svc.ReportOpenAIAccountScheduleResult(accUnlimited, "gpt-5.1", true, nil)
	require.Equal(t, 0, rpmCache.increments[accUnlimited.ID])
}
