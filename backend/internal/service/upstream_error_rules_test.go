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
