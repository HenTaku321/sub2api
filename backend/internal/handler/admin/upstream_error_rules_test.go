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
}
