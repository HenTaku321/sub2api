package service

import "context"

type accountWaitProbeKey struct{}

// WithAccountWaitProbe asks the ordinary scheduler for fresh capacity without
// changing affinity. The old request still holds its original queue ticket.
func WithAccountWaitProbe(ctx context.Context) context.Context {
	return context.WithValue(ctx, accountWaitProbeKey{}, true)
}

func isAccountWaitProbe(ctx context.Context) bool {
	return ctx != nil && ctx.Value(accountWaitProbeKey{}) == true
}

// BindAdmittedSession runs only after the endpoint's terminal admission checks.
// A concurrent request may already have moved the conversation to another account.
func (s *GatewayService) BindAdmittedSession(ctx context.Context, groupID *int64, hash string, sel *AccountSelectionResult) error {
	if sel.ReroutedFromID > 0 {
		return s.BindStickySessionUnlessRebound(ctx, groupID, hash, sel.Account.ID, []int64{sel.ReroutedFromID})
	}
	return s.BindStickySessionAfterProfitAdmission(ctx, groupID, hash, sel.Account.ID)
}

func (s *OpenAIGatewayService) BindAdmittedSession(ctx context.Context, groupID *int64, hash string, sel *AccountSelectionResult) error {
	if sel.priorityFailback != nil {
		return nil
	}
	if sel.ReroutedFromID == 0 {
		return s.BindStickySessionAfterProfitAdmission(ctx, groupID, hash, sel.Account.ID)
	}
	return s.bindOpenAIStickySessionUnlessRebound(ctx, groupID, hash, sel.Account.ID, sel.ReroutedFromID)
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
