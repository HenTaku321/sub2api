package service

import (
	"context"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultOpenAIPriorityFailbackMinutes = 5
	maxOpenAIPriorityFailbackMinutes     = 1440
)

func parseOpenAIPriorityFailbackMinutes(raw string) int {
	minutes, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || minutes < 1 || minutes > maxOpenAIPriorityFailbackMinutes {
		return defaultOpenAIPriorityFailbackMinutes
	}
	return minutes
}

func openAIPriorityFailbackCooldown(enabled bool, minutes int) time.Duration {
	if !enabled {
		return 0
	}
	if minutes < 1 || minutes > maxOpenAIPriorityFailbackMinutes {
		minutes = defaultOpenAIPriorityFailbackMinutes
	}
	return time.Duration(minutes) * time.Minute
}

// OpenAIPriorityFailbackCache 使用独立于粘性 TTL 的冷却窗口。重置窗口时
// 不派发试切，普通请求只能在窗口过期后原子地取得下一次试切资格。
type OpenAIPriorityFailbackCache interface {
	GatewayStickySessionCompareCache
	ReserveOpenAIPriorityFailback(ctx context.Context, groupID int64, sessionHash, model string, cooldown time.Duration, restart bool) (bool, error)
}

type openAIPriorityFailback struct {
	groupID *int64
	hash    string
	fromID  int64
	once    sync.Once
}

// CommitOpenAIPriorityFailback 只在实际转发成功后改绑。WS 连接后续轮次
// 不能再次改写绑定，即使别的请求已经把会话迁走。
func (s *OpenAIGatewayService) CommitOpenAIPriorityFailback(ctx context.Context, sel *AccountSelectionResult, result *OpenAIForwardResult, forwardErr error) {
	if sel == nil || sel.Account == nil || forwardErr != nil || !result.SucceededForScheduling() || ctx.Err() != nil {
		return
	}
	p := sel.priorityFailback
	// 利润门仅因倍率不合格跳过旧账号时仍保留原绑定。若旧账号在本请求中
	// 确实转发失败，则备用账号成功后接管，避免下一轮立即重试旧账号。
	if p == nil && sel.ProfitGateActive() {
		if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
			p = state.failedBinding.Load()
		}
	}
	if p == nil || p.fromID == sel.Account.ID || !sel.Account.IsOpenAI() {
		return
	}
	p.once.Do(func() {
		if err := s.bindOpenAIStickySessionUnlessRebound(ctx, p.groupID, p.hash, sel.Account.ID, p.fromID); err != nil {
			slog.WarnContext(ctx, "openai.priority_failback_bind_failed", "from_account_id", p.fromID, "account_id", sel.Account.ID, "error", err)
		}
	})
}

// RecordOpenAIAccountFailover 在同号重试结束、准备切换到其他账号时调用。
// 试切可能耗时很长，失败后从本次换号重新计时，普通粘性命中不续期。
func (s *OpenAIGatewayService) RecordOpenAIAccountFailover(ctx context.Context, groupID *int64, hash, model string, account *Account) {
	if s == nil || account == nil || !account.IsOpenAI() || hash == "" || preserveOpenAIGuardianParentBinding(ctx, hash) {
		return
	}
	cache, ok := s.cache.(OpenAIPriorityFailbackCache)
	if !ok {
		return
	}
	if cooldown := s.openAIAdvancedSchedulerRuntimeSettings(ctx).priorityFailbackCooldown; cooldown > 0 {
		if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
			state.failedBinding.CompareAndSwap(nil, &openAIPriorityFailback{groupID: groupID, hash: hash, fromID: account.ID})
		}
		if _, err := cache.ReserveOpenAIPriorityFailback(ctx, derefGroupID(groupID), hash, strings.TrimSpace(model), cooldown, true); err != nil {
			slog.WarnContext(ctx, "openai.priority_failback_reset_failed", "account_id", account.ID, "error", err)
		}
	}
}

// tryPriorityFailback 在强制归属层之后、会话粘性之前运行。沿用普通请求的
// 准入与抢槽后复检，只尝试立即可用的候选。任何失败都交回原调度路径。
func (s *defaultOpenAIAccountScheduler) tryPriorityFailback(ctx context.Context, req *OpenAIAccountScheduleRequest) *AccountSelectionResult {
	if req.Platform != PlatformOpenAI || req.SessionHash == "" || req.PreserveStickyBinding || req.GuardianParentAccountID > 0 ||
		(strings.TrimSpace(req.PreviousResponseID) != "" && !(req.StickyWeighted && req.PreviousResponseCanMove)) {
		return nil
	}
	gw := s.service
	cache, ok := gw.cache.(OpenAIPriorityFailbackCache)
	if !ok {
		return nil
	}
	settings := gw.openAIAdvancedSchedulerRuntimeSettings(ctx)
	if settings.priorityFailbackCooldown <= 0 {
		return nil
	}
	// 加权调度不能在冷却中通过 TopK 淘汰当前账号，抢先改绑到试切目标。
	req.guardPriorityFailback = req.StickyWeighted && req.StickyAccountID > 0
	if len(req.ExcludedIDs) != 0 {
		return nil
	}
	reserved, err := cache.ReserveOpenAIPriorityFailback(ctx, derefGroupID(req.GroupID), req.SessionHash, strings.TrimSpace(req.RequestedModel), settings.priorityFailbackCooldown, false)
	if err != nil || !reserved {
		return nil
	}
	// 新会话也建立首个窗口，涵盖主账号在第一次选号前已经不可用的情况。
	stickyID := req.StickyAccountID
	if stickyID == 0 && !settings.enabled {
		stickyID, _ = gw.getStickySessionAccountID(ctx, req.GroupID, req.SessionHash)
	}
	if stickyID <= 0 || gw.checkChannelPricingRestriction(ctx, req.GroupID, req.RequestedModel) {
		return nil
	}
	sticky, err := gw.getSchedulableAccount(ctx, stickyID)
	if err != nil || sticky == nil || !sticky.IsOpenAI() || !gw.openAIAccountMatchesSchedulingGroup(sticky, req.GroupID) {
		return nil
	}
	accounts, err := gw.listSchedulableAccounts(ctx, req.GroupID, req.Platform)
	if err != nil || len(accounts) == 0 {
		return nil
	}
	ctx = gw.withRPMPrefetch(ctx, accounts)
	preferRate := !settings.enabled && settings.lowUpstreamRatePriorityEnabled && req.UseUpstreamTokenCost
	now := time.Now()
	priorityAllowed := func(a *Account) bool {
		if !a.IsOpenAI() || a.ID == stickyID || a.Priority >= sticky.Priority || !gw.openAIAccountMatchesSchedulingGroup(a, req.GroupID) {
			return false
		}
		if req.SubscriptionPriority && sticky.IsOpenAIChatGPTSubscription() && !a.IsOpenAIChatGPTSubscription() {
			return false
		}
		if req.RequireCompact && openAICompactSupportTier(a) < openAICompactSupportTier(sticky) {
			return false
		}
		if preferRate {
			order := newOpenAILegacyUpstreamRateOrder([]*Account{a, sticky}, now, settings.oauthSchedulingRateMultiplier)
			if order.compare(a, sticky) > 0 {
				return false
			}
		}
		return true
	}
	candidates := make([]*Account, 0)
	for i := range accounts {
		a := &accounts[i]
		if priorityAllowed(a) && a.IsSchedulableForModelWithContext(ctx, req.RequestedModel) &&
			s.isAccountRequestCompatible(ctx, a, *req) && s.isAccountTransportCompatible(a, req.RequiredTransport) && gw.isAccountSchedulableForRPM(ctx, a, false) {
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	var rates openAILegacyUpstreamRateOrder
	if preferRate {
		rates = newOpenAILegacyUpstreamRateOrder(candidates, now, settings.oauthSchedulingRateMultiplier)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if req.SubscriptionPriority && a.IsOpenAIChatGPTSubscription() != b.IsOpenAIChatGPTSubscription() {
			return a.IsOpenAIChatGPTSubscription()
		}
		if req.RequireCompact && openAICompactSupportTier(a) != openAICompactSupportTier(b) {
			return openAICompactSupportTier(a) > openAICompactSupportTier(b)
		}
		if cmp := rates.compare(a, b); cmp != 0 {
			return cmp < 0
		}
		return gw.isBetterAccount(a, b)
	})
	order := make([]openAIAccountCandidateScore, len(candidates))
	for i, candidate := range candidates {
		order[i].account = candidate
	}
	probe := *req
	probe.PreserveStickyBinding = true
	sel, _, err := s.tryAcquireOpenAISelectionOrder(ctx, probe, order)
	if err != nil || sel == nil {
		return nil
	}
	// DB 复检可能读到与候选快照不同的优先级、订阅或倍率。
	if !priorityAllowed(sel.Account) || !gw.isAccountSchedulableForRPM(ctx, sel.Account, false) {
		if sel.ReleaseFunc != nil {
			sel.ReleaseFunc()
		}
		return nil
	}
	sel.priorityFailback = &openAIPriorityFailback{groupID: req.GroupID, hash: req.SessionHash, fromID: stickyID}
	return sel
}

// BindAdmittedSession defers the sticky update until a priority trial succeeds.
func (s *OpenAIGatewayService) BindAdmittedSession(ctx context.Context, groupID *int64, hash string, sel *AccountSelectionResult) error {
	if sel.priorityFailback != nil {
		return nil
	}
	return s.BindStickySessionAfterProfitAdmission(ctx, groupID, hash, sel.Account.ID)
}

func (s *OpenAIGatewayService) bindOpenAIStickySessionUnlessRebound(ctx context.Context, groupID *int64, hash string, accountID, previousID int64) error {
	if s == nil || s.cache == nil || hash == "" || preserveOpenAIGuardianParentBinding(ctx, hash) {
		return nil
	}
	cache, ok := s.cache.(GatewayStickySessionCompareCache)
	if !ok {
		return s.BindStickySessionAfterProfitAdmission(ctx, groupID, hash, accountID)
	}
	old := []int64{previousID}
	ttl := s.openAIWSSessionStickyTTL()
	bound, err := cache.CompareAndBindSessionAccountID(ctx, derefGroupID(groupID), s.openAISessionCacheKey(hash), accountID, old, ttl)
	if err != nil || !bound || !s.openAISessionHashDualWriteOldEnabled() {
		return err
	}
	if key := s.openAILegacySessionCacheKey(ctx, hash); key != "" {
		written, err := cache.CompareAndBindSessionAccountID(ctx, derefGroupID(groupID), key, accountID, old, s.openAIStickyLegacyTTL(ttl))
		if written {
			openAIStickyLegacyDualWriteTotal.Add(1)
		}
		return err
	}
	return nil
}
