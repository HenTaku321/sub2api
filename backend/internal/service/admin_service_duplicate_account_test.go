//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type duplicateAccountRepoStub struct {
	*sparkShadowRepoStub
	atomicCreateErr error
	accountGroupsOf map[int64][]AccountGroup
}

func newDuplicateAccountRepoStub() *duplicateAccountRepoStub {
	return &duplicateAccountRepoStub{
		sparkShadowRepoStub: newSparkShadowRepoStub(),
		accountGroupsOf:     make(map[int64][]AccountGroup),
	}
}

func (s *duplicateAccountRepoStub) CreateWithAccountGroups(ctx context.Context, account *Account, groups []AccountGroup) error {
	if s.atomicCreateErr != nil {
		return s.atomicCreateErr
	}
	groupIDs := make([]int64, 0, len(groups))
	for _, group := range groups {
		groupIDs = append(groupIDs, group.GroupID)
	}
	account.GroupIDs = groupIDs
	if err := s.Create(ctx, account); err != nil {
		return err
	}
	clonedGroups := make([]AccountGroup, len(groups))
	copy(clonedGroups, groups)
	for i := range clonedGroups {
		clonedGroups[i].AccountID = account.ID
	}
	account.AccountGroups = clonedGroups
	s.accountGroupsOf[account.ID] = clonedGroups
	if len(groupIDs) > 0 {
		s.groupsOf[account.ID] = append([]int64(nil), groupIDs...)
	}
	stored := *account
	s.accounts[account.ID] = &stored
	s.mockAccountRepoForGemini.accountsByID[account.ID] = &stored
	return nil
}

func (s *duplicateAccountRepoStub) FindByExtraField(_ context.Context, key string, value any) ([]Account, error) {
	wanted, ok := value.(string)
	if !ok {
		return nil, nil
	}
	var matches []Account
	for _, account := range s.accounts {
		if actual, ok := account.Extra[key].(string); ok && actual == wanted {
			matches = append(matches, *account)
		}
	}
	return matches, nil
}

func TestDuplicateAccountCopiesConfigurationAndResetsRuntimeState(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}

	notes := "keep this note"
	proxyID := int64(17)
	originalProxyID := int64(11)
	rateMultiplier := 1.25
	loadFactor := 9
	expiresAt := time.Date(2027, time.March, 4, 5, 6, 7, 0, time.UTC)
	rateLimitedAt := time.Now().Add(-time.Minute)
	rateLimitResetAt := time.Now().Add(time.Hour)
	overloadUntil := time.Now().Add(2 * time.Hour)
	tempUnschedulableUntil := time.Now().Add(3 * time.Hour)
	sessionWindowStart := time.Now().Add(-2 * time.Hour)
	sessionWindowEnd := time.Now().Add(2 * time.Hour)

	source := &Account{
		Name:                  "primary",
		Notes:                 &notes,
		Platform:              PlatformAnthropic,
		Type:                  AccountTypeAPIKey,
		ProxyID:               &proxyID,
		ProxyFallbackOriginID: &originalProxyID,
		Concurrency:           6,
		Priority:              40,
		RateMultiplier:        &rateMultiplier,
		LoadFactor:            &loadFactor,
		Status:                StatusError,
		Schedulable:           true,
		ErrorMessage:          "upstream unavailable",
		ExpiresAt:             &expiresAt,
		AutoPauseOnExpired:    false,
		Credentials: map[string]any{
			"api_key": "secret",
			"nested":  map[string]any{"token": "source-token"},
		},
		Extra: map[string]any{
			"config":                          map[string]any{"region": "us-east-1"},
			"items":                           []any{map[string]any{"enabled": true}},
			"quota_limit":                     1000,
			"quota_used":                      450,
			"quota_daily_used":                25,
			"quota_daily_start":               "2026-07-15T00:00:00Z",
			"model_rate_limits":               map[string]any{"gpt-5": "2099-01-01T00:00:00Z"},
			"codex_5h_used_percent":           80,
			"codex_cli_only":                  true,
			"grok_usage_snapshot":             map[string]any{"status_code": 429},
			"openai_responses_supported":      false,
			"openai_compact_checked_at":       "2026-07-15T00:00:00Z",
			"session_window_utilization":      0.8,
			"passive_usage_sampled_at":        "2026-07-15T00:00:00Z",
			"antigravity_force_token_refresh": true,
			"antigravity_credits_overages":    map[string]any{"enabled": true},
			"crs_account_id":                  "remote-42",
			"crs_kind":                        "openai-api-key",
			"crs_synced_at":                   "2026-07-15T00:00:00Z",
		},
		GroupIDs:                []int64{7, 3},
		AccountGroups:           []AccountGroup{{GroupID: 7, Priority: 50}, {GroupID: 3, Priority: 7}},
		RateLimitedAt:           &rateLimitedAt,
		RateLimitResetAt:        &rateLimitResetAt,
		OverloadUntil:           &overloadUntil,
		TempUnschedulableUntil:  &tempUnschedulableUntil,
		TempUnschedulableReason: "maintenance",
		SessionWindowStart:      &sessionWindowStart,
		SessionWindowEnd:        &sessionWindowEnd,
		SessionWindowStatus:     "active",
	}
	source.Extra[UpstreamBillingProbeEnabledExtraKey] = true
	source.Extra[UpstreamBillingRateSyncEnabledExtraKey] = true
	source.Extra[UpstreamBillingProbeExtraKey] = map[string]any{"status": "ok"}
	require.NoError(t, repo.Create(ctx, source))

	duplicate, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "")

	require.NoError(t, err)
	require.NotEqual(t, source.ID, duplicate.ID)
	require.Equal(t, "primary (Copy)", duplicate.Name)
	require.Equal(t, source.Platform, duplicate.Platform)
	require.Equal(t, source.Type, duplicate.Type)
	require.Equal(t, source.Concurrency, duplicate.Concurrency)
	require.Equal(t, source.Priority, duplicate.Priority)
	require.Equal(t, source.AutoPauseOnExpired, duplicate.AutoPauseOnExpired)
	require.Equal(t, source.GroupIDs, duplicate.GroupIDs)
	require.Equal(t, source.Credentials, duplicate.Credentials)
	require.Equal(t, map[string]any{
		"config":         map[string]any{"region": "us-east-1"},
		"items":          []any{map[string]any{"enabled": true}},
		"quota_limit":    float64(1000),
		"codex_cli_only": true,
	}, duplicate.Extra)
	require.NotContains(t, duplicate.Extra, UpstreamBillingRateSyncEnabledExtraKey)
	require.NotNil(t, duplicate.ExpiresAt)
	require.True(t, source.ExpiresAt.Equal(*duplicate.ExpiresAt))
	require.Equal(t, source.Notes, duplicate.Notes)
	require.Equal(t, source.ProxyFallbackOriginID, duplicate.ProxyID)
	require.Equal(t, source.RateMultiplier, duplicate.RateMultiplier)
	require.Equal(t, source.LoadFactor, duplicate.LoadFactor)
	require.Equal(t, source.GroupIDs, repo.groupsOf[duplicate.ID])
	require.Equal(t, []AccountGroup{
		{AccountID: duplicate.ID, GroupID: 7, Priority: 50},
		{AccountID: duplicate.ID, GroupID: 3, Priority: 7},
	}, repo.accountGroupsOf[duplicate.ID])

	require.Equal(t, StatusActive, duplicate.Status)
	require.False(t, duplicate.Schedulable)
	require.Empty(t, duplicate.ErrorMessage)
	require.Nil(t, duplicate.LastUsedAt)
	require.Nil(t, duplicate.RateLimitedAt)
	require.Nil(t, duplicate.RateLimitResetAt)
	require.Nil(t, duplicate.OverloadUntil)
	require.Nil(t, duplicate.TempUnschedulableUntil)
	require.Empty(t, duplicate.TempUnschedulableReason)
	require.Nil(t, duplicate.SessionWindowStart)
	require.Nil(t, duplicate.SessionWindowEnd)
	require.Empty(t, duplicate.SessionWindowStatus)

	duplicate.Credentials["nested"].(map[string]any)["token"] = "changed"
	duplicate.Extra["config"].(map[string]any)["region"] = "changed"
	duplicate.Extra["items"].([]any)[0].(map[string]any)["enabled"] = false
	storedSource, getErr := repo.GetByID(ctx, source.ID)
	require.NoError(t, getErr)
	require.Equal(t, "source-token", storedSource.Credentials["nested"].(map[string]any)["token"])
	require.Equal(t, "us-east-1", storedSource.Extra["config"].(map[string]any)["region"])
	require.Equal(t, true, storedSource.Extra["items"].([]any)[0].(map[string]any)["enabled"])
	require.Equal(t, "remote-42", storedSource.Extra["crs_account_id"])
}

func TestDuplicateAccountRejectsCredentialShadow(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	parentID := int64(99)
	shadow := &Account{
		Name:            "shadow",
		Platform:        PlatformOpenAI,
		Type:            AccountTypeOAuth,
		ParentAccountID: &parentID,
		QuotaDimension:  QuotaDimensionSpark,
	}
	require.NoError(t, repo.Create(ctx, shadow))

	_, err := svc.DuplicateAccount(ctx, shadow.ID, "admin:1", "")

	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Equal(t, "ACCOUNT_DUPLICATE_SHADOW_UNSUPPORTED", infraerrors.Reason(err))
	require.Len(t, repo.accounts, 1)
}

func TestDuplicateAccountRejectsRotatingOrUnknownCredentialTypes(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken, "legacy-cookie"} {
		t.Run(accountType, func(t *testing.T) {
			ctx := context.Background()
			repo := newDuplicateAccountRepoStub()
			svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
			source := &Account{
				Name:        "rotating-credential-account",
				Platform:    PlatformOpenAI,
				Type:        accountType,
				Credentials: map[string]any{"refresh_token": "shared-token"},
			}
			require.NoError(t, repo.Create(ctx, source))

			_, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "")

			require.Error(t, err)
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
			require.Equal(t, "ACCOUNT_DUPLICATE_CREDENTIAL_TYPE_UNSUPPORTED", infraerrors.Reason(err))
			require.Len(t, repo.accounts, 1)
		})
	}
}

func TestDuplicateAccountPreservesUngroupedState(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	source := &Account{
		Name:        "ungrouped",
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "secret"},
		GroupIDs:    nil,
	}
	require.NoError(t, repo.Create(ctx, source))

	duplicate, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "")

	require.NoError(t, err)
	require.Empty(t, duplicate.GroupIDs)
	require.NotContains(t, repo.groupsOf, duplicate.ID)
}

func TestDuplicateAccountSimpleModeRejectsCompositeGroupBinding(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	groupRepo := &groupRepoStubForAdmin{getByIDByID: map[int64]*Group{
		9: {ID: 9, Platform: PlatformComposite},
	}}
	svc := &adminServiceImpl{
		cfg: &config.Config{RunMode: config.RunModeSimple}, groupRepo: groupRepo,
		accountRepo: repo, accountDuplicateRepo: repo,
	}
	source := &Account{
		Name: "composite-bound", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "secret"}, GroupIDs: []int64{9},
	}
	require.NoError(t, repo.Create(ctx, source))

	_, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "")

	require.Equal(t, "SIMPLE_MODE_GROUP_NOT_BINDABLE", infraerrors.Reason(err))
	require.Len(t, repo.accounts, 1)
}

func TestDuplicateAccountAtomicCreateFailureLeavesNoOrphan(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	source := &Account{
		Name:          "source",
		Platform:      PlatformAnthropic,
		Type:          AccountTypeAPIKey,
		Credentials:   map[string]any{"api_key": "secret"},
		GroupIDs:      []int64{7},
		AccountGroups: []AccountGroup{{GroupID: 7, Priority: 25}},
	}
	require.NoError(t, repo.Create(ctx, source))
	repo.atomicCreateErr = errors.New("group binding failed")

	_, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "")

	require.ErrorContains(t, err, "group binding failed")
	require.Len(t, repo.accounts, 1)
}

func TestDuplicateAccountNamePreservesSuffixWithinSchemaLimit(t *testing.T) {
	name := duplicateAccountName(strings.Repeat("界", 100))

	require.Equal(t, 100, utf8.RuneCountInString(name))
	require.True(t, strings.HasSuffix(name, " (Copy)"))
}

func TestDuplicateAccountReturnsExistingCopyForSameOperationKey(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	source := &Account{
		Name:        "source",
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "secret"},
	}
	require.NoError(t, repo.Create(ctx, source))

	first, err := svc.DuplicateAccount(ctx, source.ID, "admin:7", "stable-operation-key")
	require.NoError(t, err)
	second, err := svc.DuplicateAccount(ctx, source.ID, "admin:7", "stable-operation-key")
	require.NoError(t, err)
	recovered, err := svc.RecoverDuplicateAccount(ctx, source.ID, "admin:7", "stable-operation-key")
	require.NoError(t, err)
	otherAdminRecovery, err := svc.RecoverDuplicateAccount(ctx, source.ID, "admin:8", "stable-operation-key")
	require.NoError(t, err)
	otherAdminCopy, err := svc.DuplicateAccount(ctx, source.ID, "admin:8", "stable-operation-key")
	require.NoError(t, err)

	require.Equal(t, first.ID, second.ID)
	require.Equal(t, first.ID, recovered.ID)
	require.Nil(t, otherAdminRecovery, "durable recovery identity must remain scoped to the initiating admin")
	require.NotEqual(t, first.ID, otherAdminCopy.ID)
	require.Len(t, repo.accounts, 3)
	require.NotEmpty(t, first.Extra[duplicateAccountOperationIDExtraKey])
}

func TestDuplicateAccountCrossPlatformPreservesPortableConfiguration(t *testing.T) {
	for _, platforms := range [][2]string{{PlatformOpenAI, PlatformAnthropic}, {PlatformAnthropic, PlatformOpenAI}} {
		t.Run(platforms[0]+"_to_"+platforms[1], func(t *testing.T) {
			ctx := context.Background()
			repo := newDuplicateAccountRepoStub()
			svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
			notes := "shared relay"
			proxyID := int64(4)
			lastUsed := time.Now()
			source := &Account{
				Name: "relay", Notes: &notes, Platform: platforms[0], Type: AccountTypeAPIKey,
				ProxyID: &proxyID, Concurrency: 8, Priority: 12,
				GroupIDs: []int64{7}, AccountGroups: []AccountGroup{{GroupID: 7, Priority: 9}},
				Status: StatusError, ErrorMessage: "old error", LastUsedAt: &lastUsed,
				Credentials: map[string]any{
					"api_key": "relay-secret", "base_url": "https://relay.example/v1",
					"model_mapping": map[string]any{"*": "relay-model"},
					"pool_mode":     true, "same_account_retry_interval_seconds": 5,
					"header_override_enabled": true, "header_overrides": map[string]any{"X-Relay": "shared"},
					"api_protocol": "responses", "openai_capabilities": map[string]any{"responses": true},
					"compact_model_mapping": map[string]any{"gpt-5": "other"}, "account_mode": "coding",
					"oauth_token": "stale-token",
				},
				Extra: map[string]any{
					"quota_limit": 1000, "quota_daily_limit": 50, "quota_used": 500,
					"quota_daily_used": 25, "quota_daily_start": "2026-12-01T00:00:00Z",
					"base_rpm": 20, "rpm_strategy": "strict",
					"models_dev_force_models": []any{"relay-model"},
					"openai_passthrough":      true, "anthropic_passthrough": true,
					"codex_cli_only": true, "openai_responses_supported": true,
					"model_rate_limits":             map[string]any{"model": "2099-01-01T00:00:00Z"},
					"codex_auto_reset_credit_state": map[string]any{"last_reset": 123},
				},
			}
			require.NoError(t, repo.Create(ctx, source))
			options := DuplicateAccountOptions{Platform: platforms[1], Name: "new relay"}

			duplicate, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "cross-platform", options)

			require.NoError(t, err)
			require.NotEqual(t, source.ID, duplicate.ID)
			require.Equal(t, platforms[1], duplicate.Platform)
			require.Equal(t, "new relay", duplicate.Name)
			require.Equal(t, AccountTypeAPIKey, duplicate.Type)
			require.Equal(t, notes, *duplicate.Notes)
			require.Equal(t, proxyID, *duplicate.ProxyID)
			require.Equal(t, 8, duplicate.Concurrency)
			require.Equal(t, 12, duplicate.Priority)
			require.Equal(t, "relay-secret", duplicate.Credentials["api_key"])
			require.Equal(t, "https://relay.example/v1", duplicate.Credentials["base_url"])
			require.Equal(t, source.Credentials["model_mapping"], duplicate.Credentials["model_mapping"])
			require.Equal(t, true, duplicate.Credentials["pool_mode"])
			require.Equal(t, float64(5), duplicate.Credentials["same_account_retry_interval_seconds"])
			require.Equal(t, map[string]any{"x-relay": "shared"}, duplicate.Credentials["header_overrides"])
			for _, key := range []string{"api_protocol", "openai_capabilities", "compact_model_mapping", "account_mode", "oauth_token"} {
				require.NotContains(t, duplicate.Credentials, key)
			}
			require.Equal(t, float64(1000), duplicate.Extra["quota_limit"])
			require.Equal(t, float64(50), duplicate.Extra["quota_daily_limit"])
			require.Equal(t, float64(20), duplicate.Extra["base_rpm"])
			require.Equal(t, "strict", duplicate.Extra["rpm_strategy"])
			require.Equal(t, []any{"relay-model"}, duplicate.Extra["models_dev_force_models"])
			for _, key := range []string{"quota_used", "quota_daily_used", "quota_daily_start", "openai_passthrough", "anthropic_passthrough", "codex_cli_only", "openai_responses_supported", "model_rate_limits", "codex_auto_reset_credit_state"} {
				require.NotContains(t, duplicate.Extra, key)
			}
			require.Empty(t, duplicate.GroupIDs)
			require.Empty(t, duplicate.AccountGroups)
			require.Empty(t, repo.accountGroupsOf[duplicate.ID])
			require.False(t, duplicate.Schedulable)
			require.Nil(t, duplicate.LastUsedAt)
			require.Empty(t, duplicate.ErrorMessage)
			require.Equal(t, StatusActive, duplicate.Status)
			duplicate.Credentials["model_mapping"].(map[string]any)["*"] = "changed"
			require.Equal(t, "relay-model", source.Credentials["model_mapping"].(map[string]any)["*"])
			require.Equal(t, platforms[0], source.Platform)
			require.Equal(t, 500, source.Extra["quota_used"])
		})
	}
}

func TestDuplicateAccountCustomSamePlatformPreservesGroups(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	source := &Account{
		Name: "relay", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "secret"}, GroupIDs: []int64{7},
		Extra: map[string]any{"openai_passthrough": true, "codex_auto_reset_credit_state": map[string]any{"last_reset": 123}},
	}
	require.NoError(t, repo.Create(ctx, source))
	duplicate, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "", DuplicateAccountOptions{Platform: " OpenAI ", Name: " renamed "})
	require.NoError(t, err)
	require.Equal(t, "renamed", duplicate.Name)
	require.Equal(t, source.GroupIDs, duplicate.GroupIDs)
	require.Equal(t, true, duplicate.Extra["openai_passthrough"])
	require.NotContains(t, duplicate.Extra, "codex_auto_reset_credit_state")
}

func TestDuplicateAccountExplicitModelMappingReplacesSourceDefaults(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, sourcePlatform, targetPlatform string
	}{
		{"same platform", PlatformOpenAI, PlatformOpenAI},
		{"cross platform", PlatformOpenAI, PlatformAnthropic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newDuplicateAccountRepoStub()
			svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
			source := &Account{
				Name: "relay", Platform: tc.sourcePlatform, Type: AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "secret", "model_mapping": map[string]any{"source-only": "source-only"}},
				Extra:       map[string]any{OllamaCloudAllowedModelsExtraKey: []any{"old-model"}},
			}
			require.NoError(t, repo.Create(ctx, source))
			defaults := map[string]string{"target-default": "target-default"}
			copy, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "mapping-"+tc.name, DuplicateAccountOptions{
				Platform: tc.targetPlatform, ModelMapping: &defaults,
			})
			require.NoError(t, err)
			require.Equal(t, map[string]any{"target-default": "target-default"}, copy.Credentials["model_mapping"])
			require.NotContains(t, copy.Extra, OllamaCloudAllowedModelsExtraKey)
			require.Equal(t, map[string]any{"source-only": "source-only"}, source.Credentials["model_mapping"])
		})
	}

	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	source := &Account{Name: "relay", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "secret", "model_mapping": map[string]any{"source-only": "source-only"}}}
	require.NoError(t, repo.Create(ctx, source))
	empty := map[string]string{}
	copy, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "mapping-empty", DuplicateAccountOptions{ModelMapping: &empty})
	require.NoError(t, err)
	require.NotContains(t, copy.Credentials, "model_mapping")
}

func TestDuplicateAccountRejectsInvalidCustomOptions(t *testing.T) {
	for _, tc := range []struct {
		name, sourceType, platform, targetName, reason string
	}{
		{"unknown platform", AccountTypeAPIKey, "unknown", "", "ACCOUNT_DUPLICATE_PLATFORM_INVALID"},
		{"composite platform", AccountTypeAPIKey, PlatformComposite, "", "ACCOUNT_DUPLICATE_PLATFORM_INVALID"},
		{"oauth target", AccountTypeAPIKey, PlatformAntigravity, "", "ACCOUNT_DUPLICATE_PLATFORM_UNSUPPORTED"},
		{"bedrock source", AccountTypeBedrock, PlatformOpenAI, "", "ACCOUNT_DUPLICATE_PLATFORM_UNSUPPORTED"},
		{"service account source", AccountTypeServiceAccount, PlatformOpenAI, "", "ACCOUNT_DUPLICATE_PLATFORM_UNSUPPORTED"},
		{"upstream source", AccountTypeUpstream, PlatformOpenAI, "", "ACCOUNT_DUPLICATE_PLATFORM_UNSUPPORTED"},
		{"long name", AccountTypeAPIKey, PlatformOpenAI, strings.Repeat("界", 101), "ACCOUNT_DUPLICATE_NAME_INVALID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo := newDuplicateAccountRepoStub()
			svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
			source := &Account{Name: "source", Platform: PlatformAnthropic, Type: tc.sourceType, Credentials: map[string]any{"api_key": "secret"}}
			require.NoError(t, repo.Create(ctx, source))
			_, err := svc.DuplicateAccount(ctx, source.ID, "admin:1", "", DuplicateAccountOptions{Platform: tc.platform, Name: tc.targetName})
			require.Equal(t, tc.reason, infraerrors.Reason(err))
			require.Len(t, repo.accounts, 1)
		})
	}
}

func TestDuplicateAccountRecoveryIsScopedToCustomOptions(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateAccountRepoStub()
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	source := &Account{Name: "relay", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "secret"}}
	require.NoError(t, repo.Create(ctx, source))
	options := DuplicateAccountOptions{Platform: PlatformAnthropic, Name: "custom"}
	first, err := svc.DuplicateAccount(ctx, source.ID, "admin:7", "key", options)
	require.NoError(t, err)
	replayed, err := svc.DuplicateAccount(ctx, source.ID, "admin:7", "key", options)
	require.NoError(t, err)
	require.Equal(t, first.ID, replayed.ID)
	recovered, err := svc.RecoverDuplicateAccount(ctx, source.ID, "admin:7", "key", options)
	require.NoError(t, err)
	require.Equal(t, first.ID, recovered.ID)
	for _, option := range []DuplicateAccountOptions{
		{}, {Platform: PlatformGemini, Name: "custom"}, {Platform: PlatformAnthropic, Name: "other"},
		{Platform: PlatformAnthropic, Name: "custom", ModelMapping: &map[string]string{}},
	} {
		recovered, err = svc.RecoverDuplicateAccount(ctx, source.ID, "admin:7", "key", option)
		require.NoError(t, err)
		require.Nil(t, recovered)
	}
	require.Len(t, repo.accounts, 2)
}
