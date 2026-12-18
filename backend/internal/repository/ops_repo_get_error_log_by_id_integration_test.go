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

func TestOpsLiveAttemptHistory(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	raw := `[{"account_id":861,"message":"first warning","upstream_status_code":403,"detail":"private"},{"account_id":862,"message":"limit","upstream_status_code":429}]`
	trace := "ee3c23c6-31e5-4816-8c87-6d2a7c72bdb7"
	_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{RequestID: trace, AttemptTraceID: trace, ErrorPhase: "upstream", ErrorType: "upstream_error", Severity: "P1", Outcome: "recovered", StatusCode: 200, CreatedAt: time.Now(), UpstreamErrorsJSON: &raw})
	require.NoError(t, err)
	id := int64(861)
	filter := &service.OpsErrorLogFilter{Outcome: "all", IncludeAttempts: true, RequestID: trace, AccountID: &id, StatusCodes: []int{403}, Query: "first warning"}
	list, err := repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Len(t, list.Errors, 1)
	row := list.Errors[0]
	require.Equal(t, trace, row.AttemptTraceID)
	require.Len(t, row.Attempts, 2)
	require.Empty(t, row.Attempts[0].Detail)
	filter.StatusCodes = []int{429}
	list, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, list.Errors)
}
