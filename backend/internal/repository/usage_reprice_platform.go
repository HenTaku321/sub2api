package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Keep the adjustment separate from the absolute Redis usage snapshot. Cache
// even a zero adjustment so limited users do not hit PostgreSQL on every call.
type adjustedQuotaRepo struct {
	service.UserPlatformQuotaRepository
	db    *sql.DB
	redis *redis.Client
}

func ProvideUserPlatformQuotaAdapter(repo UserPlatformQuotaRepository, db *sql.DB, rdb *redis.Client) service.UserPlatformQuotaRepository {
	return &adjustedQuotaRepo{NewUserPlatformQuotaServiceAdapter(repo), db, rdb}
}

func adjustmentKey(uid int64, platform string) string {
	return fmt.Sprintf("billing:reprice:%d:%s", uid, platform)
}

func (r *adjustedQuotaRepo) InvalidateAdjustment(ctx context.Context, uid int64, platform string) error {
	if r.redis == nil {
		return nil
	}
	return r.redis.Del(ctx, adjustmentKey(uid, platform)).Err()
}

func (r *adjustedQuotaRepo) PlatformAdjustment(ctx context.Context, uid int64, platform string) (service.UserPlatformQuotaRecord, error) {
	var out service.UserPlatformQuotaRecord
	key := adjustmentKey(uid, platform)
	if r.redis != nil {
		if raw, err := r.redis.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(raw, &out) == nil {
			return out, nil
		}
	}
	out, err := r.load(ctx, uid, platform)
	if err == nil && r.redis != nil {
		if raw, e := json.Marshal(out); e == nil {
			r.redis.SetNX(ctx, key, raw, 30*time.Second)
		}
	}
	return out, err
}

func (r *adjustedQuotaRepo) load(ctx context.Context, uid int64, platform string) (service.UserPlatformQuotaRecord, error) {
	var out service.UserPlatformQuotaRecord
	// Redis stores starts at second precision, the DB may still have microseconds.
	err := r.db.QueryRowContext(ctx, `SELECT q.daily_window_start,q.weekly_window_start,q.monthly_window_start,
 COALESCE(sum(p.amount) FILTER (WHERE p.period='day' AND date_trunc('second',p.window_start)=date_trunc('second',q.daily_window_start)),0),
 COALESCE(sum(p.amount) FILTER (WHERE p.period='week' AND date_trunc('second',p.window_start)=date_trunc('second',q.weekly_window_start)),0),
 COALESCE(sum(p.amount) FILTER (WHERE p.period='month' AND date_trunc('second',p.window_start)=date_trunc('second',q.monthly_window_start)),0)
 FROM user_platform_quotas q LEFT JOIN usage_reprice_platform p ON p.quota_id=q.id WHERE q.user_id=$1 AND q.platform=$2 AND q.deleted_at IS NULL GROUP BY q.id`, uid, platform).Scan(&out.DailyWindowStart, &out.WeeklyWindowStart, &out.MonthlyWindowStart, &out.DailyUsageUSD, &out.WeeklyUsageUSD, &out.MonthlyUsageUSD)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	return out, err
}

func (r *adjustedQuotaRepo) ListByUser(ctx context.Context, uid int64) ([]service.UserPlatformQuotaRecord, error) {
	rows, err := r.UserPlatformQuotaRepository.ListByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		d, err := r.load(ctx, uid, rows[i].Platform)
		if err != nil {
			return nil, err
		}
		rows[i].DailyUsageUSD += d.DailyUsageUSD
		rows[i].WeeklyUsageUSD += d.WeeklyUsageUSD
		rows[i].MonthlyUsageUSD += d.MonthlyUsageUSD
	}
	return rows, nil
}

func (r *adjustedQuotaRepo) ResetExpiredWindow(ctx context.Context, uid int64, p, w string, t time.Time) error {
	if err := r.UserPlatformQuotaRepository.ResetExpiredWindow(ctx, uid, p, w, t); err != nil {
		return err
	}
	_ = r.InvalidateAdjustment(ctx, uid, p)
	return nil
}

func (r *adjustedQuotaRepo) UpsertForUser(ctx context.Context, uid int64, items []service.UserPlatformQuotaRecord) error {
	if err := r.UserPlatformQuotaRepository.UpsertForUser(ctx, uid, items); err != nil {
		return err
	}
	for _, item := range items {
		_ = r.InvalidateAdjustment(ctx, uid, item.Platform)
	}
	return nil
}
