package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSettingHandlerPriorityFailback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &settingHandlerRepoStub{values: map[string]string{}}
	h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), nil, nil, nil, nil, nil, nil)
	request := func(body string, status int) gjson.Result {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		if body == "" {
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
			h.GetSettings(c)
		} else {
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			h.UpdateSettings(c)
		}
		require.Equal(t, status, rec.Code, rec.Body.String())
		return gjson.GetBytes(rec.Body.Bytes(), "data")
	}
	check := func(body string, enabled bool, minutes int64) {
		t.Helper()
		data := request(body, http.StatusOK)
		require.True(t, data.Get(service.SettingKeyOpenAIPriorityFailbackEnabled).Exists())
		require.Equal(t, enabled, data.Get(service.SettingKeyOpenAIPriorityFailbackEnabled).Bool())
		require.Equal(t, minutes, data.Get(service.SettingKeyOpenAIPriorityFailbackCooldownMinutes).Int())
	}
	check("", false, 5)
	check(`{"openai_priority_failback_enabled":true,"openai_priority_failback_cooldown_minutes":1}`, true, 1)
	check("{}", true, 1)
	check(`{"openai_priority_failback_cooldown_minutes":1440}`, true, 1440)
	for _, invalid := range []string{"0", "-1", "1441", "2.5"} {
		request(`{"openai_priority_failback_cooldown_minutes":`+invalid+"}", http.StatusBadRequest)
	}
	check("", true, 1440)
	check(`{"openai_priority_failback_enabled":false}`, false, 1440)
	check("", false, 1440)
	changed := diffSettings(&service.SystemSettings{}, &service.SystemSettings{OpenAIPriorityFailbackEnabled: true, OpenAIPriorityFailbackCooldownMinutes: 1}, nil, nil, UpdateSettingsRequest{})
	require.Contains(t, changed, service.SettingKeyOpenAIPriorityFailbackEnabled)
	require.Contains(t, changed, service.SettingKeyOpenAIPriorityFailbackCooldownMinutes)
}
