package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const OpenAICompactAccountIDExtraKey = "openai_compact_account_id"

var ErrCompactAccountContinuation = errors.New("previous_response_id cannot be transferred to a dedicated compact account")

func compactAccountID(extra map[string]any, sourceID int64) (int64, error) {
	value, exists := extra[OpenAICompactAccountIDExtraKey]
	if !exists {
		return 0, nil
	}
	var id int64
	switch v := value.(type) {
	case int64:
		id = v
	case int:
		id = int64(v)
	case json.Number:
		id, _ = v.Int64()
	case float64:
		if v == float64(int64(v)) {
			id = int64(v)
		}
	}
	if id <= 0 || id > 1<<53-1 || id == sourceID {
		return 0, infraerrors.BadRequest("INVALID_COMPACT_ACCOUNT", "compact account must be another OpenAI account")
	}
	return id, nil
}

func (s *adminServiceImpl) validateCompactAccount(ctx context.Context, platform string, sourceID int64, extra map[string]any) error {
	id, err := compactAccountID(extra, sourceID)
	if err != nil || id == 0 {
		return err
	}
	target, err := s.accountRepo.GetByID(ctx, id)
	if err != nil || target == nil || !target.IsOpenAI() || platform != PlatformOpenAI {
		return infraerrors.BadRequest("INVALID_COMPACT_ACCOUNT", "source and compact account must both be OpenAI accounts")
	}
	return nil
}

// Look up the ordinary conversation route without reserving a generation slot.
type compactSourceLookupKey struct{}

func isCompactSourceLookup(ctx context.Context) bool {
	return ctx != nil && ctx.Value(compactSourceLookupKey{}) == true
}

func (s *OpenAIGatewayService) compactSource(ctx context.Context, req OpenAIAccountScheduleRequest) (*Account, error) {
	var id int64
	if req.PreviousResponseID != "" {
		id, _ = s.getOpenAIWSStateStore().GetResponseAccount(ctx, derefGroupID(req.GroupID), req.PreviousResponseID)
	}
	if id == 0 {
		var err error
		id, err = s.getStickySessionAccountID(ctx, req.GroupID, req.SessionHash)
		if err != nil && !errors.Is(err, ErrStickySessionNotFound) {
			return nil, fmt.Errorf("lookup compact source binding: %w", err)
		}
	}
	if id > 0 {
		a, err := s.accountRepo.GetByID(ctx, id)
		if err != nil && !errors.Is(err, ErrAccountNotFound) {
			return nil, fmt.Errorf("lookup compact source: %w", err)
		}
		if a != nil && s.openAIAccountMatchesSchedulingGroup(a, req.GroupID) && openAISchedulingPlatformMatchesAccount(ctx, a, PlatformOpenAI) {
			return a, nil
		}
	}
	// Keep the ordinary scheduler's session-based seed, but do not write a
	// binding. A need not support Responses or the legacy compact endpoint.
	ctx = context.WithValue(WithOpenAIForwardModel(ctx, req.RequestedModel, false), compactSourceLookupKey{}, true)
	sel, _, err := s.SelectAccountWithSchedulerForCapability(ctx, req.GroupID, "", req.SessionHash,
		req.RequestedModel, req.ExcludedIDs, req.RequiredTransport, OpenAIEndpointCapabilityChatCompletions,
		false, false, req.UseUpstreamTokenCost, PlatformOpenAI)
	if sel != nil && sel.ReleaseFunc != nil {
		sel.ReleaseFunc()
	}
	if errors.Is(err, ErrNoAvailableAccounts) {
		// A compact-only model may have no ordinary candidate.
		return nil, nil
	}
	if err != nil || sel == nil {
		return nil, err
	}
	return sel.Account, nil
}

// SelectDedicatedCompactAccount returns nil without error when the ordinary
// route has no override. Only the explicitly configured target may be outside
// the request group; all request policy and pricing contexts stay unchanged.
func (s *OpenAIGatewayService) SelectDedicatedCompactAccount(ctx context.Context, req OpenAIAccountScheduleRequest) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
	var decision OpenAIAccountScheduleDecision
	source, err := s.compactSource(ctx, req)
	if err != nil || source == nil || !source.IsOpenAI() {
		return nil, decision, err
	}
	id, err := compactAccountID(source.Extra, source.ID)
	if err != nil || id == 0 {
		return nil, decision, err
	}
	if req.PreviousResponseID != "" {
		return nil, decision, ErrCompactAccountContinuation
	}
	decision.Layer = "dedicated_compact"
	decision.CompactSourceAccountID = source.ID
	if _, excluded := req.ExcludedIDs[id]; excluded {
		return nil, decision, errors.New("compact account excluded")
	}
	target, err := s.accountRepo.GetByID(ctx, id)
	if err != nil || target == nil || target.ID != id || !target.IsOpenAI() {
		return nil, decision, errors.New("compact account not found or wrong platform")
	}
	ctx = s.withOpenAIQuotaAutoPauseContext(ctx)
	ctx = s.withOpenAIGroupPrivacyRequirement(ctx, req.GroupID)
	ctx = s.withOpenAIProfitControlGate(ctx, req.GroupID)
	req.RequirePrivacySet = s.openAIGroupRequiresPrivacySet(ctx, req.GroupID)
	if s.checkChannelPricingRestriction(ctx, req.GroupID, req.RequestedModel) {
		return nil, decision, errors.New("compact account blocked by channel pricing")
	}
	if reason := openAICompatibleAccountEligibilityFailureReason(ctx, target, PlatformOpenAI, req.RequestedModel, req.RequireCompact, req.RequiredCapability); reason != "" {
		return nil, decision, fmt.Errorf("compact account unavailable: %s", reason)
	}
	scheduler := defaultOpenAIAccountScheduler{service: s}
	if ok, reason := scheduler.isAccountRequestCompatibleReason(ctx, target, req); !ok {
		return nil, decision, fmt.Errorf("compact account incompatible: %s", reason)
	}
	if !s.isOpenAIAccountTransportCompatible(target, req.RequiredTransport) {
		return nil, decision, errors.New("compact account transport incompatible")
	}
	if s.isOpenAIAccountBlockedBySchedulingThreshold(ctx, target) || !s.isAccountSchedulableForRPM(ctx, target, false) {
		return nil, decision, errors.New("compact account scheduling limit reached")
	}
	slot, err := s.tryAcquireAccountSlot(ctx, id, target.Concurrency)
	if err != nil || slot == nil || !slot.Acquired {
		return nil, decision, errors.New("compact account concurrency unavailable")
	}
	decision.SelectedAccountID, decision.SelectedAccountType = id, target.Type
	selection := &AccountSelectionResult{Account: target, Acquired: true, ReleaseFunc: slot.ReleaseFunc}
	return markPreserveStickyBinding(attachSelectionProfitGate(ctx, selection), true), decision, nil
}
