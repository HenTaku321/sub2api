package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// One record per transaction, grouped in user order. Progress and money commit
// together. A crash releases the row lock and the next worker resumes the task.
func (r *usageRepriceRepo) Step(ctx context.Context) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int64
	var raw []byte
	var hash string
	err = tx.QueryRowContext(ctx, `SELECT id,filters,price_hash FROM usage_reprice_tasks WHERE status IN ('queued','running') AND next_run<=now() ORDER BY next_run,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &raw, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var f service.RepriceFilter
	if err = json.Unmarshal(raw, &f); err != nil {
		return false, err
	}
	g, current, err := repriceGroup(ctx, tx, f.GroupID, true)
	if err != nil && !errors.Is(err, errRepriceChanged) {
		return false, err
	}
	if current != hash || g == nil {
		_, err = tx.ExecContext(ctx, `UPDATE usage_reprice_tasks SET status='failed',error_code='price_changed' WHERE id=$1`, id)
		if err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var logID int64
	var item service.RepriceItem
	err = tx.QueryRowContext(ctx, `SELECT usage_log_id,snapshot FROM usage_reprice_items WHERE task_id=$1 AND status='pending' ORDER BY user_id,usage_log_id LIMIT 1`, id).Scan(&logID, &raw)
	if err != nil {
		return false, err
	}
	if err = json.Unmarshal(raw, &item); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "SAVEPOINT reprice_item"); err != nil {
		return false, err
	}
	amount, reason, err := r.apply(ctx, tx, g, f, id, item)
	if err != nil {
		slog.ErrorContext(ctx, "usage reprice failed", "task_id", id, "usage_id", logID, "error", err)
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT reprice_item"); err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage_reprice_tasks SET attempts=attempts+1,status=CASE WHEN attempts>=2 THEN 'failed' ELSE 'running' END,error_code='write_failed',next_run=now()+interval '10 seconds' WHERE id=$1`, id)
		if err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	status := "applied"
	applied := 1
	if reason != "" {
		status = "skipped"
		applied = 0
	}
	if _, err = tx.ExecContext(ctx, `UPDATE usage_reprice_items SET status=$3,reason=$4 WHERE task_id=$1 AND usage_log_id=$2`, id, logID, status, reason); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_reprice_tasks SET applied=applied+$2,skipped=skipped+(1-$2),amount=amount+$3,
 status=CASE WHEN applied+skipped+1=total THEN 'completed' ELSE 'running' END,
 attempts=0,error_code='',refresh_pending=refresh_pending OR $2=1,next_run=now() WHERE id=$1`, id, applied, amount)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (r *usageRepriceRepo) apply(ctx context.Context, tx *sql.Tx, g *service.Group, f service.RepriceFilter, taskID int64, snapshot service.RepriceItem) (float64, string, error) {
	l, err := scanUsageLog(tx.QueryRowContext(ctx, "SELECT "+usageLogSelectColumns+" FROM usage_logs WHERE id=$1 AND group_id=$2 FOR UPDATE", snapshot.ID, g.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "changed", nil
	}
	if err != nil {
		return 0, "", err
	}
	item, err := r.quote(ctx, tx, g, f, l, true)
	if err != nil {
		return 0, "", err
	}
	if item.Category == "skipped" {
		return 0, item.Reason, nil
	}
	if item.Digest != snapshot.Digest || item.Category != snapshot.Category || item.Platform != snapshot.Platform || item.AccountQuota != snapshot.AccountQuota {
		return 0, "changed", nil
	}
	// An elapsed window can disappear while the task waits. Never add a
	// newly enabled deduction that was absent from the confirmed preview.
	for _, effect := range item.Effects {
		if !slices.Contains(snapshot.Effects, effect) {
			return 0, "changed", nil
		}
	}
	effects, err := json.Marshal(item.Effects)
	if err != nil {
		return 0, "", err
	}
	c := item.Cost
	amount := c.ActualCost
	res, err := tx.ExecContext(ctx, `INSERT INTO usage_reprice_ledger(usage_log_id,request_id,api_key_id,task_id,user_id,amount,effects) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, l.ID, l.RequestID, l.APIKeyID, taskID, l.UserID, amount, string(effects))
	if err != nil {
		return 0, "", err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return 0, "", err
	}
	if count == 0 {
		return 0, "duplicate", nil
	}
	if err = applyRepriceEffects(ctx, tx, item); err != nil {
		return 0, "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_logs SET input_cost=$2,output_cost=$3,cache_creation_cost=$4,cache_read_cost=$5,total_cost=$6,actual_cost=$7,account_stats_cost=$8,long_context_billing_applied=$9,billing_mode='token',billing_context=COALESCE(billing_context,'{}'::jsonb)||jsonb_build_object('reprice_model',$10::text,'reprice_task',$11::bigint) WHERE id=$1`, l.ID, c.InputCost, c.OutputCost, c.CacheCreationCost, c.CacheReadCost, c.TotalCost, c.ActualCost, item.Stats, c.LongContextBillingApplied, item.Model, taskID)
	return amount, "", err
}

func applyRepriceEffects(ctx context.Context, tx *sql.Tx, i service.RepriceItem) error {
	has := func(s string) bool { return slices.Contains(i.Effects, s) }
	amount := i.Cost.ActualCost
	inc := func(s string) float64 {
		if has(s) {
			return amount
		}
		return 0
	}
	if i.SubscriptionID != nil {
		_, err := tx.ExecContext(ctx, `UPDATE user_subscriptions SET daily_usage_usd=daily_usage_usd+$2,weekly_usage_usd=weekly_usage_usd+$3,monthly_usage_usd=monthly_usage_usd+$4,updated_at=now() WHERE id=$1`, *i.SubscriptionID, inc("sub_day"), inc("sub_week"), inc("sub_month"))
		if err != nil {
			return err
		}
	} else {
		after, _, err := deductUsageBillingBalance(ctx, tx, i.UserID, amount)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE usage_reprice_ledger SET balance_after=$2 WHERE usage_log_id=$1`, i.ID, after); err != nil {
			return err
		}
	}
	if has("key_total") {
		if _, err := incrementUsageBillingAPIKeyQuota(ctx, tx, i.KeyID, amount); err != nil {
			return err
		}
	}
	if has("key_5h") || has("key_1d") || has("key_7d") {
		_, err := tx.ExecContext(ctx, `UPDATE api_keys SET usage_5h=usage_5h+$2,usage_1d=usage_1d+$3,usage_7d=usage_7d+$4,updated_at=now() WHERE id=$1`, i.KeyID, inc("key_5h"), inc("key_1d"), inc("key_7d"))
		if err != nil {
			return err
		}
	}
	if has("account_total") {
		_, err := tx.ExecContext(ctx, `UPDATE accounts SET extra=(`+accountQuotaTotalIncrementExpr+`
   || CASE WHEN $3 THEN jsonb_build_object('quota_daily_used',COALESCE((extra->>'quota_daily_used')::numeric,0)+$1) ELSE '{}'::jsonb END
   || CASE WHEN $4 THEN jsonb_build_object('quota_weekly_used',COALESCE((extra->>'quota_weekly_used')::numeric,0)+$1) ELSE '{}'::jsonb END),updated_at=now() WHERE id=$2`, i.AccountQuota, i.AccountID, has("account_day"), has("account_week"))
		if err != nil {
			return err
		}
		if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &i.AccountID, nil, nil); err != nil {
			return err
		}
	}
	if has("platform_day") || has("platform_week") || has("platform_month") {
		_, err := tx.ExecContext(ctx, `INSERT INTO usage_reprice_platform(quota_id,period,window_start,amount)
    SELECT q.id,w.period,w.start_at,$3 FROM user_platform_quotas q CROSS JOIN LATERAL
    (VALUES ('day',q.daily_window_start,$4::boolean),('week',q.weekly_window_start,$5::boolean),('month',q.monthly_window_start,$6::boolean)) w(period,start_at,active)
    WHERE user_id=$1 AND platform=$2 AND deleted_at IS NULL AND w.active
    ON CONFLICT(quota_id,period,window_start) DO UPDATE SET amount=usage_reprice_platform.amount+EXCLUDED.amount`, i.UserID, i.Platform, amount, has("platform_day"), has("platform_week"), has("platform_month"))
		if err != nil {
			return err
		}
	}
	return nil
}

// A durable invalidation queue closes the crash gap between COMMIT and Redis.
func (r *usageRepriceRepo) SyncCaches(ctx context.Context, sync func(service.RepriceItem, int64) error) error {
	rows, err := r.db.QueryContext(ctx, `SELECT i.snapshot,t.group_id FROM usage_reprice_ledger l JOIN usage_reprice_items i USING(task_id,usage_log_id) JOIN usage_reprice_tasks t ON t.id=l.task_id WHERE NOT l.cache_synced ORDER BY l.usage_log_id LIMIT 64`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type entry struct {
		item service.RepriceItem
		gid  int64
	}
	var batch []entry
	for rows.Next() {
		var e entry
		var raw []byte
		if err = rows.Scan(&raw, &e.gid); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &e.item); err != nil {
			return err
		}
		batch = append(batch, e)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, e := range batch {
		if err = sync(e.item, e.gid); err != nil {
			return err
		}
		if _, err = r.db.ExecContext(ctx, "UPDATE usage_reprice_ledger SET cache_synced=true WHERE usage_log_id=$1", e.item.ID); err != nil {
			return err
		}
	}
	return nil
}

func (r *usageRepriceRepo) Refresh(ctx context.Context, refresh func(time.Time, time.Time) error) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM usage_reprice_tasks WHERE id IN (SELECT id FROM usage_reprice_tasks WHERE status='preview' AND expires_at<now() LIMIT 100 FOR UPDATE SKIP LOCKED)`); err != nil {
		return err
	}
	var id int64
	var start, end time.Time
	err := r.db.QueryRowContext(ctx, `WITH work AS (UPDATE usage_reprice_tasks SET refresh_after=now()+interval '2 minutes' WHERE id=(SELECT id FROM usage_reprice_tasks WHERE refresh_pending AND status IN ('completed','cancelled','failed') AND refresh_after<=now() ORDER BY refresh_after LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id)
 SELECT task_id,min((snapshot->>'created_at')::timestamptz),max((snapshot->>'created_at')::timestamptz) FROM usage_reprice_items JOIN work ON work.id=task_id WHERE status='applied' GROUP BY task_id`).Scan(&id, &start, &end)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = refresh(start, end.Add(time.Microsecond)); err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE usage_reprice_tasks SET refresh_pending=false WHERE id=$1", id)
	return err
}
