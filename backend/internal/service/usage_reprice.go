package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

// Stored only on zero-cost requests. A nil context cannot establish why a request was free.
type UsageBillingContext struct {
	Reason          string    `json:"reason"`
	Models          []string  `json:"models"`
	Platform        string    `json:"platform"`
	PricingAt       time.Time `json:"pricing_at"`
	UpstreamFactor  float64   `json:"upstream_factor"`
	LongContextGate *bool     `json:"long_context_gate,omitempty"`
	ModelExempt     bool      `json:"model_exempt,omitempty"`
	FastStandard    bool      `json:"fast_standard,omitempty"`
}

func (l *UsageLog) recordZeroPricing(cost *CostBreakdown, bc UsageBillingContext, mixed, simple bool) {
	if l.TotalCost != 0 || l.ActualCost != 0 {
		return
	}
	switch {
	case simple:
		bc.Reason = "simple"
	case mixed || cost == nil:
		bc.Reason = "unsupported"
	case cost.missingPrice:
		bc.Reason = "missing_price"
	default:
		bc.Reason = "free"
	}
	l.BillingContext = &bc
}

type RepriceFilter struct {
	GroupID     int64     `json:"group_id"`
	Models      []string  `json:"models"` // selected card patterns, never arbitrary fallback prices
	Model       string    `json:"model,omitempty"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	UserID      int64     `json:"user_id,omitempty"`
	AccountID   int64     `json:"account_id,omitempty"`
	BillingType *int8     `json:"billing_type,omitempty"`
}

type RepriceTask struct {
	ID             int64         `json:"id"`
	ActorID        int64         `json:"actor_id"`
	CreatedAt      time.Time     `json:"created_at"`
	ExpiresAt      time.Time     `json:"expires_at"`
	Filters        RepriceFilter `json:"filters"`
	Status         string        `json:"status"`
	Total          int           `json:"total"`
	Applied        int           `json:"applied"`
	Skipped        int           `json:"skipped"`
	Amount         float64       `json:"amount"`
	Error          string        `json:"error_code,omitempty"`
	RefreshPending bool          `json:"refresh_pending"`
	Items          []RepriceItem `json:"items,omitempty"`
}

type RepriceItem struct {
	ID             int64         `json:"id"`
	UserID         int64         `json:"user_id"`
	KeyID          int64         `json:"key_id"`
	AccountID      int64         `json:"account_id"`
	SubscriptionID *int64        `json:"subscription_id,omitempty"`
	BillingType    int8          `json:"billing_type"`
	Model          string        `json:"model"`
	Requested      string        `json:"requested"`
	Upstream       string        `json:"upstream"`
	Platform       string        `json:"platform"`
	CreatedAt      time.Time     `json:"created_at"`
	RequestAt      time.Time     `json:"request_at"`
	Tokens         int           `json:"tokens"`
	Category       string        `json:"category"`
	Status         string        `json:"status,omitempty"`
	Reason         string        `json:"reason,omitempty"`
	Balance        float64       `json:"balance"`
	Original       float64       `json:"original"`
	Cost           CostBreakdown `json:"cost"`
	Stats          *float64      `json:"stats,omitempty"`
	AccountCost    float64       `json:"account_cost"`
	AccountQuota   float64       `json:"account_quota"`
	Effects        []string      `json:"effects"`
	Digest         string        `json:"digest"`
}

func (i *RepriceItem) Skip(reason string) { i.Category = "skipped"; i.Reason = reason }

// Match in exactly the same order as the gateway. A changed wildcard must not
// capture names whose winning rule is an unchanged, more specific card.
func (f RepriceFilter) Match(g *Group, models []string) string {
	for _, m := range models {
		if strings.TrimSpace(m) == "" {
			continue
		}
		card := matchGroupModelPricing(g, m)
		if card == nil {
			continue
		}
		if f.Model != "" && !strings.EqualFold(m, f.Model) {
			return ""
		}
		if len(f.Models) == 0 {
			return m
		}
		for _, pattern := range card.Models {
			for _, allowed := range f.Models {
				if !strings.EqualFold(pattern, allowed) {
					continue
				}
				one := &Group{ModelPricing: []ChannelModelPricing{{Models: []string{pattern}}}}
				if matchGroupModelPricing(one, m) != nil {
					return m
				}
			}
		}
		return ""
	}
	return ""
}

func RepriceDigest(parts ...any) string {
	b, err := json.Marshal(parts)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type RepriceCalculator struct {
	Billing  *BillingService
	Channels *ChannelService
}

func (c RepriceCalculator) Quote(ctx context.Context, g *Group, l *UsageLog, model string) RepriceItem {
	i := RepriceItem{
		ID: l.ID, UserID: l.UserID,
		KeyID: l.APIKeyID, AccountID: l.AccountID,
		SubscriptionID: l.SubscriptionID, BillingType: l.BillingType,
		Model: model, Requested: l.RequestedModel,
		Upstream: optionalStringValue(l.UpstreamModel), CreatedAt: l.CreatedAt,
		Tokens: l.TotalTokens(), Original: l.ActualCost,
		Category: "skipped", Platform: g.Platform,
	}
	bc := l.BillingContext
	if bc == nil {
		bc = &UsageBillingContext{PricingAt: l.CreatedAt, UpstreamFactor: 1, Platform: g.Platform}
	}
	// A streaming response may be logged after midnight. Its original start
	// determines window membership. Dashboard buckets still use CreatedAt.
	i.RequestAt = bc.PricingAt
	if bc.Platform != "" {
		i.Platform = bc.Platform
	}
	mode := optionalStringValue(l.BillingMode)
	switch {
	case l.GroupID == nil || *l.GroupID != g.ID || l.RequestID == "" || l.UserID <= 0 || l.AccountID <= 0 || l.APIKeyID <= 0 || (l.BillingType != BillingTypeBalance && l.BillingType != BillingTypeSubscription) || (l.BillingType == BillingTypeSubscription) != (l.SubscriptionID != nil):
		i.Reason = "identity"
	case l.TotalCost != 0 || l.ActualCost != 0 || l.InputCost != 0 || l.OutputCost != 0 || l.CacheReadCost != 0 || l.CacheCreationCost != 0 || l.ImageInputCost != 0 || l.ImageOutputCost != 0:
		i.Reason = "priced"
	case l.RequestType >= RequestTypeCyberBlocked || (mode != "" && mode != string(BillingModeToken)) || l.BillingTier != nil || l.ImageCount != 0 || l.VideoCount != 0 || l.ImageInputTokens != 0 || l.ImageOutputTokens != 0 || len(l.ImageSizeBreakdown) > 0 || isForcedUsageBillingRequestID(l.RequestID):
		i.Reason = "unsupported"
	case l.RateMultiplier <= 0:
		i.Reason = "free"
	case l.BillingContext != nil && bc.Reason != "missing_price":
		i.Reason = bc.Reason
		if i.Reason == "" {
			i.Reason = "unsupported"
		}
	case l.InputTokens < 0 || l.OutputTokens < 0 || l.CacheCreationTokens < 0 || l.CacheReadTokens < 0 || l.CacheCreation5mTokens < 0 || l.CacheCreation1hTokens < 0 || l.CacheCreation30mTokens < 0 || l.CacheCreation12hTokens < 0:
		i.Reason = "tokens"
	}
	if i.Reason != "" {
		return i
	}
	tokens := UsageTokens{
		InputTokens: l.InputTokens, OutputTokens: l.OutputTokens,
		CacheReadTokens: l.CacheReadTokens, CacheCreationTokens: l.CacheCreationTokens,
		CacheCreation5mTokens: l.CacheCreation5mTokens, CacheCreation1hTokens: l.CacheCreation1hTokens,
		CacheCreation30mTokens: l.CacheCreation30mTokens, CacheCreation12hTokens: l.CacheCreation12hTokens,
	}
	if tokens.CacheCreationTokens == 0 {
		tokens.CacheCreationTokens = tokens.CacheCreation5mTokens + tokens.CacheCreation1hTokens
		i.Tokens += tokens.CacheCreationTokens
	}
	if i.Tokens <= 0 {
		i.Reason = "tokens"
		return i
	}
	if bc.PricingAt.IsZero() || bc.PricingAt.After(time.Now()) {
		i.Reason = "unsupported"
		return i
	}
	resolver := NewModelPricingResolver(c.Channels, c.Billing)
	resolved := resolver.Resolve(ctx, PricingInput{Model: model, Group: g, GroupID: &g.ID})
	if resolved.Source != PricingSourceGroup || resolved.Mode != BillingModeToken {
		i.Reason = "unsupported"
		return i
	}
	// RateMultiplier already includes the original user's peak adjustment.
	input := CostInput{
		Ctx: ctx, Model: model,
		Group: g, GroupID: &g.ID,
		Tokens: tokens, RequestCount: 1,
		RateMultiplier: l.RateMultiplier, PricingAt: bc.PricingAt,
		ServiceTier: optionalStringValue(l.ServiceTier), ReasoningEffort: optionalStringValue(l.ReasoningEffort),
		Resolver: resolver, Resolved: resolved,
		LongContextBillingEnabled: bc.LongContextGate, DisableModelLongContextPricing: bc.ModelExempt,
	}
	cost, err := c.Billing.CalculateCostUnified(input)
	if err != nil || cost == nil {
		i.Reason = "unpriced"
		return i
	}
	if bc.FastStandard {
		input.ServiceTier = ""
		standard, err := c.Billing.CalculateCostUnified(input)
		if err != nil || standard == nil {
			i.Reason = "unpriced"
			return i
		}
		cost.ActualCost = standard.ActualCost
	}
	cost.ActualCost = QuantizeUsageBillingAmount(cost.ActualCost)
	if cost.ActualCost <= 0 || cost.TotalCost <= 0 || math.IsNaN(cost.ActualCost) || math.IsInf(cost.ActualCost, 0) {
		i.Reason = "free"
		return i
	}
	i.Cost = *cost
	statsLog := *l
	statsLog.AccountStatsCost = nil
	applyAccountStatsCost(ctx, &statsLog, c.Channels, c.Billing, l.AccountID, g.ID, i.Upstream, l.Model, tokens, cost.TotalCost, bc.PricingAt, accountStatsLongContextPricingEnabled(bc.LongContextGate) && !bc.ModelExempt, bc.UpstreamFactor)
	i.Stats = statsLog.AccountStatsCost
	mult := 1.0
	if l.AccountRateMultiplier != nil {
		mult = *l.AccountRateMultiplier
	}
	i.AccountQuota = QuantizeUsageBillingAmount(cost.TotalCost * mult)
	i.AccountCost = i.AccountQuota
	if i.Stats != nil {
		i.AccountCost = QuantizeUsageBillingAmount(*i.Stats * mult)
	}
	i.Digest = RepriceDigest(l, bc, model, cost, i.Stats)
	if i.Digest == "" || mult < 0 {
		i.Reason = "unsupported"
		return i
	}
	i.Category = "eligible"
	if l.BillingContext == nil {
		i.Category = "review"
		i.Reason = "unknown"
	}
	return i
}

func (i *RepriceItem) AddSubscription(s *UserSubscription, now time.Time) {
	if s == nil || s.Status != SubscriptionStatusActive || !now.Before(s.ExpiresAt) || i.RequestAt.Before(s.StartsAt) || !i.RequestAt.Before(s.ExpiresAt) {
		i.Skip("expired")
		return
	}
	n := len(i.Effects)
	i.window("sub_day", s.DailyWindowStart, !s.NeedsDailyResetAt(now))
	i.window("sub_week", s.WeeklyWindowStart, !s.canAutomaticallyResetWeeklyAt(now))
	i.window("sub_month", s.MonthlyWindowStart, !s.canAutomaticallyResetMonthlyAt(now))
	if n == len(i.Effects) {
		i.Skip("expired")
	}
}

func (i *RepriceItem) window(name string, start *time.Time, active bool) {
	if active && start != nil && !i.RequestAt.Before(*start) {
		i.Effects = append(i.Effects, name)
	}
}

func (i *RepriceItem) AddAccount(a *Account) {
	if i.Platform == PlatformComposite || i.Platform == "" {
		i.Platform = a.Platform
	}
	if !a.SupportsAccountQuota() || !a.HasAnyQuotaLimit() || i.AccountQuota <= 0 {
		i.AccountQuota = 0
		return
	}
	i.Effects = append(i.Effects, "account_total")
	day, week := a.getExtraTime("quota_daily_start"), a.getExtraTime("quota_weekly_start")
	i.window("account_day", &day, a.GetQuotaDailyLimit() > 0 && !a.IsDailyQuotaPeriodExpired())
	i.window("account_week", &week, a.GetQuotaWeeklyLimit() > 0 && !a.IsWeeklyQuotaPeriodExpired())
}

func (i *RepriceItem) AddPlatform(q *UserPlatformQuotaRecord, now time.Time) {
	i.window("platform_day", q.DailyWindowStart, q.DailyLimitUSD != nil && !quotaWindowExpired(q.DailyWindowStart, timezone.StartOfDay(now)))
	i.window("platform_week", q.WeeklyWindowStart, q.WeeklyLimitUSD != nil && !quotaWindowExpired(q.WeeklyWindowStart, timezone.StartOfWeek(now)))
	i.window("platform_month", q.MonthlyWindowStart, q.MonthlyLimitUSD != nil && !monthlyQuotaWindowExpired(q.MonthlyWindowStart, now))
}

func (i *RepriceItem) AddKey(k *APIKey, now time.Time) {
	if k.Quota > 0 {
		i.Effects = append(i.Effects, "key_total")
	}
	if !k.HasRateLimits() {
		return
	}
	for _, w := range []struct {
		name  string
		start *time.Time
		hours int
	}{{"key_5h", k.Window5hStart, 5}, {"key_1d", k.Window1dStart, 24}, {"key_7d", k.Window7dStart, 168}} {
		i.window(w.name, w.start, w.start != nil && now.Before(w.start.Add(time.Duration(w.hours)*time.Hour)))
	}
}
