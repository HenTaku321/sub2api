package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Exercise the real INSERT, both CTE batch shapes and the real row scanner.
// This table deliberately starts without traffic columns, as an upgrade does.
func TestUsageTrafficPostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("TRAFFIC_TEST_DSN")
	if dsn == "" {
		t.Skip("set TRAFFIC_TEST_DSN to an isolated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	schema := "usage_traffic_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer db.Exec("DROP SCHEMA " + schema + " CASCADE")
	scoped, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer scoped.Close()
	columns := strings.Split(usageLogSelectColumns, ", ")
	defs := []string{"id BIGSERIAL PRIMARY KEY"}
	for i, col := range columns[1 : len(columns)-4] {
		defs = append(defs, col+" "+usageLogInsertArgTypes[i])
	}
	defs = append(defs, "UNIQUE(request_id,api_key_id)")
	_, err = scoped.Exec("CREATE TABLE usage_logs(" + strings.Join(defs, ",") + ")")
	require.NoError(t, err)
	historicalLog := prepareUsageLogInsert(&service.UsageLog{
		UserID: 1, APIKeyID: 2, AccountID: 3, RequestID: "historical", Model: "test",
	})
	baseArgs := historicalLog.args[:len(historicalLog.args)-4]
	placeholders := make([]string, len(baseArgs))
	for i := range placeholders {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}
	_, err = scoped.Exec("INSERT INTO usage_logs("+strings.Join(columns[1:len(columns)-4], ",")+") VALUES("+strings.Join(placeholders, ",")+")", baseArgs...)
	require.NoError(t, err)
	var originalFile int64
	require.NoError(t, scoped.QueryRow("SELECT pg_relation_filenode('usage_logs')").Scan(&originalFile))
	migration, err := migrations.FS.ReadFile("254_usage_log_traffic.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = scoped.Exec(string(migration))
		require.NoError(t, err)
	}
	var migratedFile int64
	require.NoError(t, scoped.QueryRow("SELECT pg_relation_filenode('usage_logs')").Scan(&migratedFile))
	require.Equal(t, originalFile, migratedFile, "adding nullable counters must not rewrite the existing table")
	var historical sql.NullInt64
	require.NoError(t, scoped.QueryRow("SELECT client_received_bytes FROM usage_logs WHERE request_id='historical'").Scan(&historical))
	require.False(t, historical.Valid)
	ctx := context.Background()
	repo := &usageLogRepository{sql: scoped}
	zero, received, sent := int64(0), int64(12345678901), int64(321)
	newLog := func(id string) *service.UsageLog {
		return &service.UsageLog{UserID: 1, APIKeyID: 2, AccountID: 3, RequestID: id, Model: "test", CreatedAt: time.Now().UTC(), ClientReceivedBytes: &zero, ClientSentBytes: &sent, UpstreamReceivedBytes: &received, UpstreamSentBytes: &sent}
	}
	single := newLog("single")
	inserted, err := repo.Create(ctx, single)
	require.NoError(t, err)
	require.True(t, inserted)
	logs := []*service.UsageLog{newLog("batch-a"), newLog("batch-b")}
	keys := make([]string, 0, len(logs))
	prepared := map[string]usageLogInsertPrepared{}
	for _, log := range logs {
		key := usageLogBatchKey(log.RequestID, log.APIKeyID)
		keys = append(keys, key)
		prepared[key] = prepareUsageLogInsert(log)
	}
	_, _, _, err = repo.batchInsertUsageLogs(scoped, keys, prepared)
	require.NoError(t, err)
	_, _, _, err = repo.batchInsertUsageLogs(scoped, keys, prepared)
	require.NoError(t, err, "retry must be idempotent")
	query, args := buildUsageLogBestEffortInsertQuery([]usageLogInsertPrepared{prepareUsageLogInsert(newLog("best-effort-a")), prepareUsageLogInsert(newLog("best-effort-b"))})
	_, err = scoped.Exec(query, args...)
	require.NoError(t, err)
	require.NoError(t, execUsageLogInsertNoResult(ctx, scoped, prepareUsageLogInsert(newLog("fallback"))))
	rows, err := scoped.Query("SELECT " + usageLogSelectColumns + " FROM usage_logs")
	require.NoError(t, err)
	count := 0
	for rows.Next() {
		log, err := scanUsageLog(rows)
		require.NoError(t, err)
		if log.RequestID == "historical" {
			require.Nil(t, log.ClientReceivedBytes)
			require.Nil(t, log.ClientSentBytes)
			require.Nil(t, log.UpstreamReceivedBytes)
			require.Nil(t, log.UpstreamSentBytes)
			continue
		}
		require.Equal(t, &zero, log.ClientReceivedBytes)
		require.Equal(t, &sent, log.ClientSentBytes)
		require.Equal(t, &received, log.UpstreamReceivedBytes)
		require.Equal(t, &sent, log.UpstreamSentBytes)
		count++
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.Equal(t, 6, count)
	var indexes int
	require.NoError(t, scoped.QueryRow("SELECT count(*) FROM pg_indexes WHERE schemaname=$1", schema).Scan(&indexes))
	require.Equal(t, 2, indexes, "traffic columns must not add indexes")
	// Exercise usage-card aggregates with old, measured and other-user rows.
	_, err = scoped.Exec(`UPDATE usage_logs SET created_at=NOW()-INTERVAL '2 days' WHERE request_id='historical';
 UPDATE usage_logs SET input_tokens=100,output_tokens=50,cache_read_tokens=99999 WHERE request_id<>'historical';
 CREATE TABLE api_keys(id BIGINT,user_id BIGINT,status TEXT,deleted_at TIMESTAMPTZ);
 CREATE TABLE accounts(id BIGINT,platform TEXT);
 CREATE TABLE groups(id BIGINT,platform TEXT);
 INSERT INTO accounts VALUES(3,'openai');`)
	require.NoError(t, err)
	other := newLog("other-user")
	other.UserID = 9
	other.APIKeyID = 9
	_, err = repo.Create(ctx, other)
	require.NoError(t, err)
	now := time.Now()
	start, end := now.Add(-time.Hour), now.Add(time.Hour)
	stats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{UserID: 1, StartTime: &start, EndTime: &end})
	require.NoError(t, err)
	require.EqualValues(t, 6, stats.TotalRequests)
	require.EqualValues(t, 1, stats.Rpm)
	require.EqualValues(t, 180, stats.Tpm, "TPM must exclude cache tokens")
	require.EqualValues(t, 0, *stats.ClientReceivedBytes)
	require.EqualValues(t, 6*sent, *stats.ClientSentBytes)
	require.EqualValues(t, 6*received, *stats.UpstreamReceivedBytes)
	require.EqualValues(t, 6*sent, *stats.UpstreamSentBytes)
	start, end = now.Add(-72*time.Hour), now.Add(-24*time.Hour)
	historicalStats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{UserID: 1, StartTime: &start, EndTime: &end})
	require.NoError(t, err)
	require.EqualValues(t, 1, historicalStats.TotalRequests)
	require.Nil(t, historicalStats.ClientReceivedBytes)
	require.EqualValues(t, 1, historicalStats.Rpm, "date selection must not change the live window")
	require.EqualValues(t, 180, historicalStats.Tpm)
	emptyStats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{UserID: 1, Model: "no-match"})
	require.NoError(t, err)
	require.Zero(t, emptyStats.TotalRequests)
	require.Zero(t, emptyStats.Rpm)
	require.Zero(t, emptyStats.Tpm)
	require.NotNil(t, emptyStats.ClientReceivedBytes)
	require.Zero(t, *emptyStats.ClientReceivedBytes)
	dashboard, err := repo.GetUserDashboardStats(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, stats.UsageTraffic, dashboard.TodayTraffic, "user dashboard excludes other users' bytes")
	keyDashboard, err := repo.GetAPIKeyDashboardStats(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, stats.UsageTraffic, keyDashboard.TodayTraffic)

	// Older measured rows contribute to all-time dashboards, but usage cards
	// must still use their requested period and retain user/API-key isolation.
	older := newLog("earlier-period")
	older.CreatedAt = now.Add(-48 * time.Hour)
	older.ClientReceivedBytes, older.ClientSentBytes = &sent, &received
	older.UpstreamReceivedBytes, older.UpstreamSentBytes = &sent, &received
	_, err = repo.Create(ctx, older)
	require.NoError(t, err)
	otherKey := newLog("same-user-other-key")
	otherKey.APIKeyID = 5
	otherKey.CreatedAt = older.CreatedAt
	_, err = repo.Create(ctx, otherKey)
	require.NoError(t, err)
	allStats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{UserID: 1})
	require.NoError(t, err)
	dashboard, err = repo.GetUserDashboardStats(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, allStats.UsageTraffic, dashboard.TotalTraffic)
	require.EqualValues(t, sent, *dashboard.TotalTraffic.ClientReceivedBytes)
	require.EqualValues(t, 7*sent+received, *dashboard.TotalTraffic.ClientSentBytes)
	require.EqualValues(t, 7*received+sent, *dashboard.TotalTraffic.UpstreamReceivedBytes)
	require.EqualValues(t, 7*sent+received, *dashboard.TotalTraffic.UpstreamSentBytes)
	require.Equal(t, stats.UsageTraffic, dashboard.TodayTraffic)
	keyDashboard, err = repo.GetAPIKeyDashboardStats(ctx, 2)
	require.NoError(t, err)
	require.EqualValues(t, 6*sent+received, *keyDashboard.TotalTraffic.ClientSentBytes, "key totals exclude the same user's other keys")
	require.Equal(t, stats.UsageTraffic, keyDashboard.TodayTraffic)

	historicalStats, err = repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{UserID: 1, StartTime: &start, EndTime: &end})
	require.NoError(t, err)
	require.EqualValues(t, 3, historicalStats.TotalRequests)
	require.EqualValues(t, sent, *historicalStats.ClientReceivedBytes)
	require.EqualValues(t, received+sent, *historicalStats.ClientSentBytes)
	require.EqualValues(t, sent+received, *historicalStats.UpstreamReceivedBytes)
	require.EqualValues(t, received+sent, *historicalStats.UpstreamSentBytes)
	start, end = now.Add(-time.Hour), now.Add(time.Hour)
	recentStats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{UserID: 1, StartTime: &start, EndTime: &end})
	require.NoError(t, err)
	require.Equal(t, stats.UsageTraffic, recentStats.UsageTraffic, "changing the range excludes earlier traffic")
	adminStats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{StartTime: &start, EndTime: &end})
	require.NoError(t, err)
	require.EqualValues(t, 7*sent, *adminStats.ClientSentBytes, "admin range includes users in the period, not older traffic")

	emptyDashboard, err := repo.GetUserDashboardStats(ctx, 999)
	require.NoError(t, err)
	require.NotNil(t, emptyDashboard.TotalTraffic.ClientSentBytes)
	require.Zero(t, *emptyDashboard.TotalTraffic.ClientSentBytes)
	unmeasured := newLog("unmeasured-user")
	unmeasured.UserID, unmeasured.APIKeyID = 77, 77
	unmeasured.ClientReceivedBytes, unmeasured.ClientSentBytes = nil, nil
	unmeasured.UpstreamReceivedBytes, unmeasured.UpstreamSentBytes = nil, nil
	_, err = repo.Create(ctx, unmeasured)
	require.NoError(t, err)
	unmeasuredDashboard, err := repo.GetUserDashboardStats(ctx, 77)
	require.NoError(t, err)
	require.Equal(t, usagestats.UsageTraffic{}, unmeasuredDashboard.TotalTraffic, "unmeasured history must stay unknown")
}
