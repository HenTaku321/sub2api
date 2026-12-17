//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGetErrorLogByID_APIKeyPrefixAndUpstreamStatus(t *testing.T) {
	ctx := context.Background()
	_, _ = integrationDB.ExecContext(ctx, "TRUNCATE ops_error_logs RESTART IDENTITY CASCADE")
	repo := NewOpsRepository(integrationDB).(*opsRepository)

	var plainID int64
	err := integrationDB.QueryRowContext(ctx, `
		INSERT INTO ops_error_logs (
			error_phase, error_type, severity, status_code, created_at
		) VALUES (
			'upstream', 'upstream_error', 'error', 500, NOW()
		) RETURNING id`,
	).Scan(&plainID)
	require.NoError(t, err)

	plain, err := repo.GetErrorLogByID(ctx, plainID)
	require.NoError(t, err)
	require.Empty(t, plain.APIKeyPrefix)

	validID, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
		ErrorPhase:   "request",
		ErrorType:    "api_error",
		Severity:     "error",
		StatusCode:   402,
		CreatedAt:    time.Now(),
		APIKeyPrefix: "sk-valid",
	})
	require.NoError(t, err)

	valid, err := repo.GetErrorLogByID(ctx, validID)
	require.NoError(t, err)
	require.Equal(t, "sk-valid", valid.APIKeyPrefix)

	zero := 0
	credentialFailureID, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
		ErrorPhase:         "account_auth",
		ErrorType:          "upstream_error",
		Severity:           "error",
		StatusCode:         503,
		UpstreamStatusCode: &zero,
		CreatedAt:          time.Now(),
	})
	require.NoError(t, err)

	credentialFailure, err := repo.GetErrorLogByID(ctx, credentialFailureID)
	require.NoError(t, err)
	require.NotNil(t, credentialFailure.UpstreamStatusCode)
	require.Zero(t, *credentialFailure.UpstreamStatusCode)
}

func TestOpsRequestOutcomePagination(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	upstream := 429
	model := "ops-retry-outcome-test"
	now := time.Now()
	for i, row := range []struct {
		status  int
		outcome string
		kind    string
	}{
		{200, "recovered", "upstream_error"}, {200, "failed", "upstream_error"}, {200, "telemetry", "upstream_error"},
		{200, "", "upstream_error"}, {502, "", "upstream_error"}, {200, "", "cyber_policy"},
	} {
		id, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
			ErrorPhase: "upstream", ErrorType: row.kind, Severity: "P1", StatusCode: row.status, Outcome: row.outcome,
			Model: model, UpstreamStatusCode: &upstream, CreatedAt: now.Add(time.Duration(i) * time.Second),
		})
		require.NoError(t, err)
		detail, err := repo.GetErrorLogByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, 429, detail.StatusCode)
		require.Equal(t, row.status, detail.RecordedStatusCode)
		if row.outcome != "" {
			require.Equal(t, row.outcome, *detail.Outcome)
		} else if row.status == 200 && row.kind != "cyber_policy" {
			require.Nil(t, detail.Outcome)
		}
	}
	for outcome, total := range map[string]int{"": 2, "all": 5, "recovered": 1, "failed": 3} {
		seen := map[int64]bool{}
		for page := 1; page <= total; page++ {
			list, err := repo.ListErrorLogs(ctx, &service.OpsErrorLogFilter{Page: page, PageSize: 1, Outcome: outcome, View: "all", Model: model, StatusCodes: []int{429}})
			require.NoError(t, err)
			require.Equal(t, total, list.Total)
			require.Len(t, list.Errors, 1)
			item := list.Errors[0]
			require.False(t, seen[item.ID])
			seen[item.ID] = true
			if outcome == "recovered" || outcome == "failed" {
				require.Equal(t, outcome, *item.Outcome)
			}
		}
	}
}
