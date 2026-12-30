//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestUpstreamErrorRulePreview(t *testing.T) {
	input := defaultUpstreamErrorRules()
	for _, tc := range []struct {
		status int
		body   string
		hit    bool
	}{
		{400, "当前会话模型已回复 100 轮，达到上限。", true},
		{400, `{"error":{"message":"This conversation has reached 100 MODEL TURNS."}}`, true},
		{400, `{"response":{"error":{"detail":"100 model turns"}}}`, true},
		{400, `{"error":{"message":"invalid input","detail":{"input":"model turns"}},"input":"model turns"}`, false},
		{400, `{"error":{"message":"model turns","code":"cyber_policy"}}`, false},
		{400, `{"error":{"message":"model turns","code":"context_length_exceeded"}}`, false},
		{400, "100 model turns exceed maximum context length", false},
		{400, `{"error":{"code":"other","message":"model turns"},"response":{"error":{"code":"context_too_large"}}}`, false},
		{200, "model turns", false}, {429, "model turns", false}, {400, "other", false},
	} {
		m, err := PreviewUpstreamErrorRules(input, 1, 2, tc.status, []byte(tc.body))
		require.NoError(t, err)
		require.Equal(t, tc.hit, m != nil, tc.body)
		if m != nil {
			require.Equal(t, 1, m.MaxSwitches)
			require.Equal(t, "switch", m.Action)
		}
	}
	input[0].Enabled = false
	m, err := PreviewUpstreamErrorRules(input, 1, 2, 400, []byte("model turns"))
	require.NoError(t, err)
	require.Nil(t, m)
}

func TestUpstreamErrorRuleOrderScopeAndValidation(t *testing.T) {
	rules := []UpstreamErrorRule{
		{ID: "g", Name: "group", Scope: "group", ScopeIDs: []int64{1}, Enabled: true, ErrorCode: "limit", Keywords: []string{"other", "turns"}, Pattern: "[0-9]+ turns", Action: "return"},
		{ID: "a", Name: "account", Scope: "account", ScopeIDs: []int64{2}, Enabled: true, Action: "switch"},
	}
	for _, tc := range []struct {
		group, account int64
		body, want     string
	}{
		{1, 2, `{"error":{"code":"limit","message":"100 turns"}}`, "g"},
		{2, 2, `{"error":{"code":"limit","message":"100 turns"}}`, "a"},
		{1, 2, "100 turns", "a"},
		{1, 2, `{"error":{"code":"limit","message":"turns"}}`, "a"},
		{1, 3, "other", ""}, {1, 2, `{"error":{"code":"cyber_policy"}}`, ""},
		{1, 2, "maximum context length", ""},
	} {
		m, err := PreviewUpstreamErrorRules(rules, tc.group, tc.account, 400, []byte(tc.body))
		require.NoError(t, err)
		if tc.want == "" {
			require.Nil(t, m)
		} else {
			require.NotNil(t, m)
			require.Equal(t, tc.want, m.ID)
		}
	}
	_, err := compileUpstreamErrorRules(append(rules, rules[0]))
	require.Error(t, err)
	rules[0].Pattern = "["
	_, err = compileUpstreamErrorRules(rules)
	require.Error(t, err)
}

type upstreamRuleTestRepo struct {
	SettingRepository
	mu  sync.Mutex
	raw string
	err error
}

func (r *upstreamRuleTestRepo) GetValue(_ context.Context, _ string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return "", r.err
	}
	if r.raw == "" {
		return "", ErrSettingNotFound
	}
	return r.raw, nil
}
func (r *upstreamRuleTestRepo) Set(_ context.Context, _, raw string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.raw = raw
	return nil
}

func TestUpstreamErrorRulePersistence(t *testing.T) {
	ctx := context.Background()
	repo := &upstreamRuleTestRepo{}
	s := NewSettingService(repo, nil)
	rules, err := s.GetUpstreamErrorRules(ctx)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	rules[0].Keywords[0] = "mutated"
	last := s.upstreamRules.current.Load()
	require.Equal(t, "model turns", last.rules[0].Keywords[0])
	repo.err = errors.New("offline")
	s.refreshUpstreamErrorRules(ctx)
	require.Same(t, last, s.upstreamRules.current.Load())
	_, err = s.SetUpstreamErrorRules(ctx, []UpstreamErrorRule{})
	require.Error(t, err)
	require.Same(t, last, s.upstreamRules.current.Load())
	repo.err = nil
	repo.raw = "null"
	s.refreshUpstreamErrorRules(ctx)
	require.Same(t, last, s.upstreamRules.current.Load())
	_, err = s.SetUpstreamErrorRules(ctx, []UpstreamErrorRule{})
	require.NoError(t, err)
	require.Equal(t, "[]", repo.raw)
	rules, err = NewSettingService(repo, nil).GetUpstreamErrorRules(ctx)
	require.NoError(t, err)
	require.Empty(t, rules)
}

func TestUpstreamErrorRuleRedisInvalidation(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	repo := &upstreamRuleTestRepo{}
	a, b := NewSettingService(repo, nil), NewSettingService(repo, nil)
	a.startUpstreamErrorRules(client)
	defer a.StopUpstreamErrorRules()
	b.startUpstreamErrorRules(client)
	defer b.StopUpstreamErrorRules()
	require.Len(t, b.upstreamRules.current.Load().rules, 1)
	require.Eventually(t, func() bool {
		n, err := client.PubSubNumSub(context.Background(), "sub2api:settings:upstream_error_rules:invalidate").Result()
		return err == nil && n["sub2api:settings:upstream_error_rules:invalidate"] == 2
	}, 3*time.Second, 10*time.Millisecond)
	_, err := a.SetUpstreamErrorRules(context.Background(), []UpstreamErrorRule{})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(b.upstreamRules.current.Load().rules) == 0 }, 3*time.Second, 10*time.Millisecond)
}

func TestUpstreamErrorRuleHTTPPriority(t *testing.T) {
	ctx := context.Background()
	settings := NewSettingService(&upstreamRuleTestRepo{}, nil)
	_, err := settings.SetUpstreamErrorRules(ctx, []UpstreamErrorRule{{ID: "all", Name: "all", Enabled: true, Scope: "global", Action: "return"}})
	require.NoError(t, err)
	s := &OpenAIGatewayService{settingService: settings}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Credentials: map[string]any{"api_key": "example-key", "base_url": "https://example.test"}}
	resp := &http.Response{StatusCode: 400}
	c := &gin.Context{}
	failure := s.failoverOpenAIUpstreamHTTPError(ctx, c, account, resp, []byte("example-key example.test"), "", "test")
	require.NotNil(t, failure)
	require.False(t, failure.ShouldRetryNextAccount())
	require.False(t, failure.ShouldReportAccountScheduleFailure())
	require.False(t, failure.RetryableOnSameAccount)
	require.NotContains(t, failure.ClientMessage, "example-key")
	require.NotContains(t, failure.ClientMessage, "example.test")
	require.Nil(t, s.failoverOpenAIUpstreamHTTPError(ctx, c, account, resp, []byte(`{"error":{"code":"cyber_policy"}}`), "", "test"))
	account.Platform = PlatformGrok
	require.Nil(t, s.applyUpstreamErrorRule(ctx, c, account, resp, []byte("other")))
}

func TestBuiltInUpstreamPreviewPaths(t *testing.T) {
	const missing = `{"error":{"type":"model_not_found","message":"Model is not supported by any configured account in this group"}}`
	for _, tc := range []struct {
		path        string
		status      int
		body, id    string
		conditional bool
	}{
		{"responses", 404, missing, builtInModelUnavailable, true},
		{"responses", 404, "no endpoint", "", true},
		{"passthrough", 404, missing, "", true},
		{"embeddings", 404, missing, "", true},
		{"chat", 401, "unauthorized", builtInCredential, false},
		{"messages", 429, "rate limited", builtInCapacity, false},
		{"responses", 413, "too large", builtInCompatibility, false},
		{"responses", 408, "timeout", builtInClientError, false},
		{"images", 503, "unavailable", builtInServerError, false},
		{"passthrough", 503, "unavailable", builtInServerError, true},
		{"passthrough", 501, "not implemented", "", true},
		{"responses", 502, `{"error":{"code":"context_length_exceeded"}}`, "", false},
	} {
		m, conditional, err := PreviewOpenAIUpstreamRuleConfiguration([]UpstreamErrorRule{}, nil, 0, 0, tc.status, tc.path, []byte(tc.body))
		require.NoError(t, err)
		require.Equal(t, tc.conditional, conditional, "%+v", tc)
		if tc.id == "" {
			require.Nil(t, m, "%+v", tc)
			continue
		}
		require.NotNil(t, m, "%+v", tc)
		require.Equal(t, tc.id, m.ID, "%+v", tc)
		require.Equal(t, "built_in", m.Source)
		require.Equal(t, "switch", m.Action)
	}
}

func TestBuiltInUpstreamRequestSnapshot(t *testing.T) {
	settings := NewSettingService(&upstreamRuleTestRepo{}, nil)
	s := &OpenAIGatewayService{settingService: settings}
	enabled := false
	overrides := []BuiltInUpstreamRuleOverride{{ID: builtInServerError, Enabled: &enabled, MaxSwitches: 2}}
	rules := []UpstreamErrorRule{{ID: "multi", Name: "multi", Scope: "global", Enabled: true, Action: "return", StatusCodes: []int{429, 401, 429}}}
	ctx := context.Background()
	saved, err := settings.SetUpstreamRuleConfiguration(ctx, rules, &overrides)
	require.NoError(t, err)
	require.Equal(t, []int{401, 429}, saved.Rules[0].StatusCodes)
	saved.Rules[0].StatusCodes[0] = 400
	rules[0].StatusCodes[0] = 400
	enabled = true
	c := &gin.Context{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	classify := func(c *gin.Context) *UpstreamErrorRuleMatch {
		return s.withBuiltInHTTPRule(c, account, &UpstreamFailoverError{StatusCode: 502}, false).UpstreamRule
	}
	require.Equal(t, "return", classify(c).Action)
	_, err = settings.SetUpstreamRuleConfiguration(ctx, []UpstreamErrorRule{}, &[]BuiltInUpstreamRuleOverride{})
	require.NoError(t, err)
	require.Equal(t, "return", classify(c).Action)
	require.Equal(t, "switch", classify(&gin.Context{}).Action)
	for _, status := range []int{401, 429} {
		m, _ := s.openAIHTTPRuleSnapshot(c).match(0, 1, status, nil)
		require.NotNil(t, m)
		require.Equal(t, "custom", m.Source)
	}
	m, _ := s.openAIHTTPRuleSnapshot(c).match(0, 1, 400, nil)
	require.Nil(t, m)
	for _, status := range []int{200, 399, 600} {
		require.Nil(t, s.withBuiltInHTTPRule(c, account, &UpstreamFailoverError{StatusCode: status}, false).UpstreamRule)
	}
	account.Platform = PlatformGrok
	require.Nil(t, classify(c))
}

func TestBuiltInUpstreamPreviewRequestFiltered(t *testing.T) {
	body := []byte(`{"error":{"code":"request_filtered","message":"Request filtered"}}`)
	for _, path := range []string{"responses", "passthrough", "chat", "messages", "images", "embeddings"} {
		rules := []UpstreamErrorRule{{ID: "override", Name: "Override", Enabled: true, Scope: "global", Action: "switch"}}
		match, conditional, err := PreviewOpenAIUpstreamRuleConfiguration(rules, nil, 0, 0, 400, path, body)
		require.NoError(t, err)
		require.True(t, conditional)
		if path == "responses" {
			require.NotNil(t, match)
			require.Equal(t, "override", match.ID)
		} else {
			require.Nil(t, match)
		}
	}
	match, conditional, err := PreviewOpenAIUpstreamRuleConfiguration([]UpstreamErrorRule{}, nil, 0, 0, 400, "responses", body)
	require.NoError(t, err)
	require.True(t, conditional)
	require.NotNil(t, match)
	require.Equal(t, builtInCompatibility, match.ID)
}
