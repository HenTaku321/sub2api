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
	failure := &service.UpstreamFailoverError{StatusCode: 400, UpstreamRule: &service.UpstreamErrorRuleMatch{ID: "one", MaxSwitches: 1}}
	require.True(t, b.allow(zap.NewNop(), 1, failure, 0, 3))
	require.False(t, b.allow(zap.NewNop(), 2, failure, 1, 3))
	failure.UpstreamRule = &service.UpstreamErrorRuleMatch{ID: "two", MaxSwitches: 0}
	require.True(t, b.allow(zap.NewNop(), 2, failure, 1, 3))
	require.True(t, b.allow(zap.NewNop(), 3, failure, 2, 3))
	require.False(t, b.allow(zap.NewNop(), 4, failure, 3, 3))
}
