package service

import (
	"context"
	"sync/atomic"
)

type accountRetryContextKey struct{}
type accountRetryTarget struct {
	next atomic.Pointer[accountRetryAttempt]
	// 利润门保留旧绑定。只有真正失败的账号才允许由本次请求的成功账号替换。
	failedBinding atomic.Pointer[openAIPriorityFailback]
}
type accountRetryAttempt struct {
	accountID int64
	failback  *openAIPriorityFailback
}

func WithAccountRetryState(ctx context.Context) context.Context {
	if _, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		return ctx
	}
	return context.WithValue(ctx, accountRetryContextKey{}, &accountRetryTarget{})
}

func SetAccountRetryTarget(ctx context.Context, accountID int64) {
	if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		state.next.Store(&accountRetryAttempt{accountID: accountID})
	}
}

// 试切未改写原绑定，老版池模式的同号重试也需要显式指定试切账号。
func SetOpenAIAccountRetryTarget(ctx context.Context, sel *AccountSelectionResult, configured bool) {
	if sel == nil || sel.Account == nil || (!configured && sel.priorityFailback == nil) {
		return
	}
	if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		state.next.Store(&accountRetryAttempt{accountID: sel.Account.ID, failback: sel.priorityFailback})
	}
}

func takeAccountRetryAttempt(ctx context.Context) accountRetryAttempt {
	if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		if attempt := state.next.Swap(nil); attempt != nil {
			return *attempt
		}
	}
	return accountRetryAttempt{}
}

func takeAccountRetryTarget(ctx context.Context) int64 {
	return takeAccountRetryAttempt(ctx).accountID
}
