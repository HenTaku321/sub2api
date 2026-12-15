package handler

import (
	"context"
	"errors"
	"log/slog"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Internal control flow only. An actual slot is already reserved, but the
// replacement must go through the handler's normal per-account checks.
var errAccountRescheduled = errors.New("account rescheduled while waiting")

type accountWaitSelector func(context.Context, map[int64]struct{}) (*service.AccountSelectionResult, service.OpenAIAccountScheduleDecision, error)

// One per HTTP request. Waiting and selection run synchronously on the handler
// goroutine. Never add the busy account to the upstream failure set.
type accountWaitRouting struct {
	pinned         bool
	ctx            context.Context
	excluded       map[int64]struct{}
	selectAccount  accountWaitSelector
	releaseSession func(*service.Account)
	current        *service.AccountSelectionResult
	pending        *service.AccountSelectionResult
	decision       service.OpenAIAccountScheduleDecision
}

// close handles cancellation or an early return before the next loop iteration.
func (r *accountWaitRouting) close() {
	if r.pending != nil {
		releaseCompositePoolSelection(r.pending)
		if r.releaseSession != nil {
			r.releaseSession(r.pending.Account)
		}
		r.pending = nil
	}
}

func (r *accountWaitRouting) selectNext(ctx context.Context, excluded map[int64]struct{}, pick accountWaitSelector) (*service.AccountSelectionResult, service.OpenAIAccountScheduleDecision, error) {
	r.selectAccount = nil
	if r.pending != nil {
		sel := r.pending
		r.pending = nil
		return sel, r.decision, nil
	}
	sel, decision, err := pick(ctx, excluded)
	if err == nil && !r.pinned && !decision.StickyPreviousHit && decision.Layer != "same_account_retry" &&
		sel != nil && sel.Account != nil && !sel.Acquired && sel.WaitPlan != nil && !sel.WaitPlan.Pinned {
		r.ctx, r.current, r.excluded, r.selectAccount = ctx, sel, excluded, pick
	}
	return sel, decision, err
}

func (r *accountWaitRouting) selectGateway(gw *service.GatewayService, ctx context.Context, groupID *int64, hash, model string, excluded map[int64]struct{}, metadataUserID string, userID int64) (*service.AccountSelectionResult, error) {
	r.releaseSession = func(account *service.Account) { gw.ReleaseAccountSession(context.Background(), account, hash) }
	sel, _, err := r.selectNext(ctx, excluded, func(ctx context.Context, ids map[int64]struct{}) (*service.AccountSelectionResult, service.OpenAIAccountScheduleDecision, error) {
		sel, err := gw.SelectAccountWithLoadAwareness(ctx, groupID, hash, model, ids, metadataUserID, userID)
		return sel, service.OpenAIAccountScheduleDecision{}, err
	})
	return sel, err
}

func (r *accountWaitRouting) selectCapability(gw *service.OpenAIGatewayService, ctx context.Context, groupID *int64, previousID, hash, model string, excluded map[int64]struct{}, transport service.OpenAIUpstreamTransport, capability service.OpenAIEndpointCapability, compact, canMove, tokenCost bool, platform ...string) (*service.AccountSelectionResult, service.OpenAIAccountScheduleDecision, error) {
	r.pinned = previousID != "" && !canMove
	return r.selectNext(ctx, excluded, func(ctx context.Context, ids map[int64]struct{}) (*service.AccountSelectionResult, service.OpenAIAccountScheduleDecision, error) {
		return gw.SelectAccountWithSchedulerForCapability(ctx, groupID, previousID, hash, model, ids, transport, capability, compact, canMove, tokenCost, platform...)
	})
}

func (r *accountWaitRouting) tryReroute(waitCtx context.Context, id int64) bool {
	if r == nil || r.selectAccount == nil || r.current.Account.ID != id || waitCtx.Err() != nil || r.ctx.Err() != nil {
		return false
	}
	ctx := service.WithAccountWaitProbe(r.ctx)
	if deadline, ok := waitCtx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	ids := mergeAccountIDSets(r.excluded, map[int64]struct{}{id: {}})
	sel, decision, err := r.selectAccount(ctx, ids)
	if sel == nil {
		return false
	}
	from, to := r.current.EffectiveGroup, sel.EffectiveGroup
	sameGroup := from == to || (from != nil && to != nil && from.ID == to.ID)
	if err != nil || sel.Account == nil || !sel.Acquired || ctx.Err() != nil || waitCtx.Err() != nil || sel.Account.ID == id || !sameGroup {
		releaseCompositePoolSelection(sel)
		if r.releaseSession != nil && sel.Account != nil && sel.Account.ID != id {
			r.releaseSession(sel.Account)
		}
		return false
	}
	if r.releaseSession != nil {
		r.releaseSession(r.current.Account)
	}
	// The probe context ends here. Keep the original request's effective
	// group context alive for the normal admission and forwarding path.
	sel.SelectionCtx = r.current.SelectionCtx
	sel.ReroutedFromID = id
	r.pending, r.decision = sel, decision
	slog.DebugContext(ctx, "gateway.account_wait_rescheduled", "from_account_id", id, "to_account_id", sel.Account.ID)
	return true
}
