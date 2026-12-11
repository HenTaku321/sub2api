package repository

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Explicitly isolated test DSN only; every test uses its own temporary schema.
func TestTrafficPostgresSnapshotsAndHistory(t *testing.T) {
	dsn := os.Getenv("TRAFFIC_TEST_DSN")
	if dsn == "" {
		t.Skip("set TRAFFIC_TEST_DSN to an isolated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	schema := "traffic_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db.Exec(`CREATE SCHEMA ` + schema)
	require.NoError(t, err)
	defer func() { _, _ = db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`) }()
	scoped, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer func() { _ = scoped.Close() }()
	migration, err := migrations.FS.ReadFile("253_traffic_statistics.sql")
	require.NoError(t, err)
	_, err = scoped.Exec(string(migration))
	require.NoError(t, err)
	_, err = scoped.Exec(string(migration))
	require.NoError(t, err, "migration must be idempotent")
	_, err = scoped.Exec(`CREATE TABLE accounts(id BIGINT PRIMARY KEY,name TEXT,deleted_at TIMESTAMPTZ);
 INSERT INTO accounts(id,name) VALUES(7,'first'),(8,'second');
 CREATE TABLE usage_logs(id BIGINT);INSERT INTO usage_logs VALUES(1);`)
	require.NoError(t, err)
	repo := NewTrafficRepository(scoped)
	ctx := context.Background()
	meta, err := repo.Initialize(ctx, "America/New_York")
	require.NoError(t, err)
	again, err := repo.Initialize(ctx, "UTC")
	require.NoError(t, err)
	require.Equal(t, meta.Timezone, again.Timezone)
	emptySummary, err := service.NewTrafficService(repo).Summary(ctx)
	require.NoError(t, err)
	require.Equal(t, service.TrafficTotals{}, emptySummary.TrafficTotals)
	first, second := uuid.NewString(), uuid.NewString()
	rows := []traffic.Bucket{
		{Date: meta.Today, AccountID: 0, Bytes: traffic.Bytes{ClientReceived: 100, ClientSent: 200}},
		{Date: meta.Today, AccountID: 7, Bytes: traffic.Bytes{UpstreamReceived: 30, UpstreamSent: 40}},
		{Date: meta.Today, AccountID: 8, Bytes: traffic.Bytes{UpstreamReceived: 50, UpstreamSent: 60}},
	}
	require.NoError(t, repo.Save(ctx, first, rows, false))
	require.NoError(t, repo.Save(ctx, first, rows, false), "ambiguous commit retry")
	rows[1].UpstreamReceived = 35
	require.NoError(t, repo.Save(ctx, first, rows, false))
	require.NoError(t, repo.Save(ctx, second, []traffic.Bucket{{Date: meta.Today, AccountID: 7, Bytes: traffic.Bytes{UpstreamReceived: 5}}}, false))
	sum, err := repo.Sum(ctx, meta.Today, meta.Today)
	require.NoError(t, err)
	require.Equal(t, traffic.Bytes{ClientReceived: 100, ClientSent: 200, UpstreamReceived: 90, UpstreamSent: 100}, sum)
	daily, err := repo.Daily(ctx, meta.Today, meta.Today)
	require.NoError(t, err)
	require.Equal(t, sum, daily[meta.Today])
	items, total, err := repo.Accounts(ctx, meta.Today, meta.Today, "", 1, 1)
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, items, 1)
	require.Equal(t, int64(8), items[0].AccountID)
	items, total, err = repo.Accounts(ctx, meta.Today, meta.Today, "FIRST", 1, 20)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, int64(7), items[0].AccountID)
	batch, err := repo.BatchAccounts(ctx, []int64{7, 99}, meta.Today)
	require.NoError(t, err)
	require.Len(t, batch, 2)
	require.EqualValues(t, 40, batch[7].TodayBytes.UpstreamReceived)
	require.EqualValues(t, 40, batch[7].MonthBytes.UpstreamSent)
	require.Equal(t, traffic.Bytes{}, batch[99].TodayBytes)
	require.NotContains(t, batch, int64(8))
	_, err = scoped.Exec(`UPDATE accounts SET deleted_at=NOW() WHERE id=7;DELETE FROM accounts WHERE id=8;DELETE FROM usage_logs;`)
	require.NoError(t, err)
	items, total, err = repo.Accounts(ctx, meta.Today, meta.Today, "", 1, 20)
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.True(t, items[0].Deleted)
	require.True(t, items[1].Deleted)
	after, err := repo.Sum(ctx, meta.Today, meta.Today)
	require.NoError(t, err)
	require.Equal(t, sum, after, "billing/account cleanup must not delete traffic")
	_, err = scoped.Exec(`UPDATE traffic_instances SET updated_at=NOW()-INTERVAL '10 minutes' WHERE instance_id=$1`, first)
	require.NoError(t, err)
	delayed, err := repo.Metadata(ctx)
	require.NoError(t, err)
	require.True(t, delayed.Stale, "one slow instance must remain visible while others flush")
	require.NoError(t, repo.Save(ctx, first, nil, true))
	healthy, err := repo.Metadata(ctx)
	require.NoError(t, err)
	require.False(t, healthy.Stale)
	// Cancellation rolls back without affecting the last successful totals.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, repo.Save(canceled, first, rows, false))
	after, err = repo.Sum(ctx, meta.Today, meta.Today)
	require.NoError(t, err)
	require.Equal(t, sum, after)
	require.WithinDuration(t, time.Now(), *healthy.UpdatedAt, 10*time.Second)

	// Dashboard totals include prior months, while the old today/month fields
	// retain their range and future buckets do not count as observed traffic yet.
	monthStart, err := time.Parse(time.DateOnly, meta.Today[:7]+"-01")
	require.NoError(t, err)
	day, err := time.Parse(time.DateOnly, meta.Today)
	require.NoError(t, err)
	previousMonth := monthStart.AddDate(0, 0, -1).Format(time.DateOnly)
	require.NoError(t, repo.Save(ctx, uuid.NewString(), []traffic.Bucket{
		{Date: previousMonth, AccountID: 0, Bytes: traffic.Bytes{ClientReceived: 1000, ClientSent: 2000}},
		{Date: previousMonth, AccountID: 7, Bytes: traffic.Bytes{UpstreamReceived: 3000, UpstreamSent: 4000}},
		{Date: day.AddDate(0, 0, 1).Format(time.DateOnly), AccountID: 0, Bytes: traffic.Bytes{ClientReceived: 99999}},
	}, false))
	summary, err := service.NewTrafficService(repo).Summary(ctx)
	require.NoError(t, err)
	require.Equal(t, traffic.Bytes{ClientReceived: 1100, ClientSent: 2200, UpstreamReceived: 3090, UpstreamSent: 4100}, summary.TotalBytes)
	require.Equal(t, sum, summary.TodayBytes)
	require.Equal(t, sum, summary.MonthBytes)
	require.Equal(t, meta.Today, summary.Today)
	require.Equal(t, meta.Timezone, summary.Timezone)

	// Calendar windows include the month so far, excluding the previous month
	// and future days, even when older data remains in the same account bucket.
	require.NoError(t, repo.Save(ctx, uuid.NewString(), []traffic.Bucket{
		{Date: "2026-11-30", AccountID: 42, Bytes: traffic.Bytes{UpstreamReceived: 1000}},
		{Date: "2026-12-01", AccountID: 42, Bytes: traffic.Bytes{UpstreamReceived: 10, UpstreamSent: 20}},
		{Date: "2026-12-08", AccountID: 42, Bytes: traffic.Bytes{UpstreamReceived: 30, UpstreamSent: 40}},
		{Date: "2026-12-09", AccountID: 42, Bytes: traffic.Bytes{UpstreamReceived: 1000}},
	}, false))
	batch, err = repo.BatchAccounts(ctx, []int64{42}, "2026-12-08")
	require.NoError(t, err)
	require.Equal(t, traffic.Bytes{UpstreamReceived: 30, UpstreamSent: 40}, batch[42].TodayBytes)
	require.Equal(t, traffic.Bytes{UpstreamReceived: 40, UpstreamSent: 60}, batch[42].MonthBytes)
}

func TestTrafficPostgresAccountWarningsAreScoped(t *testing.T) {
	dsn := os.Getenv("TRAFFIC_TEST_DSN")
	if dsn == "" {
		t.Skip("set TRAFFIC_TEST_DSN to an isolated PostgreSQL database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	schema := "traffic_stale_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db.Exec(`CREATE SCHEMA ` + schema)
	require.NoError(t, err)
	defer db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	scoped, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer scoped.Close()
	migration, err := migrations.FS.ReadFile("253_traffic_statistics.sql")
	require.NoError(t, err)
	_, err = scoped.Exec(string(migration))
	require.NoError(t, err)

	ctx := context.Background()
	repo := NewTrafficRepository(scoped)
	svc := service.NewTrafficService(repo)
	meta, err := repo.Initialize(ctx, "America/New_York")
	require.NoError(t, err)
	day, err := time.Parse(time.DateOnly, meta.Today)
	require.NoError(t, err)
	monthStart, err := time.Parse(time.DateOnly, meta.Today[:7]+"-01")
	require.NoError(t, err)
	previousMonth := monthStart.AddDate(0, 0, -1).Format(time.DateOnly)
	future := day.AddDate(0, 0, 1).Format(time.DateOnly)
	failed, stopped, healthy := uuid.NewString(), uuid.NewString(), uuid.NewString()
	require.NoError(t, repo.Save(ctx, failed, []traffic.Bucket{
		{Date: meta.Today, AccountID: 7, Bytes: traffic.Bytes{UpstreamReceived: 10}},
		{Date: previousMonth, AccountID: 8, Bytes: traffic.Bytes{UpstreamReceived: 1000}},
		{Date: future, AccountID: 9, Bytes: traffic.Bytes{UpstreamReceived: 1000}},
	}, false))
	require.NoError(t, repo.Save(ctx, stopped, []traffic.Bucket{
		{Date: meta.Today, AccountID: 10, Bytes: traffic.Bytes{UpstreamReceived: 30}},
	}, true))
	_, err = scoped.Exec(`UPDATE traffic_instances SET updated_at=NOW()-INTERVAL '10 minutes' WHERE instance_id IN ($1,$2)`, failed, stopped)
	require.NoError(t, err)
	require.NoError(t, repo.Save(ctx, healthy, []traffic.Bucket{
		{Date: meta.Today, AccountID: 7, Bytes: traffic.Bytes{UpstreamReceived: 5}},
		{Date: meta.Today, AccountID: 8, Bytes: traffic.Bytes{UpstreamReceived: 13}},
		{Date: meta.Today, AccountID: 11, Bytes: traffic.Bytes{UpstreamReceived: 40}},
	}, false))

	ids := []int64{7, 8, 9, 10, 11, 12}
	batch, err := svc.BatchAccounts(ctx, ids)
	require.NoError(t, err)
	require.True(t, batch.Stale, "global history remains visible")
	require.Len(t, batch.Accounts, len(ids))
	require.True(t, batch.Accounts[7].Stale, "fresh traffic must not erase the same account's unresolved month history")
	require.EqualValues(t, 15, batch.Accounts[7].MonthBytes.UpstreamReceived, "the instance join must not multiply counters")
	for _, id := range ids[1:] {
		require.False(t, batch.Accounts[id].Stale, "unrelated account %d must not inherit historical warnings", id)
	}
	require.EqualValues(t, 13, batch.Accounts[8].MonthBytes.UpstreamReceived)
	require.EqualValues(t, 30, batch.Accounts[10].TodayBytes.UpstreamReceived)
	require.Equal(t, traffic.Bytes{}, batch.Accounts[12].TodayBytes, "new account starts at measured zero")

	// The new account stays healthy after receiving its first real traffic.
	require.NoError(t, repo.Save(ctx, healthy, []traffic.Bucket{
		{Date: meta.Today, AccountID: 12, Bytes: traffic.Bytes{UpstreamReceived: 3}},
	}, false))
	batch, err = svc.BatchAccounts(ctx, []int64{12})
	require.NoError(t, err)
	require.True(t, batch.Stale)
	require.False(t, batch.Accounts[12].Stale)
	require.EqualValues(t, 3, batch.Accounts[12].TodayBytes.UpstreamReceived)

	// Genuine collection delays still warn, including accounts with no rows.
	_, err = scoped.Exec(`UPDATE traffic_instances SET updated_at=NOW()-INTERVAL '10 minutes'`)
	require.NoError(t, err)
	batch, err = svc.BatchAccounts(ctx, []int64{7, 12, 13})
	require.NoError(t, err)
	for _, id := range []int64{7, 12, 13} {
		require.True(t, batch.Accounts[id].Stale)
	}

	// Once collection recovers, only unresolved account history remains.
	require.NoError(t, repo.Save(ctx, healthy, nil, false))
	batch, err = svc.BatchAccounts(ctx, []int64{7, 12, 13})
	require.NoError(t, err)
	require.True(t, batch.Accounts[7].Stale)
	require.False(t, batch.Accounts[12].Stale)
	require.False(t, batch.Accounts[13].Stale)
	require.NoError(t, repo.Save(ctx, failed, nil, true))
	batch, err = svc.BatchAccounts(ctx, ids)
	require.NoError(t, err)
	require.False(t, batch.Stale)
	for _, value := range batch.Accounts {
		require.False(t, value.Stale)
	}
}
