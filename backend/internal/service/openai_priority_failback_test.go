package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The Redis tests cover time and cross-instance atomicity. Here the test controls
// expiration explicitly so the upstream attempt can be kept in flight.
type priorityFailbackTestCache struct {
	schedulerTestGatewayCache
	window       time.Duration
	reservations int
}

func (c *priorityFailbackTestCache) ReserveOpenAIPriorityFailback(_ context.Context, _ int64, _, _ string, cooldown time.Duration, restart bool) (bool, error) {
	if !restart && c.window > 0 {
		return false, nil
	}
	c.reservations++
	c.window = cooldown
	return !restart, nil
}

func (c *priorityFailbackTestCache) CompareAndBindSessionAccountID(ctx context.Context, groupID int64, hash string, accountID int64, old []int64, ttl time.Duration) (bool, error) {
	id := c.sessionBindings[hash]
	if id != 0 && id != accountID && !slices.Contains(old, id) {
		return false, nil
	}
	return true, c.SetSessionAccountID(ctx, groupID, hash, accountID, ttl)
}

func priorityFailbackFixture(t *testing.T, advanced, weighted bool) (*OpenAIGatewayService, *priorityFailbackTestCache, []Account) {
	t.Helper()
	t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	cfg := newSchedulerTestOpenAIWSV2Config()
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	cfg.Gateway.OpenAIWS.LBTopK = 1
	cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 10
	limits := newOpenAIAdvancedSchedulerRateLimitService(strconv.FormatBool(advanced), strconv.FormatBool(weighted))
	values := limits.settingService.settingRepo.(*openAIAdvancedSchedulerSettingRepoStub).values
	values[SettingKeyOpenAIPriorityFailbackEnabled] = "true"
	primary := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1, Concurrency: 2,
		Credentials: map[string]any{"pool_mode": true}, Extra: map[string]any{"openai_apikey_responses_websockets_v2_enabled": true}}
	backup := primary
	backup.ID, backup.Priority = 2, 10
	accounts := []Account{primary, backup}
	cache := &priorityFailbackTestCache{}
	svc := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cache: cache,
		rateLimitService: limits, concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{})}
	require.NoError(t, svc.BindStickySession(context.Background(), nil, "session", backup.ID))
	return svc, cache, accounts
}

func pickPriorityFailback(t *testing.T, ctx context.Context, svc *OpenAIGatewayService, excluded map[int64]struct{}, want int64) *AccountSelectionResult {
	t.Helper()
	sel, decision, err := svc.SelectAccountWithScheduler(ctx, nil, "", "session", "gpt-5.1", excluded, OpenAIUpstreamTransportAny, false)
	require.NoError(t, err)
	require.NotNil(t, sel)
	if sel.ReleaseFunc != nil {
		t.Cleanup(sel.ReleaseFunc)
	}
	require.True(t, sel.Acquired)
	require.Nil(t, sel.WaitPlan)
	require.Equal(t, want, sel.Account.ID)
	require.Equal(t, want, decision.SelectedAccountID)
	if sel.priorityFailback != nil {
		require.Contains(t, []string{openAIAccountScheduleLayerPriorityFailback, "same_account_retry"}, decision.Layer)
	}
	return sel
}

func TestOpenAIPriorityFailbackLifecycle(t *testing.T) {
	for _, mode := range []string{"legacy", "legacy-batch", "advanced", "weighted"} {
		t.Run(mode, func(t *testing.T) {
			ctx := WithAccountRetryState(context.Background())
			svc, cache, accounts := priorityFailbackFixture(t, mode == "advanced" || mode == "weighted", mode == "weighted")
			svc.cfg.Gateway.Scheduling.LoadBatchEnabled = mode != "legacy"
			svc.RecordOpenAIAccountFailover(ctx, nil, "session", "gpt-5.1", &accounts[0])
			require.Equal(t, 5*time.Minute, cache.window)
			pickPriorityFailback(t, ctx, svc, nil, 2)
			require.Equal(t, 1, cache.reservations)
			cache.window = 0
			trial := pickPriorityFailback(t, ctx, svc, nil, 1)
			require.NotNil(t, trial.priorityFailback)
			require.NoError(t, svc.BindAdmittedSession(ctx, nil, "session", trial))
			require.EqualValues(t, 2, cache.sessionBindings["openai:session"])
			pickPriorityFailback(t, context.Background(), svc, nil, 2)
			svc.CommitOpenAIPriorityFailback(ctx, trial, nil, errors.New("failed"))
			svc.CommitOpenAIPriorityFailback(ctx, trial, &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.failed"}, nil)
			require.EqualValues(t, 2, cache.sessionBindings["openai:session"])
			svc.RecordOpenAIAccountFailover(ctx, nil, "session", "gpt-5.1", trial.Account)
			pickPriorityFailback(t, ctx, svc, map[int64]struct{}{1: {}}, 2)
			pickPriorityFailback(t, ctx, svc, nil, 2)
			require.Equal(t, 3, cache.reservations)
			cache.window = 0
			trial = pickPriorityFailback(t, ctx, svc, nil, 1)
			for _, configured := range []bool{false, true} {
				SetOpenAIAccountRetryTarget(ctx, trial, configured)
				retry := pickPriorityFailback(t, ctx, svc, nil, 1)
				require.Same(t, trial.priorityFailback, retry.priorityFailback)
				require.NoError(t, svc.BindAdmittedSession(ctx, nil, "session", retry))
				require.EqualValues(t, 2, cache.sessionBindings["openai:session"])
				trial = retry
			}
			svc.CommitOpenAIPriorityFailback(ctx, trial, &OpenAIForwardResult{}, nil)
			require.EqualValues(t, 1, cache.sessionBindings["openai:session"])
			pickPriorityFailback(t, ctx, svc, nil, 1)
			cache.sessionBindings["openai:session"] = 2
			svc.CommitOpenAIPriorityFailback(ctx, trial, &OpenAIForwardResult{}, nil)
			require.EqualValues(t, 2, cache.sessionBindings["openai:session"], "later WS turns cannot rebind")
		})
	}
}

func TestOpenAIPriorityFailbackProfitControl(t *testing.T) {
	for _, mode := range []string{"legacy", "advanced", "weighted"} {
		t.Run(mode, func(t *testing.T) {
			svc, cache, accounts := priorityFailbackFixture(t, mode != "legacy", mode == "weighted")
			group := profitControlTestGroup(7, 0.5, 0)
			for i := range accounts {
				accounts[i].GroupIDs = []int64{group.ID}
				profitControlTestAccountWithRate(&accounts[i], 0.3)
			}
			pick := func(ctx context.Context, excluded map[int64]struct{}, want int64) *AccountSelectionResult {
				t.Helper()
				sel, _, err := svc.SelectAccountWithScheduler(ctx, &group.ID, "", "session", "gpt-5.1", excluded, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.NotNil(t, sel)
				if sel.ReleaseFunc != nil {
					t.Cleanup(sel.ReleaseFunc)
				}
				require.Equal(t, want, sel.Account.ID)
				require.True(t, sel.ProfitGateActive())
				admitCtx := ContextWithSelectionProfitGate(ctx, sel)
				_, vetoed, _ := svc.ProfitControlVetoLatest(admitCtx, sel.Account)
				require.False(t, vetoed)
				require.NoError(t, svc.BindAdmittedSession(admitCtx, &group.ID, "session", sel))
				return sel
			}
			ctx := WithAccountRetryState(profitControlTestCtx(group))
			require.NoError(t, svc.BindStickySession(ctx, &group.ID, "session", 1))
			primary := pick(ctx, nil, 1)
			svc.RecordOpenAIAccountFailover(ctx, &group.ID, "session", "gpt-5.1", primary.Account)
			backup := pick(ctx, map[int64]struct{}{1: {}}, 2)
			require.EqualValues(t, 1, cache.sessionBindings["openai:session"])
			svc.CommitOpenAIPriorityFailback(ctx, backup, &OpenAIForwardResult{}, nil)
			require.EqualValues(t, 2, cache.sessionBindings["openai:session"])

			ctx = WithAccountRetryState(profitControlTestCtx(group))
			pick(ctx, nil, 2)
			cache.window = 0
			profitControlTestAccountWithRate(&accounts[0], 0.8)
			pick(ctx, nil, 2)
			cache.window = 0
			profitControlTestAccountWithRate(&accounts[0], 0.3)
			trial := pick(ctx, nil, 1)
			require.NotNil(t, trial.priorityFailback)
			require.EqualValues(t, 2, cache.sessionBindings["openai:session"])
			svc.CommitOpenAIPriorityFailback(ctx, trial, &OpenAIForwardResult{}, nil)
			require.EqualValues(t, 1, cache.sessionBindings["openai:session"])
		})
	}
}

func TestOpenAIPriorityFailbackEligibility(t *testing.T) {
	for _, mode := range []string{"disabled", "equal", "busy", "rate-limited", "incompatible", "low-rate", "subscription", "excluded", "retry", "guardian", "strict", "rebound"} {
		t.Run(mode, func(t *testing.T) {
			svc, cache, accounts := priorityFailbackFixture(t, mode == "subscription" || mode == "strict", false)
			settings := svc.rateLimitService.settingService.settingRepo.(*openAIAdvancedSchedulerSettingRepoStub).values
			ctx := WithAccountRetryState(context.Background())
			var excluded map[int64]struct{}
			switch mode {
			case "disabled":
				delete(settings, SettingKeyOpenAIPriorityFailbackEnabled)
			case "equal":
				accounts[0].Priority = accounts[1].Priority
			case "busy":
				svc.concurrencyService = NewConcurrencyService(schedulerTestConcurrencyCache{acquireResults: map[int64]bool{1: false}})
			case "rate-limited":
				until := time.Now().Add(time.Hour)
				accounts[0].RateLimitResetAt = &until
			case "incompatible":
				accounts[0].Credentials = map[string]any{"model_mapping": map[string]any{"other": "other"}}
			case "low-rate":
				settings[SettingKeyOpenAILowUpstreamRatePriorityEnabled] = "true"
				rate := 2.0
				accounts[0].RateMultiplier = &rate
			case "subscription":
				settings[SettingKeyOpenAIAdvancedSchedulerSubscriptionPriorityEnabled] = "true"
				accounts[1].Type = AccountTypeOAuth
				accounts[1].Credentials = map[string]any{"plan_type": "plus"}
			case "excluded":
				excluded = map[int64]struct{}{1: {}}
			case "retry":
				SetAccountRetryTarget(ctx, 2)
			case "guardian":
				ctx = context.WithValue(ctx, openAIGuardianParentAffinityContextKey{}, openAIGuardianParentAffinity{currentSessionHash: "session"})
			case "strict":
				require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, 0, "resp_bound", 2, time.Hour))
				sel, decision, err := svc.SelectAccountWithScheduler(ctx, nil, "resp_bound", "session", "gpt-5.1", nil, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				if sel.ReleaseFunc != nil {
					t.Cleanup(sel.ReleaseFunc)
				}
				require.True(t, decision.StickyPreviousHit)
				require.EqualValues(t, 2, sel.Account.ID)
				require.Zero(t, cache.reservations)
				return
			case "rebound":
				trial := pickPriorityFailback(t, ctx, svc, nil, 1)
				require.NoError(t, svc.BindStickySession(ctx, nil, "session", 3))
				svc.CommitOpenAIPriorityFailback(ctx, trial, &OpenAIForwardResult{}, nil)
				require.EqualValues(t, 3, cache.sessionBindings["openai:session"])
				return
			}
			sel := pickPriorityFailback(t, ctx, svc, excluded, 2)
			require.Nil(t, sel.priorityFailback)
			if mode == "disabled" || mode == "retry" || mode == "guardian" || mode == "excluded" {
				require.Zero(t, cache.reservations)
			}
		})
	}
}
