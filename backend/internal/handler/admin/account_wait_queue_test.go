package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAccountWaitQueueAdminClearAndList(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	svc := service.NewConcurrencyService(repository.NewConcurrencyCache(client, 15, 120))
	admin := newStubAdminService()
	admin.accounts[0].ID = 3
	h := &AccountHandler{adminService: admin, concurrencyService: svc}
	r := gin.New()
	r.GET("/accounts", h.List)
	r.POST("/accounts/:id/clear-wait-queue", h.ClearWaitQueue)
	request := func(method, path, etag string, status int) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("If-None-Match", etag)
		r.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		return rec
	}
	w, err := svc.BeginAccountWait(context.Background(), 3, 1)
	require.NoError(t, err)
	require.NotNil(t, w)
	defer w.Close()
	request(http.MethodPost, "/accounts/0/clear-wait-queue", "", http.StatusBadRequest)
	var etag string
	for _, url := range []string{"/accounts", "/accounts?lite=1"} {
		before := request(http.MethodGet, url, "", http.StatusOK)
		require.Equal(t, "1", gjson.Get(before.Body.String(), "data.items.0.waiting_count").Raw)
		etag = before.Header().Get("ETag")
		require.NotEmpty(t, etag)
	}
	for _, want := range []string{"1", "0"} {
		result := request(http.MethodPost, "/accounts/3/clear-wait-queue", "", http.StatusOK)
		require.Equal(t, want, gjson.Get(result.Body.String(), "data.cleared").Raw)
	}
	after := request(http.MethodGet, "/accounts?lite=1", etag, http.StatusOK)
	require.NotEqual(t, etag, after.Header().Get("ETag"))
	require.Equal(t, "0", gjson.Get(after.Body.String(), "data.items.0.waiting_count").Raw)
	_, err = w.TryAcquire(context.Background(), 1)
	require.ErrorIs(t, err, service.ErrAccountWaitQueueCleared)
	h.concurrencyService = nil
	request(http.MethodPost, "/accounts/3/clear-wait-queue", "", http.StatusServiceUnavailable)
}
