//go:build unit

package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type upstreamErrorRuleRepo struct {
	service.SettingRepository
	value string
}

func (r *upstreamErrorRuleRepo) GetValue(_ context.Context, _ string) (string, error) {
	if r.value == "" {
		return "", service.ErrSettingNotFound
	}
	return r.value, nil
}
func (r *upstreamErrorRuleRepo) Set(_ context.Context, _, value string) error {
	r.value = value
	return nil
}

func TestUpstreamErrorRulesAdmin(t *testing.T) {
	repo := &upstreamErrorRuleRepo{}
	h := &SettingHandler{settingService: service.NewSettingService(repo, nil)}
	request := func(method, body string, fn gin.HandlerFunc, want int) gjson.Result {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, "/", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		fn(c)
		require.Equal(t, want, rec.Code, rec.Body.String())
		return gjson.GetBytes(rec.Body.Bytes(), "data")
	}
	data := request("GET", "", h.GetUpstreamErrorRules, 200)
	require.Equal(t, "switch", data.Get("rules.0.action").String())
	require.Len(t, data.Get("built_in_rules").Array(), 7)
	for _, rule := range data.Get("built_in_rules").Array() {
		require.True(t, rule.Get("enabled").Bool())
		require.Zero(t, rule.Get("max_switches").Int())
	}
	data = request("POST", `{"rules":[{"id":"g","scope":"group","scope_ids":[5],"enabled":true,"name":"G","action":"return"}],"group_id":5,"status":400,"body":"plain text"}`, h.TestUpstreamErrorRules, 200)
	require.Equal(t, "return", data.Get("match.action").String())
	require.Empty(t, repo.value)
	request("PUT", `{"rules":null}`, h.UpdateUpstreamErrorRules, 400)
	request("PUT", `{"rules":[{"id":"1","name":"bad","scope":"global","action":"switch","pattern":"["}]}`, h.UpdateUpstreamErrorRules, 400)
	require.Empty(t, repo.value)
	request("PUT", `{"rules":[]}`, h.UpdateUpstreamErrorRules, 200)
	require.Equal(t, "[]", repo.value)
	data = request("GET", "", h.GetUpstreamErrorRules, 200)
	require.Equal(t, "[]", data.Get("rules").Raw)

	for _, builtIn := range []string{
		`[{"id":"unknown","enabled":true}]`,
		`[{"id":"model_unavailable"}]`,
		`[{"id":"model_unavailable","enabled":true},{"id":"model_unavailable","enabled":false}]`,
		`[{"id":"model_unavailable","enabled":true,"max_switches":-1}]`,
		`[{"id":"upstream_5xx","enabled":true,"max_switches":101}]`,
	} {
		request("PUT", `{"rules":[],"built_in_rules":`+builtIn+`}`, h.UpdateUpstreamErrorRules, 400)
	}
	for _, codes := range []string{"[]", "[399]", "[400,600]", "[400.5]"} {
		request("PUT", `{"rules":[{"id":"1","name":"invalid","scope":"global","action":"switch","status_codes":`+codes+`}]}`, h.UpdateUpstreamErrorRules, 400)
	}
	request("POST", `{"rules":[],"status":200}`, h.TestUpstreamErrorRules, 400)
	request("POST", `{"rules":[],"path":"websocket","status":500}`, h.TestUpstreamErrorRules, 400)
	require.Equal(t, "[]", repo.value)

	const update = `{"rules":[],"built_in_rules":[{"id":"model_unavailable","enabled":false,"max_switches":2},{"id":"upstream_5xx","enabled":true}]}`
	const preview = `{"rules":[],"path":"responses","status":404,"body":"{\"error\":{\"type\":\"model_not_found\"}}"`
	data = request("POST", preview+`,"built_in_rules":[{"id":"model_unavailable","enabled":false}]}`, h.TestUpstreamErrorRules, 200)
	require.Equal(t, "built_in", data.Get("match.source").String())
	require.Equal(t, "return", data.Get("match.action").String())
	require.True(t, data.Get("requires_account_state").Bool())
	require.Equal(t, "[]", repo.value)
	request("PUT", update, h.UpdateUpstreamErrorRules, 200)
	require.Len(t, gjson.Get(repo.value, "built_in_rules").Array(), 1)
	// A legacy client can still update custom rules without resetting the overrides.
	data = request("PUT", `{"rules":[{"id":"1","name":"one","scope":"global","action":"switch","status_codes":[599,404,400,404]}]}`, h.UpdateUpstreamErrorRules, 200)
	require.Equal(t, "[400,404,599]", data.Get("rules.0.status_codes").Raw)
	data = request("POST", preview+"}", h.TestUpstreamErrorRules, 200)
	require.Equal(t, "return", data.Get("match.action").String())
	require.EqualValues(t, 2, data.Get("match.max_switches").Int())
	request("PUT", `{"rules":[],"built_in_rules":[]}`, h.UpdateUpstreamErrorRules, 200)
	require.Equal(t, "[]", repo.value)
	data = request("POST", preview+"}", h.TestUpstreamErrorRules, 200)
	require.Equal(t, "switch", data.Get("match.action").String())
}
