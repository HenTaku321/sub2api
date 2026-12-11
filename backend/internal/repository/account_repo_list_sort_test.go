package repository

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/migrate"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAccountListPostgresTrafficSortAndCapacityCandidates(t *testing.T) {
	dsn := os.Getenv("TRAFFIC_TEST_DSN")
	if dsn == "" {
		t.Skip("set TRAFFIC_TEST_DSN to an isolated PostgreSQL database")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schemaName := "account_sort_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec(`CREATE SCHEMA ` + schemaName)
	require.NoError(t, err)
	// The database date is deliberately ahead of the collector date, so future
	// buckets would be incorrectly included by CURRENT_DATE or the server TZ.
	db, err := sql.Open("postgres", dsn+" search_path="+schemaName+" TimeZone=Pacific/Kiritimati")
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = base.Exec(`DROP SCHEMA ` + schemaName + ` CASCADE`)
		_ = base.Close()
	})
	ctx := context.Background()
	driver := entsql.OpenDB(dialect.Postgres, db)
	client := dbent.NewClient(dbent.Driver(driver))
	require.NoError(t, migrate.Create(ctx, migrate.NewSchema(driver), []*schema.Table{
		migrate.ProxiesTable, migrate.AccountsTable, migrate.GroupsTable, migrate.AccountGroupsTable,
	}, migrate.WithForeignKeys(false)))
	migration, err := migrations.FS.ReadFile("253_traffic_statistics.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	trafficRepo := NewTrafficRepository(db)
	meta, err := trafficRepo.Initialize(ctx, "Etc/GMT+12")
	require.NoError(t, err)
	day, err := time.Parse(time.DateOnly, meta.Today)
	require.NoError(t, err)
	monthStart, err := time.Parse(time.DateOnly, meta.Today[:7]+"-01")
	require.NoError(t, err)
	var dbToday string
	require.NoError(t, db.QueryRow(`SELECT to_char(CURRENT_DATE,'YYYY-MM-DD')`).Scan(&dbToday))
	require.Greater(t, dbToday, meta.Today)

	group, err := client.Group.Create().SetName("matching").Save(ctx)
	require.NoError(t, err)
	otherGroup, err := client.Group.Create().SetName("other").Save(ctx)
	require.NoError(t, err)
	create := func(name, platform, kind, status, privacy string, groupID int64, deleted bool) int64 {
		t.Helper()
		account, createErr := client.Account.Create().SetName(name).SetPlatform(platform).SetType(kind).
			SetCredentials(map[string]any{}).SetExtra(map[string]any{"privacy_mode": privacy}).
			SetStatus(status).SetSchedulable(true).SetConcurrency(100).Save(ctx)
		require.NoError(t, createErr)
		_, createErr = client.AccountGroup.Create().SetAccountID(account.ID).SetGroupID(groupID).SetPriority(1).Save(ctx)
		require.NoError(t, createErr)
		if deleted {
			_, createErr = client.Account.UpdateOneID(account.ID).SetDeletedAt(time.Now()).Save(ctx)
			require.NoError(t, createErr)
		}
		return account.ID
	}
	idle := create("match-idle", "openai", "apikey", "active", "training_off", group.ID, false)
	medium := create("match-medium", "openai", "apikey", "active", "training_off", group.ID, false)
	heavy := create("match-heavy", "openai", "apikey", "active", "training_off", group.ID, false)
	tie := create("match-tie", "openai", "apikey", "active", "training_off", group.ID, false)
	excluded := []int64{
		create("other-search", "openai", "apikey", "active", "training_off", group.ID, false),
		create("match-platform", "anthropic", "apikey", "active", "training_off", group.ID, false),
		create("match-kind", "openai", "oauth", "active", "training_off", group.ID, false),
		create("match-status", "openai", "apikey", "inactive", "training_off", group.ID, false),
		create("match-privacy", "openai", "apikey", "active", "training_on", group.ID, false),
		create("match-group", "openai", "apikey", "active", "training_off", otherGroup.ID, false),
		create("match-deleted", "openai", "apikey", "active", "training_off", group.ID, true),
	}
	rows := []traffic.Bucket{
		{Date: meta.Today, AccountID: idle, Bytes: traffic.Bytes{ClientReceived: 1 << 40}},
		{Date: monthStart.AddDate(0, 0, -1).Format(time.DateOnly), AccountID: idle, Bytes: traffic.Bytes{UpstreamReceived: 1 << 40}},
		{Date: day.AddDate(0, 0, 1).Format(time.DateOnly), AccountID: idle, Bytes: traffic.Bytes{UpstreamReceived: 1 << 40}},
		{Date: meta.Today, AccountID: medium, Bytes: traffic.Bytes{UpstreamReceived: 90, UpstreamSent: 10}},
		{Date: monthStart.Format(time.DateOnly), AccountID: heavy, Bytes: traffic.Bytes{UpstreamReceived: 1000}},
		{Date: meta.Today, AccountID: tie, Bytes: traffic.Bytes{UpstreamSent: 2048}},
	}
	for _, id := range excluded {
		rows = append(rows, traffic.Bucket{Date: meta.Today, AccountID: id, Bytes: traffic.Bytes{UpstreamReceived: 1 << 40}})
	}
	require.NoError(t, trafficRepo.Save(ctx, uuid.NewString(), rows, false))
	require.NoError(t, trafficRepo.Save(ctx, uuid.NewString(), []traffic.Bucket{
		{Date: meta.Today, AccountID: heavy, Bytes: traffic.Bytes{UpstreamReceived: 1024, UpstreamSent: 24}},
	}, false))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	ids, err := repo.ListAccountIDsWithFilters(ctx, "openai", "apikey", "active", "match", group.ID, "training_off")
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{idle, medium, heavy, tie}, ids, "capacity candidates obey all list filters and soft deletion")
	window, err := trafficRepo.BatchAccounts(ctx, ids, meta.Today)
	require.NoError(t, err)
	require.EqualValues(t, 2048, window[heavy].MonthBytes.UpstreamReceived+window[heavy].MonthBytes.UpstreamSent)
	require.Zero(t, window[idle].MonthBytes.UpstreamReceived+window[idle].MonthBytes.UpstreamSent)

	for _, tc := range []struct {
		order string
		want  []int64
	}{
		{"asc", []int64{idle, medium, heavy, tie}},
		{"desc", []int64{tie, heavy, medium, idle}},
	} {
		t.Run(tc.order, func(t *testing.T) {
			for page := 1; page <= 3; page++ {
				accounts, result, listErr := repo.ListWithFilters(ctx, pagination.PaginationParams{
					Page: page, PageSize: 2, SortBy: "traffic", SortOrder: tc.order,
				}, "openai", "apikey", "active", "match", group.ID, "training_off")
				require.NoError(t, listErr)
				require.EqualValues(t, 4, result.Total)
				if page == 3 {
					require.Empty(t, accounts)
					continue
				}
				require.Len(t, accounts, 2)
				require.Equal(t, tc.want[(page-1)*2], accounts[0].ID)
				require.Equal(t, tc.want[(page-1)*2+1], accounts[1].ID)
			}
		})
	}

	_, err = db.Exec(`TRUNCATE traffic_daily`)
	require.NoError(t, err)
	accounts, result, err := repo.ListWithFilters(ctx, pagination.PaginationParams{
		Page: 1, PageSize: 2, SortBy: "traffic", SortOrder: "desc",
	}, "openai", "apikey", "active", "match", group.ID, "training_off")
	require.NoError(t, err)
	require.EqualValues(t, 4, result.Total)
	require.Len(t, accounts, 2, "accounts with no traffic must remain in the list")
	require.Equal(t, tie, accounts[0].ID)
	require.Equal(t, heavy, accounts[1].ID)
}
