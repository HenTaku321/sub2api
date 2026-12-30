package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func compactRouteAccounts() []Account {
	return []Account{
		{
			ID: 1, GroupIDs: []int64{10}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, Concurrency: 1,
			Extra: map[string]any{OpenAICompactAccountIDExtraKey: float64(2), "openai_compact_mode": OpenAICompactModeForceOff},
		},
		{
			ID: 2, GroupIDs: []int64{20}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, Concurrency: 1,
			Extra: map[string]any{OpenAICompactAccountIDExtraKey: 3, "openai_compact_supported": true},
		},
	}
}

func TestDedicatedCompactAccount(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		for _, sticky := range []bool{false, true} {
			for _, legacy := range []bool{false, true} {
				t.Run(fmt.Sprintf("advanced=%t/sticky=%t/legacy=%t", advanced, sticky, legacy), func(t *testing.T) {
					resetOpenAIAdvancedSchedulerSettingCacheForTest()
					t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
					groupID := int64(10)
					accounts := compactRouteAccounts()
					svc := newOpenAICompactionSchedulerTestService(accounts, advanced)
					svc.accountRepo = schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: accounts}}
					cache := svc.cache.(*schedulerTestGatewayCache)
					if sticky {
						cache.sessionBindings = map[string]int64{"openai:sess": 1}
						accounts[0].Schedulable = false
					}
					if !legacy {
						accounts[1].Extra["openai_compact_mode"] = OpenAICompactModeForceOff
					}
					var acquired, released []int64
					svc.concurrencyService = NewConcurrencyService(schedulerTestConcurrencyCache{acquiredIDs: &acquired, releasedIDs: &released})
					req := OpenAIAccountScheduleRequest{GroupID: &groupID, SessionHash: "sess", RequestedModel: "gpt-5.4", RequiredTransport: OpenAIUpstreamTransportAny, RequiredCapability: OpenAIEndpointCapabilityResponses, RequireCompact: legacy}
					sel, d, err := svc.SelectDedicatedCompactAccount(context.Background(), req)
					require.NoError(t, err)
					require.NotNil(t, sel)
					require.Equal(t, int64(1), d.CompactSourceAccountID)
					require.Equal(t, int64(2), sel.Account.ID)
					require.True(t, sel.PreserveStickyBinding())
					sel.ReleaseFunc()
					require.Equal(t, []int64{2}, acquired)
					require.Equal(t, acquired, released)
					if sticky {
						require.Equal(t, int64(1), cache.sessionBindings["openai:sess"])
					} else {
						require.Empty(t, cache.sessionBindings)
					}
				})
			}
		}
	}
}

func TestDedicatedCompactAccountUnavailable(t *testing.T) {
	groupID := int64(10)
	for _, reason := range []string{
		"paused", "missing", "wrong platform", "model", "rate limited", "legacy unsupported", "busy",
		"self", "malformed", "continuation", "disabled", "stale binding", "privacy", "rpm", "excluded",
	} {
		t.Run(reason, func(t *testing.T) {
			ctx := context.Background()
			accounts := compactRouteAccounts()
			req := OpenAIAccountScheduleRequest{GroupID: &groupID, SessionHash: "sess", RequestedModel: "gpt-5.4", RequiredTransport: OpenAIUpstreamTransportAny, RequiredCapability: OpenAIEndpointCapabilityResponses, RequireCompact: true}
			switch reason {
			case "paused":
				accounts[1].Schedulable = false
			case "missing":
				accounts = accounts[:1]
			case "wrong platform":
				accounts[1].Platform = PlatformAnthropic
			case "model":
				accounts[1].Credentials = map[string]any{"model_mapping": map[string]any{"other": "other"}}
			case "rate limited":
				until := time.Now().Add(time.Hour)
				accounts[1].RateLimitResetAt = &until
			case "legacy unsupported":
				accounts[1].Extra["openai_compact_mode"] = OpenAICompactModeForceOff
			case "self":
				accounts[0].Extra[OpenAICompactAccountIDExtraKey] = 1
			case "malformed":
				accounts[0].Extra[OpenAICompactAccountIDExtraKey] = 2.5
			case "continuation":
				req.PreviousResponseID = "resp_abc"
			case "disabled":
				delete(accounts[0].Extra, OpenAICompactAccountIDExtraKey)
			case "stale binding":
				accounts[0].GroupIDs = []int64{30}
			case "privacy":
				ctx = context.WithValue(ctx, ctxkey.Group, &Group{
					ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, RequirePrivacySet: true,
				})
			case "rpm":
				accounts[1].Extra["base_rpm"] = 10
			case "excluded":
				req.ExcludedIDs = map[int64]struct{}{2: {}}
			}
			svc := newOpenAICompactionSchedulerTestService(accounts, false)
			svc.rpmCache = &stubRPMCache{counts: map[int64]int{2: 10}}
			svc.accountRepo = schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: accounts}}
			svc.cache = &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:sess": 1}}
			var acquired []int64
			svc.concurrencyService = NewConcurrencyService(schedulerTestConcurrencyCache{acquiredIDs: &acquired, acquireResults: map[int64]bool{2: reason != "busy"}})
			sel, _, err := svc.SelectDedicatedCompactAccount(ctx, req)
			require.Nil(t, sel)
			if reason == "disabled" || reason == "stale binding" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			if reason == "continuation" {
				require.ErrorIs(t, err, ErrCompactAccountContinuation)
			}
			if reason != "busy" {
				require.Empty(t, acquired)
			}
		})
	}
}

func TestValidateDedicatedCompactAccount(t *testing.T) {
	accounts := compactRouteAccounts()
	s := adminServiceImpl{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}}
	ctx := context.Background()
	require.NoError(t, s.validateCompactAccount(ctx, PlatformOpenAI, 1, accounts[0].Extra))
	for _, v := range []any{nil, 0, -1, 1, 2.5, "2", 3} {
		require.Error(t, s.validateCompactAccount(ctx, PlatformOpenAI, 1, map[string]any{OpenAICompactAccountIDExtraKey: v}))
	}
	require.Error(t, s.validateCompactAccount(ctx, PlatformAnthropic, 1, accounts[0].Extra))
	accounts[1].Platform = PlatformAnthropic
	require.Error(t, s.validateCompactAccount(ctx, PlatformOpenAI, 1, accounts[0].Extra))
}
