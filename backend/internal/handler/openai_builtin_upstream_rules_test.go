//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type upstreamRuleCooldownRepo struct {
	service.AccountRepository
	reasons []string
}

func (r *upstreamRuleCooldownRepo) SetModelRateLimit(_ context.Context, id int64, scope string, reset time.Time, reason ...string) error {
	r.reasons = append(r.reasons, reason...)
	return nil
}

func ruleRejection(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestBuiltInUpstreamModelNotFound(t *testing.T) {
	const msg = "Model \"gpt-6.3-astra\" is not supported by any configured account in this group"
	for _, tc := range []struct {
		name, typ, message   string
		pool, pass, disabled bool
		custom, decision     string
		status               int
		cooldown             bool
	}{
		{"typed", "model_not_found", msg, false, false, false, "", "switch", 200, true},
		{"disabled", "model_not_found", msg, false, false, true, "", "disabled", 502, true},
		{"message_only", "", msg, false, false, false, "", "", 502, false},
		{"ordinary", "not_found_error", "endpoint not found", false, false, false, "", "", 502, false},
		{"pool", "model_not_found", msg, true, false, false, "", "switch", 200, false},
		{"passthrough", "model_not_found", msg, false, true, false, "", "", 404, true},
		{"custom_return", "model_not_found", msg, false, false, false, "return", "return", 404, true},
		{"custom_switch", "model_not_found", msg, false, false, true, "switch", "switch", 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
			rules := []service.UpstreamErrorRule{}
			if tc.custom != "" {
				rules = append(rules, service.UpstreamErrorRule{ID: "model_unavailable", Name: "custom 404", Enabled: true, Scope: "account", ScopeIDs: []int64{1}, StatusCodes: []int{404}, Action: tc.custom})
			}
			var overrides []service.BuiltInUpstreamRuleOverride
			if tc.disabled {
				enabled := false
				overrides = append(overrides, service.BuiltInUpstreamRuleOverride{ID: "model_unavailable", Enabled: &enabled})
			}
			_, err := settings.SetUpstreamRuleConfiguration(context.Background(), rules, &overrides)
			require.NoError(t, err)
			b, err := json.Marshal(map[string]any{"error": map[string]string{"message": tc.message, "type": tc.typ}})
			require.NoError(t, err)
			upstream := newAstraProCapturedUpstream(ruleRejection(404, string(b)), astra200())
			repo := &upstreamRuleCooldownRepo{}
			rate := service.NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			h := newOpenAIResponsesFailoverHandlerWithSettings(t, upstream, nil, rate, settings, func(accounts []service.Account) {
				for i := range accounts {
					accounts[i].Type = service.AccountTypeAPIKey
					accounts[i].Credentials = map[string]any{"api_key": "test-key", "same_account_retry_enabled": false, "pool_mode": tc.pool}
					accounts[i].Extra = map[string]any{"openai_passthrough": tc.pass, "openai_responses_supported": true}
					require.False(t, accounts[i].ShouldRetryOnSameAccount(404))
				}
			})
			c, rec := newAstraProFailoverContext(t, `{"model":"gpt-6.3-astra","stream":false,"input":"hello"}`)
			h.Responses(c)
			_, ids, _ := upstream.snapshot()
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.status == 200 {
				require.Equal(t, []int64{1, 2}, ids)
			} else {
				require.Equal(t, []int64{1}, ids)
			}
			if tc.cooldown {
				require.Equal(t, []string{"upstream_404_model_not_found"}, repo.reasons)
			} else {
				require.Empty(t, repo.reasons)
			}
			events := service.OpsAttemptEvents(c)
			if tc.decision == "" {
				for _, ev := range events {
					require.Nil(t, ev.Decision)
				}
				return
			}
			require.NotEmpty(t, events)
			d := events[0].Decision
			require.NotNil(t, d)
			require.Equal(t, "model_unavailable", d.RuleID)
			require.Equal(t, tc.decision, d.RuleDecision)
			require.NotEmpty(t, d.RuleName)
			if tc.custom != "" {
				require.Equal(t, "custom", d.RuleSource)
			} else {
				require.Equal(t, "built_in", d.RuleSource)
			}
		})
	}
}

func TestBuiltInUpstreamRetryBeforeSwitch(t *testing.T) {
	for _, tc := range []struct {
		name            string
		enabled, custom bool
		wantIDs         []int64
		status          int
		decisions       []string
	}{
		{"disabled", false, false, []int64{1, 1}, 429, []string{"same_account_retry", "disabled"}},
		{"enabled", true, false, []int64{1, 1, 2}, 200, []string{"same_account_retry", "switch"}},
		{"custom_return", true, true, []int64{1}, 429, []string{"return"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
			rules := []service.UpstreamErrorRule{}
			if tc.custom {
				rules = append(rules, service.UpstreamErrorRule{ID: "stop", Name: "custom", Enabled: true, Scope: "global", StatusCodes: []int{429}, Action: "return"})
			}
			_, err := settings.SetUpstreamRuleConfiguration(context.Background(), rules, &[]service.BuiltInUpstreamRuleOverride{{ID: "capacity_or_rate_limit", Enabled: &tc.enabled, MaxSwitches: 1}})
			require.NoError(t, err)
			const body = `{"error":{"message":"rate limited example-key"}}`
			upstream := newAstraProCapturedUpstream(ruleRejection(429, body), ruleRejection(429, body), astra200())
			h := newOpenAIResponsesFailoverHandlerWithSettings(t, upstream, nil, nil, settings, func(accounts []service.Account) {
				for i := range accounts {
					accounts[i].Type = service.AccountTypeAPIKey
					accounts[i].Credentials = map[string]any{"api_key": "example-key", "pool_mode": true, "same_account_retry_enabled": true, "pool_mode_retry_status_codes": []any{float64(429)}, "pool_mode_retry_count": float64(1)}
					accounts[i].Extra = map[string]any{"openai_responses_supported": true}
				}
			})
			c, rec := newAstraProFailoverContext(t, `{"model":"gpt-6-astra","stream":false,"input":"hello"}`)
			h.Responses(c)
			_, ids, _ := upstream.snapshot()
			require.Equal(t, tc.wantIDs, ids, rec.Body.String())
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "example-key")
			var decisions []string
			for _, ev := range service.OpsAttemptEvents(c) {
				if ev.Decision != nil {
					decisions = append(decisions, ev.Decision.RuleDecision)
				}
			}
			require.Equal(t, tc.decisions, decisions)
		})
	}
}

func TestBuiltInUpstreamCompatibleEndpoints(t *testing.T) {
	const chat = `{"model":"gpt-5.1","messages":[{"role":"user","content":"hello"}],"max_tokens":32}`
	for _, tc := range []struct {
		path, body            string
		fallback, passthrough bool
	}{
		{"/v1/responses", `{"model":"gpt-5.1","input":"hello"}`, true, false},
		{"/v1/responses", `{"model":"gpt-5.1","input":"hello"}`, false, true},
		{"/v1/chat/completions", chat, true, false},
		{"/v1/chat/completions", chat, false, false},
		{"/v1/messages", chat, false, false},
		{"/v1/images/generations", `{"model":"gpt-image-1","prompt":"draw a cat","size":"1024x1024"}`, false, false},
		{"/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello"}`, false, false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, custom := range []bool{false, true} {
				settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
				rules := []service.UpstreamErrorRule{}
				if custom {
					rules = append(rules, service.UpstreamErrorRule{ID: "group", Name: "Group 503", Enabled: true, Scope: "group", ScopeIDs: []int64{3132}, StatusCodes: []int{503}, Action: "return"})
				}
				enabled := false
				_, err := settings.SetUpstreamRuleConfiguration(context.Background(), rules, &[]service.BuiltInUpstreamRuleOverride{{ID: "upstream_5xx", Enabled: &enabled}})
				require.NoError(t, err)
				upstream := newAstraProCapturedUpstream(ruleRejection(503, `{"error":{"message":"unavailable example-key"}}`), astra200())
				h := newOpenAIResponsesFailoverHandlerWithSettings(t, upstream, nil, nil, settings, func(accounts []service.Account) {
					for i := range accounts {
						accounts[i].Type = service.AccountTypeAPIKey
						accounts[i].Credentials = map[string]any{"api_key": "example-key", "same_account_retry_enabled": false}
						accounts[i].Extra = map[string]any{"openai_responses_supported": !tc.fallback, "openai_passthrough": tc.passthrough}
					}
				})
				c, rec := newAstraProFailoverContext(t, tc.body)
				c.Request.URL.Path = tc.path
				key := c.MustGet("api_key").(*service.APIKey)
				key.Group.AllowMessagesDispatch, key.Group.AllowImageGeneration = true, true
				switch tc.path {
				case "/v1/messages":
					h.Messages(c)
					require.Equal(t, "error", gjson.GetBytes(rec.Body.Bytes(), "type").String())
				case "/v1/chat/completions":
					h.ChatCompletions(c)
				case "/v1/images/generations":
					h.Images(c)
				case "/v1/embeddings":
					h.Embeddings(c)
				default:
					h.Responses(c)
				}
				_, ids, _ := upstream.snapshot()
				require.Equal(t, []int64{1}, ids, rec.Body.String())
				require.NotContains(t, rec.Body.String(), "example-key")
				events := service.OpsAttemptEvents(c)
				require.NotEmpty(t, events)
				d := events[len(events)-1].Decision
				require.NotNil(t, d)
				if custom {
					require.Equal(t, 503, rec.Code, rec.Body.String())
					require.Equal(t, "custom", d.RuleSource)
					require.Equal(t, "return", d.RuleDecision)
				} else {
					require.Equal(t, 502, rec.Code, rec.Body.String())
					require.Equal(t, "built_in", d.RuleSource)
					require.Equal(t, "upstream_5xx", d.RuleID)
					require.Equal(t, "disabled", d.RuleDecision)
				}
			}
		})
	}
}

type ruleHealthRepo struct {
	service.AccountRepository
	auth, limited []int64
}

func (r *ruleHealthRepo) SetError(_ context.Context, id int64, _ string) error {
	r.auth = append(r.auth, id)
	return nil
}
func (r *ruleHealthRepo) SetRateLimited(_ context.Context, id int64, _ time.Time) error {
	r.limited = append(r.limited, id)
	return nil
}
func TestUpstreamErrorRuleAccountProcessing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"legacy", 400, `{"error":{"message":"organization has been disabled"}}`},
		{"credentials", 401, `{"error":{"message":"authentication failed"}}`},
		{"rate limit", 429, `{"error":{"type":"usage_limit_reached","message":"rate limited","resets_in_seconds":120}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
			_, err := settings.SetUpstreamErrorRules(context.Background(), []service.UpstreamErrorRule{{ID: "match", Name: "stop", Enabled: true, Scope: "global", Action: "return", StatusCodes: []int{400, 401, 429}}})
			require.NoError(t, err)
			upstream := newAstraProCapturedUpstream(ruleRejection(tc.status, tc.body), astra200())
			repo := &ruleHealthRepo{}
			rate := service.NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			h := newOpenAIResponsesFailoverHandlerWithSettings(t, upstream, nil, rate, settings, func(accounts []service.Account) {
				for i := range accounts {
					accounts[i].Type = service.AccountTypeAPIKey
					accounts[i].Credentials = map[string]any{"api_key": "example-key", "same_account_retry_enabled": true, "pool_mode_retry_status_codes": []any{float64(tc.status)}, "pool_mode_retry_count": float64(1)}
					accounts[i].Extra = map[string]any{"openai_responses_supported": true}
				}
			})
			c, rec := newAstraProFailoverContext(t, `{"model":"gpt-5.1","input":"hello"}`)
			h.Responses(c)
			_, ids, _ := upstream.snapshot()
			require.Equal(t, []int64{1}, ids)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.status == 401 {
				require.Equal(t, []int64{1}, repo.auth)
			} else {
				require.Empty(t, repo.auth)
			}
			if tc.status == 429 {
				require.Equal(t, []int64{1}, repo.limited)
			} else {
				require.Empty(t, repo.limited)
			}
		})
	}
}
