//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

func TestUpstreamErrorRuleResponses(t *testing.T) {
	rejection := func(message string) *http.Response {
		return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(message))}
	}
	for _, tc := range []struct {
		name                    string
		passthrough, stop, both bool
	}{
		{"native", false, false, false}, {"passthrough", true, false, false}, {"return", false, true, false}, {"exhausted", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
			rules, err := settings.GetUpstreamErrorRules(context.Background())
			require.NoError(t, err)
			if tc.stop {
				rules[0].Action = "return"
				_, err = settings.SetUpstreamErrorRules(context.Background(), rules)
				require.NoError(t, err)
			}
			second := astra200()
			if tc.both {
				second = rejection(`{"error":{"message":"100 model turns, second example-key","code":"turn_limit"}}`)
			}
			upstream := newAstraProCapturedUpstream(rejection("当前会话模型已回复 100 轮，达到上限。"), second)
			h := newOpenAIResponsesFailoverHandlerWithSettings(t, upstream, nil, nil, settings, func(accounts []service.Account) {
				for i := range accounts {
					accounts[i].Type = service.AccountTypeAPIKey
					accounts[i].Credentials = map[string]any{"api_key": "example-key", "pool_mode": true, "pool_mode_retry_status_codes": []any{float64(400)}, "pool_mode_retry_count": float64(2), "same_account_retry_enabled": true}
					accounts[i].Extra = map[string]any{"openai_passthrough": tc.passthrough, "openai_responses_supported": true}
				}
			})
			c, rec := newAstraProFailoverContext(t, `{"model":"gpt-6-astra","stream":false,"input":"hello"}`)
			h.Responses(c)
			_, ids, _ := upstream.snapshot()
			if tc.stop {
				require.Equal(t, []int64{1}, ids)
				require.Equal(t, 400, rec.Code)
				require.Contains(t, rec.Body.String(), "100 轮")
				return
			}
			require.Equal(t, []int64{1, 2}, ids, rec.Body.String())
			if tc.both {
				require.Equal(t, 400, rec.Code)
				require.Contains(t, rec.Body.String(), "second")
				require.NotContains(t, rec.Body.String(), "example-key")
				require.Equal(t, "turn_limit", gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
			} else {
				require.Equal(t, 200, rec.Code)
			}
		})
	}
}

func TestUpstreamErrorRuleBudgets(t *testing.T) {
	var b upstreamRuleBudget
	failure := &service.UpstreamFailoverError{StatusCode: 429, UpstreamRule: &service.UpstreamErrorRuleMatch{Source: "built_in", ID: "one", Action: "return", MaxSwitches: 1}}
	decide := func(total int, guard func() string) string {
		return b.decide(zap.NewNop(), int64(total+1), failure, total, 3, guard)
	}
	unexpectedGuard := func() string { t.Fatal("guard invoked for a blocked switch"); return "" }
	require.Equal(t, "disabled", decide(0, unexpectedGuard))
	failure.UpstreamRule.Action = "switch"
	require.Equal(t, "oauth_limit", decide(0, func() string { return "oauth_limit" }))
	require.Equal(t, "switch", decide(0, nil))
	require.Equal(t, "rule_limit", decide(1, unexpectedGuard))
	failure.UpstreamRule = &service.UpstreamErrorRuleMatch{Source: "custom", ID: "one", Action: "switch", MaxSwitches: 1}
	require.Equal(t, "switch", decide(1, nil))
	require.Equal(t, "rule_limit", decide(2, unexpectedGuard))
	failure.UpstreamRule = &service.UpstreamErrorRuleMatch{Source: "custom", ID: "two", Action: "switch"}
	require.Equal(t, "switch", decide(2, nil))
	require.Equal(t, "gateway_limit", decide(3, unexpectedGuard))
}

func TestUpstreamErrorRuleCompatibleEndpoints(t *testing.T) {
	const text = `{"model":"gpt-5.1","messages":[{"role":"user","content":"hello"}],"max_tokens":32}`
	const image = `{"model":"gpt-image-1","prompt":"draw a cat","size":"1024x1024"}`
	for _, tc := range []struct {
		path, body       string
		raw, oauth, stop bool
	}{
		{"/v1/chat/completions", text, false, false, false},
		{"/v1/chat/completions", text, true, false, true},
		{"/v1/messages", text, false, false, false},
		{"/v1/messages", text, true, false, true},
		{"/v1/images/generations", image, false, true, false},
		{"/v1/images/generations", image, false, false, true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, nil)
			rule := service.UpstreamErrorRule{ID: "group", Name: "Group limit", Enabled: true, Scope: "group", ScopeIDs: []int64{3132}, ErrorCode: "conversation_limit", Action: "switch"}
			if tc.stop {
				rule.Action = "return"
			}
			_, err := settings.SetUpstreamErrorRules(context.Background(), []service.UpstreamErrorRule{rule})
			require.NoError(t, err)
			reject := func(message string) *http.Response {
				return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"` + message + `","code":"conversation_limit"}}`))}
			}
			upstream := newAstraProCapturedUpstream(reject("first"), reject("second"))
			h := newOpenAIResponsesFailoverHandlerWithSettings(t, upstream, nil, nil, settings, func(accounts []service.Account) {
				for i := range accounts {
					if !tc.oauth {
						accounts[i].Type = service.AccountTypeAPIKey
						accounts[i].Credentials = map[string]any{"api_key": "example-key"}
					}
					accounts[i].Extra = map[string]any{"openai_responses_supported": !tc.raw}
				}
			})
			c, rec := newAstraProFailoverContext(t, tc.body)
			c.Request.URL.Path = tc.path
			key := c.MustGet("api_key").(*service.APIKey)
			key.Group.AllowMessagesDispatch = true
			key.Group.AllowImageGeneration = true
			switch tc.path {
			case "/v1/messages":
				h.Messages(c)
			case "/v1/chat/completions":
				h.ChatCompletions(c)
			default:
				h.Images(c)
			}
			_, ids, _ := upstream.snapshot()
			expectedIDs := []int64{1, 2}
			message := "second"
			if tc.stop {
				expectedIDs = []int64{1}
				message = "first"
			}
			require.Equal(t, expectedIDs, ids, rec.Body.String())
			require.Equal(t, 400, rec.Code, rec.Body.String())
			require.Equal(t, message, gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
			if tc.path == "/v1/messages" {
				require.Equal(t, "error", gjson.GetBytes(rec.Body.Bytes(), "type").String())
			}
		})
	}
}
