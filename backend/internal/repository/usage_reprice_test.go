package repository

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRepricePostgres(t *testing.T) {
	dsn := os.Getenv("REPRICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated PostgreSQL database")
	}
	root, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer root.Close()
	schema := "reprice_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	defer root.Exec("DROP SCHEMA " + schema + " CASCADE")
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	exec := func(stmt string, args ...any) { t.Helper(); _, err := db.Exec(stmt, args...); require.NoError(t, err) }
	number := func(stmt string) float64 {
		t.Helper()
		var v float64
		require.NoError(t, db.QueryRow(stmt).Scan(&v))
		return v
	}
	defs := []string{"id bigserial PRIMARY KEY", "UNIQUE(request_id,api_key_id)"}
	for n, col := range strings.Split(usageLogSelectColumns, ", ")[1:] {
		if col != "billing_context" {
			defs = append(defs, col+" "+usageLogInsertArgTypes[n])
		}
	}
	exec("CREATE TABLE usage_logs (" + strings.Join(defs, ",") + ")")
	exec(`CREATE TABLE groups(id bigint,platform text,long_context_pricing_enabled boolean,model_pricing jsonb,deleted_at timestamptz);
 INSERT INTO groups VALUES(5,'anthropic',false,'[{"models":["gemini-4-neon-any","gemini-4-neon-cc-format"],"billing_mode":"token","input_price":0.000003,"output_price":0.000015,"cache_read_price":0.00000015}]');
 CREATE TABLE users(id bigint,balance numeric,updated_at timestamptz,deleted_at timestamptz);INSERT INTO users VALUES(1,0.01);
 CREATE TABLE api_keys(id bigint,user_id bigint,quota numeric,quota_used numeric,status text,rate_limit_5h numeric,rate_limit_1d numeric,rate_limit_7d numeric,window_5h_start timestamptz,window_1d_start timestamptz,window_7d_start timestamptz,usage_5h numeric,usage_1d numeric,usage_7d numeric,updated_at timestamptz,deleted_at timestamptz);
 INSERT INTO api_keys VALUES(2,1,0.02,0,'active',1,1,1,now()-interval '6 hours',now()-interval '1 hour',now()-interval '1 day',0,0,0);
 CREATE TABLE accounts(id bigint,type text,platform text,extra jsonb,updated_at timestamptz,deleted_at timestamptz);
 INSERT INTO accounts VALUES(3,'apikey','anthropic',jsonb_build_object('quota_limit',1,'quota_daily_limit',1,'quota_daily_start',now()-interval '1 hour','quota_weekly_limit',1,'quota_weekly_start',now()-interval '9 days'));
 CREATE TABLE scheduler_outbox(event_type text,account_id bigint,group_id bigint,payload jsonb,dedup_key text UNIQUE);
 CREATE TABLE user_subscriptions(id bigint,user_id bigint,group_id bigint,status text,starts_at timestamptz,expires_at timestamptz,daily_window_start timestamptz,weekly_window_start timestamptz,monthly_window_start timestamptz,daily_usage_usd numeric,weekly_usage_usd numeric,monthly_usage_usd numeric,updated_at timestamptz,deleted_at timestamptz);
 INSERT INTO user_subscriptions VALUES(7,1,5,'active',now()-interval '40 days',now()+interval '2 days',now()-interval '3 days',now()-interval '3 days',now()-interval '31 days',0,0,0);
 CREATE TABLE user_platform_quotas(id bigserial PRIMARY KEY,user_id bigint,platform text,daily_limit_usd numeric,weekly_limit_usd numeric,monthly_limit_usd numeric,daily_window_start timestamptz,weekly_window_start timestamptz,monthly_window_start timestamptz,deleted_at timestamptz);
 INSERT INTO user_platform_quotas VALUES(1,1,'anthropic',1,1,1,now()-interval '2 days',now()-interval '9 days',now()-interval '5 days')`)
	migration, err := migrations.FS.ReadFile("259_usage_reprice.sql")
	require.NoError(t, err)
	exec(string(migration))
	exec(string(migration))
	ctx := context.Background()
	repo := NewUsageRepriceRepository(db, service.NewBillingService(&config.Config{}, nil), nil)
	gid, sid := int64(5), int64(7)
	model := "gemini-4-neon-any"
	upstream := "gemini-4-neon-cc-format"
	now := time.Now().UTC().Truncate(time.Microsecond)
	mult := 0.5
	insert := func(req string, sub, legacy bool) int64 {
		l := &service.UsageLog{UserID: 1, APIKeyID: 2, AccountID: 3, GroupID: &gid, RequestID: req, Model: model, RequestedModel: model, UpstreamModel: &upstream, InputTokens: 2874, OutputTokens: 651, CacheReadTokens: 70200, RateMultiplier: 2, AccountRateMultiplier: &mult, CreatedAt: now}
		if sub {
			l.SubscriptionID = &sid
			l.BillingType = 1
		}
		if !legacy {
			l.BillingContext = &service.UsageBillingContext{Reason: "missing_price", Models: []string{model}, PricingAt: now, Platform: "anthropic", UpstreamFactor: 1}
		}
		ok, err := (&usageLogRepository{sql: db}).Create(ctx, l)
		require.NoError(t, err)
		require.True(t, ok)
		return l.ID
	}
	first := insert("balance", false, false)
	second := insert("subscription", true, true)
	f := service.RepriceFilter{GroupID: gid, Models: []string{model}, Start: now.Add(-time.Hour), End: now.Add(time.Hour)}
	preview := func() *service.RepriceTask {
		t.Helper()
		p, err := repo.Preview(ctx, f, 10, false)
		require.NoError(t, err)
		return p
	}
	confirm := func(p *service.RepriceTask, ids ...int64) {
		t.Helper()
		_, err = repo.Confirm(ctx, 10, p.ID, ids)
		require.NoError(t, err)
	}
	step := func() { t.Helper(); more, err := repo.Step(ctx); require.NoError(t, err); require.True(t, more) }
	summary, err := repo.Preview(ctx, f, 10, true)
	require.NoError(t, err)
	require.Equal(t, 2, summary.Total)
	require.Zero(t, summary.ID)
	p := preview()
	require.Len(t, p.Items, 2)
	require.Equal(t, "eligible", p.Items[0].Category)
	require.Equal(t, "review", p.Items[1].Category)
	const amount = 0.057834
	require.InDelta(t, amount, p.Items[0].Cost.ActualCost, 1e-10)
	require.Equal(t, 0.01, number("SELECT balance FROM users"))
	_, err = repo.Confirm(ctx, 11, p.ID, []int64{first})
	require.Error(t, err)
	_, err = repo.Confirm(ctx, 10, p.ID, []int64{first, 999})
	require.Error(t, err)
	exec("UPDATE groups SET long_context_pricing_enabled=true")
	_, err = repo.Confirm(ctx, 10, p.ID, []int64{first})
	require.Error(t, err)
	exec("UPDATE groups SET long_context_pricing_enabled=false")
	exec("UPDATE usage_reprice_tasks SET expires_at=now() WHERE id=$1", p.ID)
	_, err = repo.Confirm(ctx, 10, p.ID, []int64{first})
	require.Error(t, err)
	exec("UPDATE user_subscriptions SET daily_window_start=$1", now)
	p = preview()
	require.Contains(t, p.Items[1].Effects, "sub_day")
	concurrent := preview()
	confirm(p, first, second)
	confirm(concurrent, first)
	// Daily window moved after the request while the job was queued.
	exec("UPDATE user_subscriptions SET daily_window_start=now()")
	_, err = repo.Confirm(ctx, 10, p.ID, []int64{first})
	require.Error(t, err)
	step()
	step()
	step()
	done, err := repo.Task(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", done.Status)
	require.Equal(t, 2, done.Applied)
	require.NotContains(t, done.Items[1].Effects, "sub_day")
	require.Contains(t, done.Items[1].Effects, "sub_week")
	require.Equal(t, amount*2, done.Amount)
	require.Equal(t, 2., number("SELECT count(*) FROM usage_reprice_ledger"))
	require.InDelta(t, 0.01-amount, number("SELECT balance FROM users"), 1e-9)
	require.Equal(t, amount, number("SELECT weekly_usage_usd FROM user_subscriptions"))
	require.Zero(t, number("SELECT daily_usage_usd+monthly_usage_usd FROM user_subscriptions"))
	require.Equal(t, amount*2, number("SELECT quota_used FROM api_keys"))
	require.Zero(t, number("SELECT usage_5h FROM api_keys"))
	require.Equal(t, amount*2, number("SELECT usage_1d FROM api_keys"))
	require.InDelta(t, amount/2, number("SELECT (extra->>'quota_used')::numeric FROM accounts"), 1e-10)
	require.InDelta(t, amount/2, number("SELECT (extra->>'quota_daily_used')::numeric FROM accounts"), 1e-10)
	adjust, err := (&adjustedQuotaRepo{db: db}).load(ctx, 1, "anthropic")
	require.NoError(t, err)
	require.Equal(t, amount, adjust.MonthlyUsageUSD)
	require.Zero(t, adjust.DailyUsageUSD)
	require.Empty(t, preview().Items)
	exec("UPDATE user_subscriptions SET weekly_window_start=now()-interval '9 days'")
	insert("expired", true, true)
	expired := preview()
	require.Equal(t, "expired", expired.Items[0].Reason)
	_, err = repo.Confirm(ctx, 10, expired.ID, []int64{expired.Items[0].ID})
	require.Error(t, err)
	calls := 0
	require.NoError(t, repo.SyncCaches(ctx, func(service.RepriceItem, int64) error { calls++; return nil }))
	require.Equal(t, 2, calls)
	require.Error(t, repo.Refresh(ctx, func(time.Time, time.Time) error { return errors.New("busy") }))
	exec("UPDATE usage_reprice_tasks SET refresh_after=now()")
	require.NoError(t, repo.Refresh(ctx, func(start, end time.Time) error {
		require.True(t, start.Equal(now))
		require.True(t, end.After(now))
		return nil
	}))
	third := insert("cancel", false, true)
	p = preview()
	confirm(p, third)
	_, err = repo.Cancel(ctx, 10, p.ID)
	require.NoError(t, err)
	more, err := repo.Step(ctx)
	require.NoError(t, err)
	require.False(t, more)
	p = preview()
	confirm(p, third)
	exec("ALTER TABLE users ADD CONSTRAINT fail_billing CHECK (balance>=0) NOT VALID")
	step()
	require.Equal(t, 2., number("SELECT count(*) FROM usage_reprice_ledger"))
	exec("ALTER TABLE users DROP CONSTRAINT fail_billing; UPDATE usage_reprice_tasks SET next_run=now()")
	step()
	require.Equal(t, 3., number("SELECT count(*) FROM usage_reprice_ledger"))
}
