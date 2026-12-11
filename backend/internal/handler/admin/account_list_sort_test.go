package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type capacitySortAdminService struct {
	*stubAdminService
	ids     []int64
	fetched []int64
	filters []any
	listErr error
}

func (s *capacitySortAdminService) ListAccountIDsWithFilters(_ context.Context, platform, accountType, status, search string, groupID int64, privacyMode string) ([]int64, error) {
	s.filters = []any{platform, accountType, status, search, groupID, privacyMode}
	return slices.Clone(s.ids), s.listErr
}

func (s *capacitySortAdminService) GetAccountsByIDs(_ context.Context, ids []int64) ([]*service.Account, error) {
	s.fetched = slices.Clone(ids)
	accounts := make([]*service.Account, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		for index := range s.accounts {
			if s.accounts[index].ID == ids[i] {
				accounts = append(accounts, &s.accounts[index])
			}
		}
	}
	return accounts, nil
}

type capacitySortConcurrencyCache struct {
	service.ConcurrencyCache
	counts    map[int64]int
	requested []int64
	calls     int
	err       error
}

func (c *capacitySortConcurrencyCache) GetAccountConcurrencyBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	c.requested = slices.Clone(ids)
	c.calls++
	return c.counts, c.err
}

func setupCapacitySortRouter(t *testing.T) (*gin.Engine, *capacitySortAdminService, *capacitySortConcurrencyCache) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	admin := &capacitySortAdminService{stubAdminService: newStubAdminService(), ids: []int64{11, 12, 13, 14}}
	admin.accounts = []service.Account{
		{ID: 11, Name: "large-limit", Platform: "openai", Type: "apikey", Concurrency: 100, Status: "active"},
		{ID: 12, Name: "most-active", Platform: "openai", Type: "apikey", Concurrency: 20, Status: "active"},
		{ID: 13, Name: "small-limit", Platform: "openai", Type: "apikey", Concurrency: 2, Status: "active"},
		{ID: 14, Name: "idle", Platform: "openai", Type: "apikey", Concurrency: 1000, Status: "active"},
	}
	cache := &capacitySortConcurrencyCache{counts: map[int64]int{11: 2, 12: 9, 13: 2}}
	handler := NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, service.NewConcurrencyService(cache), nil, nil, nil, nil)
	router := gin.New()
	router.GET("/accounts", handler.List)
	router.GET("/rates", handler.GetUpstreamBillingRates)
	return router, admin, cache
}

func TestAccountCapacitySortBeforePaginationAndUsesDisplayedCounts(t *testing.T) {
	for _, tc := range []struct {
		order string
		page  int
		want  []int64
	}{
		{"asc", 1, []int64{14, 11}}, {"asc", 2, []int64{13, 12}},
		{"desc", 1, []int64{12, 13}}, {"desc", 2, []int64{11, 14}},
	} {
		t.Run(fmt.Sprintf("%s/page%d", tc.order, tc.page), func(t *testing.T) {
			router, admin, cache := setupCapacitySortRouter(t)
			rec := httptest.NewRecorder()
			url := fmt.Sprintf("/accounts?sort_by=capacity&sort_order=%s&page=%d&page_size=2&lite=1&platform=openai&type=apikey&status=active&search=needle&group=7&privacy_mode=training_off", tc.order, tc.page)
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var payload struct {
				Data struct {
					Items []struct {
						ID      int64 `json:"id"`
						Current int   `json:"current_concurrency"`
					} `json:"items"`
					Total int `json:"total"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			require.Equal(t, 4, payload.Data.Total)
			ids := make([]int64, 0, len(payload.Data.Items))
			for _, item := range payload.Data.Items {
				ids = append(ids, item.ID)
				require.Equal(t, cache.counts[item.ID], item.Current)
			}
			require.Equal(t, tc.want, ids)
			require.Equal(t, tc.want, admin.fetched, "hydrate only the requested page")
			require.Equal(t, []int64{11, 12, 13, 14}, cache.requested, "sort the complete filtered set")
			require.Equal(t, 1, cache.calls, "reuse the sorted snapshot in the response")
			require.Equal(t, []any{"openai", "apikey", "active", "needle", int64(7), "training_off"}, admin.filters)
			require.Zero(t, admin.lastListAccounts.calls, "do not paginate by a database field before sorting capacity")
		})
	}
}

func TestAccountCapacitySortRefreshETagAndBillingOrder(t *testing.T) {
	router, _, cache := setupCapacitySortRouter(t)
	url := "/accounts?sort_by=capacity&sort_order=desc&page_size=2&lite=1"
	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodGet, url, nil))
	require.Equal(t, http.StatusOK, first.Code)
	etag := first.Header().Get("ETag")
	require.NotEmpty(t, etag)

	unchanged := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("If-None-Match", etag)
	router.ServeHTTP(unchanged, req)
	require.Equal(t, http.StatusNotModified, unchanged.Code)

	cache.counts[11] = 10
	updated := httptest.NewRecorder()
	router.ServeHTTP(updated, req)
	require.Equal(t, http.StatusOK, updated.Code)
	require.NotEqual(t, etag, updated.Header().Get("ETag"))
	var payload struct {
		Data struct {
			Items []struct {
				ID int64 `json:"id"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &payload))
	require.EqualValues(t, 11, payload.Data.Items[0].ID)
	require.EqualValues(t, 12, payload.Data.Items[1].ID)

	rates := httptest.NewRecorder()
	router.ServeHTTP(rates, httptest.NewRequest(http.MethodGet, "/rates?sort_by=capacity&sort_order=desc&page_size=2", nil))
	require.Equal(t, http.StatusOK, rates.Code, rates.Body.String())
	var billing struct {
		Data upstreamBillingRatesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rates.Body.Bytes(), &billing))
	require.Len(t, billing.Data.Items, 2)
	require.EqualValues(t, 11, billing.Data.Items[0].AccountID)
	require.EqualValues(t, 12, billing.Data.Items[1].AccountID)
}

func TestAccountCapacitySortDoesNotInventCountsOnFailure(t *testing.T) {
	router, admin, cache := setupCapacitySortRouter(t)
	cache.err = errors.New("redis unavailable")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/accounts?sort_by=capacity", nil))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.Empty(t, admin.fetched)
}

func TestAccountCapacitySortEmptyPageSkipsRedisAndHydration(t *testing.T) {
	for _, ids := range [][]int64{nil, {11, 12, 13, 14}} {
		router, admin, cache := setupCapacitySortRouter(t)
		admin.ids = ids
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/accounts?sort_by=capacity&page=10&page_size=2", nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Zero(t, cache.calls)
		require.Empty(t, admin.fetched)
	}
}

func TestAccountTrafficSortUsesRepositoryPagination(t *testing.T) {
	router, admin := setupAccountListRouter()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts?sort_by=traffic&sort_order=desc", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "traffic", admin.lastListAccounts.sortBy)
	require.Equal(t, "desc", admin.lastListAccounts.sortOrder)
}
