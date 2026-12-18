//go:build unit

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type repriceRouteRepo struct {
	service.UsageRepriceRepository
	previews int
}

func (r *repriceRouteRepo) Preview(_ context.Context, f service.RepriceFilter, actor int64, summary bool) (*service.RepriceTask, error) {
	r.previews++
	return &service.RepriceTask{ActorID: actor, Filters: f}, nil
}

func TestRepriceRoutesRequireAdminSessionAndStepUp(t *testing.T) {
	repo := &repriceRouteRepo{}
	h := ProvideUsageHandler(nil, nil, nil, nil, &service.UsageRepriceService{UsageRepriceRepository: repo})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		c.Set("auth_method", c.GetHeader("Test-Auth"))
		c.Next()
	})
	h.RegisterReprice(router.Group("/usage/reprice"), func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) })
	request := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/usage/reprice/"+path, strings.NewReader(`{"group_id":7}`))
		req.Header.Set("Test-Auth", method)
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, http.StatusForbidden, request("admin_api_key", "preview").Code)
	require.Zero(t, repo.previews)
	require.Equal(t, http.StatusOK, request("jwt", "summary").Code)
	preview := request("jwt", "preview")
	require.Equal(t, http.StatusOK, preview.Code)
	require.Contains(t, preview.Body.String(), `"actor_id":42`)
	require.Equal(t, 2, repo.previews)
	require.Equal(t, http.StatusUnauthorized, request("jwt", "tasks").Code)
	require.Equal(t, http.StatusUnauthorized, request("jwt", "tasks/7/cancel").Code)
}
