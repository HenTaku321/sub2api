package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

type dubiasRepo struct{ db *sql.DB }

func NewDubiasRepository(db *sql.DB) service.DubiasRepository { return &dubiasRepo{db} }

const dubiasPlanCols = `p.id,p.account_id,p.model_id,p.cron_expression,p.enabled,p.use_codex,p.fingerprint_warmup,p.fingerprint_concurrent,p.max_results,p.next_run_at,p.last_scored,p.effect_prompt`

func readDubiasPlan(row scannable, extra ...any) (service.DubiasPlan, error) {
	var p service.DubiasPlan
	var baseline []byte
	args := []any{&p.ID, &p.AccountID, &p.ModelID, &p.Cron, &p.Enabled, &p.UseCodex, &p.Warmup, &p.Concurrent, &p.MaxResults, &p.NextRun, &baseline, &p.EffectPrompt}
	if err := row.Scan(append(args, extra...)...); err != nil {
		return p, err
	}
	if baseline != nil {
		if err := json.Unmarshal(baseline, &p.LastScored); err != nil {
			return p, err
		}
	}
	return p, nil
}
func (r *dubiasRepo) List(ctx context.Context, search string, page, size int, effects bool) ([]service.DubiasPlan, int64, error) {
	const filter = ` FROM dubias_plans p JOIN accounts a ON a.id=p.account_id WHERE a.deleted_at IS NULL AND (p.effect_prompt IS NOT NULL)=$2 AND ($1='' OR a.name ILIKE '%'||$1||'%' OR p.model_id ILIKE '%'||$1||'%')`
	var total int64
	if err := r.db.QueryRowContext(ctx, "SELECT count(*)"+filter, search, effects).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, "SELECT "+dubiasPlanCols+`,a.name,a.platform,p.queued_at IS NOT NULL,COALESCE(p.lease_until>now(),false),p.latest`+filter+` ORDER BY p.id DESC LIMIT $3 OFFSET $4`, search, effects, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	plans := []service.DubiasPlan{}
	for rows.Next() {
		var latest []byte
		var name, platform string
		var queued, running bool
		p, err := readDubiasPlan(rows, &name, &platform, &queued, &running, &latest)
		if err != nil {
			return nil, 0, err
		}
		p.AccountName = name
		p.Platform = platform
		p.Queued = queued
		p.Running = running
		if latest != nil {
			if err = json.Unmarshal(latest, &p.Latest); err != nil {
				return nil, 0, err
			}
		}
		plans = append(plans, p)
	}
	return plans, total, rows.Err()
}
func (r *dubiasRepo) Create(ctx context.Context, ids []int64, model string, o service.DubiasOptions, next time.Time) error {
	// A conflict fails the entire batch. Never silently overwrite an existing schedule.
	_, err := r.db.ExecContext(ctx, `INSERT INTO dubias_plans(account_id,model_id,cron_expression,enabled,use_codex,fingerprint_warmup,fingerprint_concurrent,max_results,next_run_at,effect_prompt)
 SELECT id,$2,$3,$4,$5,$6,$7,$8,$9,$10 FROM unnest($1::bigint[]) AS t(id) ORDER BY id`, pq.Array(ids), model, o.Cron, o.Enabled, o.UseCodex, o.Warmup, o.Concurrent, o.MaxResults, next, o.EffectPrompt)
	var conflict interface{ SQLState() string }
	if errors.As(err, &conflict) && conflict.SQLState() == "23505" {
		return service.ErrDubiasConflict
	}
	return err
}
func dubiasChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return service.ErrDubiasConflict
	}
	return err
}

const dubiasIdle = ` AND queued_at IS NULL AND (lease_until IS NULL OR lease_until<=now())`

func (r *dubiasRepo) Update(ctx context.Context, id int64, o service.DubiasOptions, next time.Time) error {
	return dubiasChanged(r.db.ExecContext(ctx, `UPDATE dubias_plans SET cron_expression=$2,enabled=$3,use_codex=$4,fingerprint_warmup=$5,fingerprint_concurrent=$6,max_results=$7,next_run_at=$8,effect_prompt=$9 WHERE id=$1 AND (effect_prompt IS NULL)=($9::text IS NULL)`+dubiasIdle, id, o.Cron, o.Enabled, o.UseCodex, o.Warmup, o.Concurrent, o.MaxResults, next, o.EffectPrompt))
}
func (r *dubiasRepo) Delete(ctx context.Context, id int64) error {
	return dubiasChanged(r.db.ExecContext(ctx, `DELETE FROM dubias_plans WHERE id=$1`+dubiasIdle, id))
}
func (r *dubiasRepo) Queue(ctx context.Context, id int64) error {
	return dubiasChanged(r.db.ExecContext(ctx, `UPDATE dubias_plans SET queued_at=now() WHERE id=$1`+dubiasIdle, id))
}
func (r *dubiasRepo) History(ctx context.Context, id int64, page, size int) ([]service.DubiasRun, int64, error) {
	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM dubias_results WHERE plan_id=$1`, id).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT result FROM dubias_results WHERE plan_id=$1 ORDER BY id DESC LIMIT $2 OFFSET $3`, id, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	runs := []service.DubiasRun{}
	for rows.Next() {
		var result []byte
		var run service.DubiasRun
		if err := rows.Scan(&result); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal(result, &run); err != nil {
			return nil, 0, err
		}
		runs = append(runs, run)
	}
	return runs, total, rows.Err()
}
func (r *dubiasRepo) Claim(ctx context.Context) (*service.DubiasPlan, error) {
	lease := uuid.NewString()
	var accountName string
	// The lease covers the 25 minute deadline and the final transaction. Only the
	// holder of this exact lease can commit after a crash or restart.
	p, err := readDubiasPlan(r.db.QueryRowContext(ctx, `WITH due AS (
 SELECT p.id,a.name AS account_name FROM dubias_plans p JOIN accounts a ON a.id=p.account_id AND a.deleted_at IS NULL
 WHERE (p.queued_at IS NOT NULL OR (p.enabled AND p.next_run_at<=now()))
 AND (p.lease_until IS NULL OR p.lease_until<=now())
 ORDER BY p.queued_at NULLS LAST,p.next_run_at,p.id LIMIT 1 FOR UPDATE OF p SKIP LOCKED)
 UPDATE dubias_plans p SET lease_id=$1,lease_until=now()+interval '26 minutes',queued_at=NULL
 FROM due WHERE p.id=due.id RETURNING `+dubiasPlanCols+`,due.account_name`, lease), &accountName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Lease = lease
	p.AccountName = accountName
	return &p, nil
}
func (r *dubiasRepo) Finish(ctx context.Context, p *service.DubiasPlan, run service.DubiasRun, next time.Time) error {
	data, err := json.Marshal(run)
	if err != nil {
		return err
	}
	// Do not duplicate generated documents in the polling/list snapshot.
	latest := data
	if run.EffectPrompt != nil || run.Effect != nil {
		run.EffectPrompt = nil
		run.Effect = nil
		latest, err = json.Marshal(run)
		if err != nil {
			return err
		}
	}
	baseline, err := json.Marshal(p.LastScored)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = dubiasChanged(tx.ExecContext(ctx, `UPDATE dubias_plans SET lease_id=NULL,lease_until=NULL,next_run_at=$3,latest=$4,last_scored=$5 WHERE id=$1 AND lease_id=$2`, p.ID, p.Lease, next, string(latest), string(baseline))); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO dubias_results(plan_id,result) VALUES($1,$2)`, p.ID, string(data)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM dubias_results WHERE id IN (SELECT id FROM dubias_results WHERE plan_id=$1 ORDER BY id DESC OFFSET $2)`, p.ID, p.MaxResults); err != nil {
		return err
	}
	return tx.Commit()
}
