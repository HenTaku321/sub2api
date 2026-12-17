package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type opsOutcomeTestRepo struct {
	service.OpsRepository
	filter *service.OpsErrorLogFilter
}

func (r *opsOutcomeTestRepo) ListErrorLogs(_ context.Context, f *service.OpsErrorLogFilter) (*service.OpsErrorLogList, error) {
	r.filter = f
	return &service.OpsErrorLogList{Page: f.Page, PageSize: f.PageSize}, nil
}

func TestOpsRequestOutcomeAdminFilter(t *testing.T) {
	repo := &opsOutcomeTestRepo{}
	h := NewOpsHandler(service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	for _, outcome := range []string{"", "all", "recovered", "failed", "telemetry", "invalid"} {
		t.Run("outcome="+outcome, func(t *testing.T) {
			repo.filter = nil
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops/errors?view=all&outcome="+outcome, nil)
			h.GetErrorLogs(c)
			if outcome == "telemetry" || outcome == "invalid" {
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Nil(t, repo.filter)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code)
			require.NotNil(t, repo.filter)
			require.Equal(t, outcome, repo.filter.Outcome)
		})
	}
}
