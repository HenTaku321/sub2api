//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestOpenAIResponsesPriorityFailback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := repository.NewGatewayCache(client)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, cfg)
	defaults, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settings.UpdateSettings(ctx, defaults)) })
	enabled := *defaults
	enabled.OpenAIPriorityFailbackEnabled = true
	require.NoError(t, settings.UpdateSettings(ctx, &enabled))
	limits := service.NewRateLimitService(nil, nil, cfg, nil, nil)
	limits.SetSettingService(settings)
	reject := func() *http.Response {
		return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":{"message":"model rejects images larger than 1048576 bytes (got 2170364 bytes)","type":"invalid_request_error","code":"image_too_large"}}`))}
	}
	upstream := newAstraProCapturedUpstream(reject(), astra200(), astra200(), reject(), astra200(), astra200(), astra200(), astra200())
	h := newOpenAIResponsesFailoverHandlerWithCache(t, upstream, cache, limits, func(accounts []service.Account) {
		for i := range accounts {
			accounts[i].Type = service.AccountTypeAPIKey
			accounts[i].Credentials = map[string]any{"api_key": "test-key", "pool_mode": true}
			accounts[i].Extra = map[string]any{"openai_responses_supported": true}
			accounts[i].GroupIDs = []int64{3132}
		}
	})
	request := func(after time.Duration, wantBound int64) {
		t.Helper()
		mr.FastForward(after)
		c, rec := newAstraProFailoverContext(t, `{"model":"gpt-6-astra","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AA=="}]}]}`)
		c.Request.Header.Set("session_id", "continuous-session")
		h.Responses(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		id, err := cache.GetSessionAccountID(ctx, 3132, "openai:"+service.DeriveSessionHashFromSeed("continuous-session"))
		require.NoError(t, err)
		require.Equal(t, wantBound, id)
	}
	request(0, 2) // 首次超限，转到备用账号。
	request(4*time.Minute, 2)
	request(time.Minute, 2) // 仍超限，重走换号路径。
	request(4*time.Minute, 2)
	request(time.Minute, 1) // 相同请求现在能成功，才切回主账号。
	request(time.Minute, 1)
	_, ids, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 2, 2, 1, 2, 2, 1, 1}, ids)
}
