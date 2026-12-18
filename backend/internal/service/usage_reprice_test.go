//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestRepriceMissingAndLegacy(t *testing.T) {
	b := NewBillingService(&config.Config{}, nil)
	g := &Group{ID: 4, Platform: PlatformAnthropic}
	key := &APIKey{GroupID: &g.ID, Group: g}
	gw := &GatewayService{billingService: b, resolver: NewModelPricingResolver(nil, b)}
	model := "gemini-4-neon-any"
	ctx := context.Background()
	now := time.Now()
	result := &ForwardResult{Model: model, Usage: ClaudeUsage{InputTokens: 184781, OutputTokens: 1052}}
	zero := gw.calculateTokenCost(ctx, result, key, model, 1, now)
	require.True(t, zero.missingPrice)
	bc := UsageBillingContext{Models: []string{model}, Platform: g.Platform, PricingAt: now, UpstreamFactor: 1}
	l := UsageLog{ID: 1, GroupID: &g.ID, UserID: 2, AccountID: 3, APIKeyID: 5, RateMultiplier: 1, RequestID: "test", Model: model, CreatedAt: now, InputTokens: 184781, OutputTokens: 1052}
	in, out := 3e-6, 15e-6
	g.ModelPricing = []ChannelModelPricing{{Models: []string{model}, InputPrice: &in, OutputPrice: &out}}
	calc := RepriceCalculator{Billing: b}
	quote := func() RepriceItem { return calc.Quote(ctx, g, &l, model) }
	require.Equal(t, "review", quote().Category)
	l.recordZeroPricing(zero, bc, false, false)
	require.Equal(t, "eligible", quote().Category)
	require.Equal(t, 0.570123, quote().Cost.ActualCost)
	live := gw.calculateTokenCost(ctx, result, key, model, 1, now)
	require.InDelta(t, live.ActualCost, quote().Cost.ActualCost, 1e-10)
	l.recordZeroPricing(zero, bc, false, true)
	require.Equal(t, "simple", quote().Reason)
	l.recordZeroPricing(zero, bc, true, false)
	require.Equal(t, "unsupported", quote().Reason)
	l.recordZeroPricing(&CostBreakdown{}, bc, false, false)
	require.Equal(t, "free", quote().Reason)
	l.BillingContext = nil
	l.ImageCount = 1
	require.Equal(t, "skipped", quote().Category)
	l.ImageCount = 0
	l.RateMultiplier = 0
	require.Equal(t, "free", quote().Reason)
	l.RateMultiplier = 1
	l.TotalCost = 1
	require.Equal(t, "priced", quote().Reason)
	l.TotalCost = 0
	l.InputTokens = 0
	l.OutputTokens = 0
	require.Equal(t, "tokens", quote().Reason)
}

func TestRepriceStreamCrossesWindowBoundary(t *testing.T) {
	boundary := time.Date(2025, time.December, 18, 0, 0, 0, 0, time.UTC)
	start, logged := boundary.Add(-time.Minute), boundary.Add(time.Minute)
	price := 3e-6
	g := &Group{ID: 1, Platform: PlatformAnthropic, ModelPricing: []ChannelModelPricing{{Models: []string{"alias"}, InputPrice: &price}}}
	l := &UsageLog{GroupID: &g.ID, UserID: 1, APIKeyID: 2, AccountID: 3, RequestID: "stream", Model: "alias", InputTokens: 100, RateMultiplier: 1, CreatedAt: logged,
		BillingContext: &UsageBillingContext{Reason: "missing_price", PricingAt: start, UpstreamFactor: 1}}
	calc := RepriceCalculator{Billing: NewBillingService(&config.Config{}, nil)}
	key := &APIKey{RateLimit1d: 1, Window1dStart: &boundary, RateLimit7d: 1, Window7dStart: &start}
	item := calc.Quote(context.Background(), g, l, l.Model)
	require.Equal(t, "eligible", item.Category)
	item.AddKey(key, logged)
	require.Equal(t, []string{"key_7d"}, item.Effects)
	require.Equal(t, logged, item.CreatedAt)

	// Legacy rows have no request timestamp and must be selected manually.
	l.BillingContext = nil
	item = calc.Quote(context.Background(), g, l, l.Model)
	require.Equal(t, "review", item.Category)
	item.AddKey(key, logged)
	require.Equal(t, []string{"key_1d", "key_7d"}, item.Effects)
}

func TestRepriceMatchesWinningCardOnly(t *testing.T) {
	g := &Group{ModelPricing: []ChannelModelPricing{{Models: []string{"alias-*"}}, {Models: []string{"alias-a", "other"}}}}
	f := RepriceFilter{Models: []string{"alias-*"}}
	require.Empty(t, f.Match(g, []string{"alias-a", "alias-b"}))
	require.Equal(t, "alias-b", f.Match(g, []string{"no-price", "alias-b"}))
	f.Models = []string{"other"}
	require.Empty(t, f.Match(g, []string{"alias-a"}))
	require.Equal(t, "other:tag", f.Match(g, []string{"other:tag"}))
}

type repriceQuotaFake struct {
	*fakeQuotaRepo
	adjustment UserPlatformQuotaRecord
}

func (f *repriceQuotaFake) PlatformAdjustment(context.Context, int64, string) (UserPlatformQuotaRecord, error) {
	return f.adjustment, nil
}
func (f *repriceQuotaFake) InvalidateAdjustment(context.Context, int64, string) error { return nil }
func TestRepriceQuotaNotIncludedInBaseSnapshot(t *testing.T) {
	limit := 10.0
	repo := &repriceQuotaFake{&fakeQuotaRepo{rec: &UserPlatformQuotaRecord{DailyLimitUSD: &limit, DailyUsageUSD: 9, DailyWindowStart: currentDayStart()}}, UserPlatformQuotaRecord{DailyUsageUSD: 1, DailyWindowStart: currentDayStart()}}
	cache := &fakeFullCache{}
	s := newServiceForPreflight(t, repo, cache)
	for range 2 {
		require.Error(t, s.checkUserPlatformQuotaEligibility(context.Background(), 1, "anthropic"))
		require.Equal(t, 9., cache.entry.DailyUsageUSD)
	}
	past := time.Now().Add(-48 * time.Hour)
	repo.adjustment.DailyWindowStart = &past
	require.NoError(t, s.checkUserPlatformQuotaEligibility(context.Background(), 1, "anthropic"))
}
