package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type usageRepriceRepo struct {
	db   *sql.DB
	calc service.RepriceCalculator
}

func NewUsageRepriceRepository(db *sql.DB, b *service.BillingService, cs *service.ChannelService) service.UsageRepriceRepository {
	return &usageRepriceRepo{db: db, calc: service.RepriceCalculator{Billing: b, Channels: cs}}
}

var errRepriceChanged = infraerrors.Conflict("REPRICE_CHANGED", "Pricing or preview changed. Please preview again.")

func repriceGroup(ctx context.Context, tx *sql.Tx, id int64, lock bool) (*service.Group, string, error) {
	var raw []byte
	g := &service.Group{ID: id}
	q := `SELECT platform, long_context_pricing_enabled, model_pricing FROM groups WHERE id=$1 AND deleted_at IS NULL`
	if lock {
		q += " FOR SHARE"
	}
	err := tx.QueryRowContext(ctx, q, id).Scan(&g.Platform, &g.LongContextPricingEnabled, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", errRepriceChanged
	}
	if err != nil {
		return nil, "", err
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &g.ModelPricing); err != nil {
			return nil, "", err
		}
	}
	return g, service.RepriceDigest(g.Platform, g.LongContextPricingEnabled, g.ModelPricing), nil
}

// Group by candidate list before loading full rows. This keeps summary cheap,
// while still using the gateway's exact/tag/wildcard precedence in Go.
const repriceCandidates = `COALESCE(NULLIF(billing_context->'models','null'::jsonb), jsonb_build_array(model,requested_model,upstream_model))`
const repriceWhere = ` FROM usage_logs WHERE group_id=$1 AND created_at >= $2 AND created_at < $3
 AND total_cost=0 AND actual_cost=0 AND ($4::bigint=0 OR user_id=$4) AND ($5::bigint=0 OR account_id=$5)
 AND ($6::smallint IS NULL OR billing_type=$6)`

func (r *usageRepriceRepo) Preview(ctx context.Context, f service.RepriceFilter, actor int64, summary bool) (*service.RepriceTask, error) {
	if actor <= 0 || f.GroupID <= 0 || f.UserID < 0 || f.AccountID < 0 || len(f.Models) > 1000 || !f.Start.Before(f.End) || f.Start.IsZero() || f.End.Sub(f.Start) > 366*24*time.Hour || (f.BillingType != nil && *f.BillingType != 0 && *f.BillingType != 1) {
		return nil, infraerrors.BadRequest("REPRICE_FILTER", "Invalid reprice filters or date range (maximum 366 days).")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	g, hash, err := repriceGroup(ctx, tx, f.GroupID, false)
	if err != nil {
		return nil, err
	}
	task := &service.RepriceTask{Filters: f, ActorID: actor, Status: "preview"}
	args := []any{f.GroupID, f.Start, f.End, f.UserID, f.AccountID, f.BillingType}
	rows, err := tx.QueryContext(ctx, "SELECT "+repriceCandidates+", COUNT(*)"+repriceWhere+" GROUP BY 1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []string
	for rows.Next() {
		var raw string
		var count int
		var models []string
		if err = rows.Scan(&raw, &count); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &models); err != nil {
			return nil, err
		}
		if f.Match(g, models) == "" {
			continue
		}
		task.Total += count
		if summary {
			continue
		}
		if task.Total > service.RepriceMaxRows {
			return nil, infraerrors.BadRequest("REPRICE_TOO_MANY", fmt.Sprintf("More than %d records. Narrow the date range or filters.", service.RepriceMaxRows))
		}
		matches = append(matches, raw)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if summary || task.Total == 0 {
		return task, nil
	}
	rows, err = tx.QueryContext(ctx, "SELECT "+usageLogSelectColumns+repriceWhere+" AND "+repriceCandidates+" = ANY($7::jsonb[]) ORDER BY user_id,id", append(args, pq.Array(matches))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var logs []*service.UsageLog
	for rows.Next() {
		l, err := scanUsageLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(logs) != task.Total {
		return nil, errRepriceChanged
	}
	for _, l := range logs {
		item, err := r.quote(ctx, tx, g, f, l, false)
		if err != nil {
			return nil, err
		}
		task.Items = append(task.Items, item)
	}
	filter, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO usage_reprice_tasks(group_id,actor_id,filters,price_hash,total,expires_at) VALUES($1,$2,$3,$4,$5,clock_timestamp()+interval '15 minutes') RETURNING id,created_at,expires_at`, f.GroupID, actor, string(filter), hash, task.Total).Scan(&task.ID, &task.CreatedAt, &task.ExpiresAt)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(task.Items)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_reprice_items(task_id,usage_log_id,user_id,snapshot) SELECT $1,(item->>'id')::bigint,(item->>'user_id')::bigint,item FROM jsonb_array_elements($2::jsonb) item`, task.ID, string(raw))
	if err != nil {
		return nil, err
	}
	return task, tx.Commit()
}

func (r *usageRepriceRepo) quote(ctx context.Context, tx *sql.Tx, g *service.Group, f service.RepriceFilter, l *service.UsageLog, lock bool) (service.RepriceItem, error) {
	models := []string{l.Model, l.RequestedModel}
	if l.UpstreamModel != nil {
		models = append(models, *l.UpstreamModel)
	}
	if l.BillingContext != nil && l.BillingContext.Models != nil {
		models = l.BillingContext.Models
	}
	model := f.Match(g, models)
	if model == "" {
		return service.RepriceItem{Category: "skipped", Reason: "changed"}, nil
	}
	i := r.calc.Quote(ctx, g, l, model)
	if i.Category == "skipped" {
		return i, nil
	}
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	now := time.Now()
	// Lock order matches live billing: subscription, wallet, key, account, platform.
	if i.SubscriptionID != nil {
		var sub service.UserSubscription
		err := tx.QueryRowContext(ctx, `SELECT starts_at,expires_at,status,daily_window_start,weekly_window_start,monthly_window_start FROM user_subscriptions WHERE id=$1 AND user_id=$2 AND group_id=$3 AND deleted_at IS NULL`+suffix, *l.SubscriptionID, l.UserID, g.ID).Scan(&sub.StartsAt, &sub.ExpiresAt, &sub.Status, &sub.DailyWindowStart, &sub.WeeklyWindowStart, &sub.MonthlyWindowStart)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return i, err
		}
		i.AddSubscription(&sub, now)
		if i.Category == "skipped" {
			return i, nil
		}
	} else {
		i.Effects = append(i.Effects, "balance")
	}
	err := tx.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL"+suffix, l.UserID).Scan(&i.Balance)
	if errors.Is(err, sql.ErrNoRows) {
		i.Skip("identity")
		return i, nil
	}
	if err != nil {
		return i, err
	}
	var k service.APIKey
	err = tx.QueryRowContext(ctx, `SELECT quota,rate_limit_5h,rate_limit_1d,rate_limit_7d,window_5h_start,window_1d_start,window_7d_start FROM api_keys WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL`+suffix, l.APIKeyID, l.UserID).Scan(&k.Quota, &k.RateLimit5h, &k.RateLimit1d, &k.RateLimit7d, &k.Window5hStart, &k.Window1dStart, &k.Window7dStart)
	if errors.Is(err, sql.ErrNoRows) {
		i.Skip("identity")
		return i, nil
	}
	if err != nil {
		return i, err
	}
	i.AddKey(&k, now)
	var a service.Account
	var extra []byte
	err = tx.QueryRowContext(ctx, `SELECT type,platform,extra FROM accounts WHERE id=$1 AND deleted_at IS NULL`+suffix, l.AccountID).Scan(&a.Type, &a.Platform, &extra)
	if errors.Is(err, sql.ErrNoRows) {
		i.Skip("identity")
		return i, nil
	}
	if err != nil {
		return i, err
	}
	if len(extra) > 0 {
		if err = json.Unmarshal(extra, &a.Extra); err != nil {
			return i, err
		}
	}
	i.AddAccount(&a)
	if i.SubscriptionID == nil {
		var q service.UserPlatformQuotaRecord
		err = tx.QueryRowContext(ctx, `SELECT daily_limit_usd,weekly_limit_usd,monthly_limit_usd,daily_window_start,weekly_window_start,monthly_window_start FROM user_platform_quotas WHERE user_id=$1 AND platform=$2 AND deleted_at IS NULL`+suffix, i.UserID, i.Platform).Scan(&q.DailyLimitUSD, &q.WeeklyLimitUSD, &q.MonthlyLimitUSD, &q.DailyWindowStart, &q.WeeklyWindowStart, &q.MonthlyWindowStart)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return i, err
		}
		i.AddPlatform(&q, now)
	}
	return i, nil
}

const repriceTaskFields = `id,actor_id,created_at,expires_at,filters,status,total,applied,skipped,amount,error_code,refresh_pending`

func readRepriceTask(row interface{ Scan(...any) error }) (*service.RepriceTask, error) {
	var t service.RepriceTask
	var raw []byte
	err := row.Scan(&t.ID, &t.ActorID, &t.CreatedAt, &t.ExpiresAt, &raw, &t.Status, &t.Total, &t.Applied, &t.Skipped, &t.Amount, &t.Error, &t.RefreshPending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, infraerrors.NotFound("REPRICE_NOT_FOUND", "Task not found")
	}
	if err != nil {
		return nil, err
	}
	return &t, json.Unmarshal(raw, &t.Filters)
}

func (r *usageRepriceRepo) Tasks(ctx context.Context, group int64) ([]service.RepriceTask, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+repriceTaskFields+" FROM usage_reprice_tasks WHERE group_id=$1 AND confirmed_at IS NOT NULL ORDER BY id DESC LIMIT 50", group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []service.RepriceTask{}
	for rows.Next() {
		t, err := readRepriceTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (r *usageRepriceRepo) Task(ctx context.Context, id int64) (*service.RepriceTask, error) {
	t, err := readRepriceTask(r.db.QueryRowContext(ctx, "SELECT "+repriceTaskFields+" FROM usage_reprice_tasks WHERE id=$1 AND confirmed_at IS NOT NULL", id))
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT CASE WHEN l.effects IS NULL THEN i.snapshot ELSE jsonb_set(i.snapshot,'{effects}',l.effects) END,i.status,i.reason
 FROM usage_reprice_items i LEFT JOIN usage_reprice_ledger l USING(task_id,usage_log_id)
 WHERE i.task_id=$1 AND i.status!='preview' ORDER BY i.user_id,i.usage_log_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var status, reason string
		var item service.RepriceItem
		if err = rows.Scan(&b, &status, &reason); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &item); err != nil {
			return nil, err
		}
		item.Status = status
		if reason != "" {
			item.Reason = reason
		}
		t.Items = append(t.Items, item)
	}
	return t, rows.Err()
}

func (r *usageRepriceRepo) Confirm(ctx context.Context, actor, id int64, ids []int64) (*service.RepriceTask, error) {
	if actor <= 0 || len(ids) == 0 || len(ids) > service.RepriceMaxRows {
		return nil, errRepriceChanged
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var gid int64
	var hash string
	err = tx.QueryRowContext(ctx, `SELECT group_id,price_hash FROM usage_reprice_tasks WHERE id=$1 AND actor_id=$2 AND status='preview' AND expires_at>clock_timestamp() FOR UPDATE`, id, actor).Scan(&gid, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRepriceChanged
	}
	if err != nil {
		return nil, err
	}
	_, current, err := repriceGroup(ctx, tx, gid, true)
	if err != nil {
		return nil, err
	}
	if current != hash {
		return nil, errRepriceChanged
	}
	res, err := tx.ExecContext(ctx, `UPDATE usage_reprice_items SET status='pending' WHERE task_id=$1 AND usage_log_id=ANY($2::bigint[]) AND snapshot->>'category' IN ('eligible','review')`, id, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count != int64(len(ids)) {
		return nil, errRepriceChanged
	}
	t, err := readRepriceTask(tx.QueryRowContext(ctx, `UPDATE usage_reprice_tasks SET status='queued',confirmed_at=now(),total=$2 WHERE id=$1 RETURNING `+repriceTaskFields, id, count))
	if err != nil {
		return nil, err
	}
	return t, tx.Commit()
}

func (r *usageRepriceRepo) Cancel(ctx context.Context, actor, id int64) (*service.RepriceTask, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := readRepriceTask(tx.QueryRowContext(ctx, `UPDATE usage_reprice_tasks SET status='cancelled',cancelled_by=$2 WHERE id=$1 AND status IN ('queued','running') RETURNING `+repriceTaskFields, id, actor))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_reprice_items SET status='cancelled' WHERE task_id=$1 AND status='pending'`, id)
	if err != nil {
		return nil, err
	}
	return t, tx.Commit()
}
