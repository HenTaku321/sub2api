package service

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAccountRetryLegacyAndExplicitPolicy(t *testing.T) {
	legacy := &Account{Type: AccountTypeAPIKey, Credentials: map[string]any{"pool_mode": true, "pool_mode_retry_count": float64(2)}}
	require.True(t, legacy.ShouldRetryOnSameAccount(429))
	require.False(t, legacy.HasSameAccountRetryPolicy())
	failure := &UpstreamFailoverError{StatusCode: 429, RetryableOnSameAccount: true, SameAccountRetryDeadline: time.Now().Add(time.Minute)}
	deadline := failure.SameAccountRetryDeadline
	legacy.ApplySameAccountRetryPolicy(failure)
	require.Equal(t, deadline, failure.SameAccountRetryDeadline)
	account := &Account{Type: AccountTypeOAuth, Credentials: map[string]any{
		"same_account_retry_enabled": true, "pool_mode_retry_count": float64(2),
		"pool_mode_retry_status_codes": []any{float64(429), float64(503)}, "same_account_retry_interval_seconds": float64(600),
	}}
	require.False(t, account.IsPoolMode())
	account.ApplySameAccountRetryPolicy(failure)
	require.True(t, failure.AccountRetryConfigured)
	require.True(t, failure.SameAccountRetryDeadline.IsZero())
	require.Equal(t, 10*time.Minute, failure.SameAccountRetryDelay)
	require.Equal(t, 2, account.GetPoolModeRetryCount())
	for _, code := range []int{400, 401, 200, 600} {
		require.False(t, account.ShouldRetryOnSameAccount(code))
	}
	account.Credentials["same_account_retry_enabled"] = false
	account.ApplySameAccountRetryPolicy(failure)
	require.False(t, failure.RetryableOnSameAccount)
}

func TestAccountRetryIntervalAndRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		raw  any
		want time.Duration
	}{
		{600, 10 * time.Minute}, {int64(3723), 3723 * time.Second}, {json.Number("60"), time.Minute}, {" 60 ", time.Minute},
		{float64(90000), 24 * time.Hour}, {int64(90000), 24 * time.Hour}, {float64(0.1), 0}, {-1, 0}, {math.NaN(), 0}, {math.Inf(1), 0}, {"invalid", 0},
	} {
		account := &Account{Credentials: map[string]any{"same_account_retry_enabled": true, "same_account_retry_interval_seconds": tc.raw}}
		require.Equal(t, tc.want, account.GetSameAccountRetryInterval())
	}
	account := &Account{Credentials: map[string]any{"same_account_retry_enabled": true, "same_account_retry_interval_seconds": 600}}
	failure := &UpstreamFailoverError{StatusCode: 429, RetryableOnSameAccount: true, ResponseHeaders: http.Header{"Retry-After": []string{"900"}}}
	account.ApplySameAccountRetryPolicy(failure)
	require.Equal(t, 15*time.Minute, failure.SameAccountRetryDelay)
	failure.RetryableOnSameAccount = false
	failure.AccountRetryConfigured = false
	account.ApplySameAccountRetryPolicy(failure)
	require.False(t, failure.RetryableOnSameAccount, "terminal errors must not be promoted")
	require.True(t, failure.AccountRetryConfigured)
	account.Credentials["pool_mode_retry_count"] = float64(0)
	require.False(t, account.ShouldRetryOnSameAccount(429))
	require.False(t, (&GatewayService{}).shouldRetryUpstreamError(account, 403), "explicit policies skip the old inner retry loop")
	require.False(t, (&GeminiMessagesCompatService{}).shouldRetryGeminiUpstreamError(account, 503))
}

func TestAccountRetryTargetUsesOriginalAccountAndStillChecksEligibility(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	for _, unavailable := range []bool{false, true} {
		accounts := []Account{
			{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: !unavailable, Concurrency: 1, Priority: 99},
			{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 0},
		}
		svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cfg: &config.Config{}, concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{})}
		ctx := WithAccountRetryState(context.Background())
		SetAccountRetryTarget(ctx, 1)
		selection, decision, err := svc.SelectAccountWithScheduler(ctx, nil, "", "", "gpt-5.1", nil, OpenAIUpstreamTransportAny, false)
		require.NoError(t, err)
		require.NotNil(t, selection)
		if unavailable {
			require.EqualValues(t, 2, selection.Account.ID)
		} else {
			require.EqualValues(t, 1, selection.Account.ID)
			require.Equal(t, "same_account_retry", decision.Layer)
		}
		if selection.ReleaseFunc != nil {
			selection.ReleaseFunc()
		}
		require.Zero(t, takeAccountRetryTarget(ctx), "target is request-local and consumed once")
		require.Zero(t, takeAccountRetryTarget(WithAccountRetryState(context.Background())))
	}
}

func TestAccountRetryWebSocketCodesPreserveTerminalClassification(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"same_account_retry_enabled": true, "pool_mode_retry_count": 1,
		"pool_mode_retry_status_codes":        []any{float64(401), float64(413), float64(429), float64(503)},
		"same_account_retry_interval_seconds": 600,
	}}
	failure := svc.newOpenAIWSRateLimitFailoverError(account, nil, nil, "limited")
	account.ApplySameAccountRetryPolicy(failure)
	require.True(t, failure.RetryableOnSameAccount, "API-key WebSocket 429 must honor explicit retry settings")
	require.Equal(t, 10*time.Minute, failure.SameAccountRetryDelay)
	require.True(t, failure.SameAccountRetryDeadline.IsZero())

	failure = svc.configuredOpenAIWSFailoverError(account, 503, http.Header{"Retry-After": []string{"900"}}, nil, "unavailable")
	require.NotNil(t, failure)
	require.True(t, failure.RetryableOnSameAccount)
	require.Equal(t, 15*time.Minute, failure.SameAccountRetryDelay)
	require.Nil(t, svc.configuredOpenAIWSFailoverError(account, 500, nil, nil, "unmatched"))

	for _, tc := range []struct {
		status int
		body   string
	}{
		{401, `{"error":{"code":"account_deactivated","message":"unavailable"}}`},
		{413, `{"error":{"message":"request body too large"}}`},
	} {
		failure = svc.configuredOpenAIWSFailoverError(account, tc.status, nil, []byte(tc.body), "unavailable")
		require.NotNil(t, failure)
		require.False(t, failure.RetryableOnSameAccount)
	}
	delete(account.Credentials, "same_account_retry_enabled")
	delete(account.Credentials, "same_account_retry_interval_seconds")
	account.Credentials["pool_mode"] = true
	require.Nil(t, svc.configuredOpenAIWSFailoverError(account, 503, nil, nil, "legacy keeps its original WS behavior"))
}
