package service

import (
	"context"
	"sync/atomic"
)

type accountRetryContextKey struct{}
type accountRetryTarget struct{ next atomic.Int64 }

func WithAccountRetryState(ctx context.Context) context.Context {
	if _, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		return ctx
	}
	return context.WithValue(ctx, accountRetryContextKey{}, &accountRetryTarget{})
}

func SetAccountRetryTarget(ctx context.Context, accountID int64) {
	if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		state.next.Store(accountID)
	}
}

func takeAccountRetryTarget(ctx context.Context) int64 {
	if state, ok := ctx.Value(accountRetryContextKey{}).(*accountRetryTarget); ok {
		return state.next.Swap(0)
	}
	return 0
}
