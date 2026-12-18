package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

const RepriceMaxRows = 500

type UsageRepriceRepository interface {
	Preview(context.Context, RepriceFilter, int64, bool) (*RepriceTask, error)
	Confirm(context.Context, int64, int64, []int64) (*RepriceTask, error)
	Tasks(context.Context, int64) ([]RepriceTask, error)
	Task(context.Context, int64) (*RepriceTask, error)
	Cancel(context.Context, int64, int64) (*RepriceTask, error)
	Step(context.Context) (bool, error)
	SyncCaches(context.Context, func(RepriceItem, int64) error) error
	Refresh(context.Context, func(time.Time, time.Time) error) error
}

type UsageRepriceService struct {
	UsageRepriceRepository
	wheel   *TimingWheelService
	billing *BillingCacheService
	keys    *APIKeyService
	subs    *SubscriptionService
	cancel  context.CancelFunc
}

func ProvideUsageRepriceService(repo UsageRepriceRepository, wheel *TimingWheelService, b *BillingCacheService, keys *APIKeyService, subs *SubscriptionService, agg *DashboardAggregationService, dashboard *DashboardService, cfg *config.Config) *UsageRepriceService {
	if cfg != nil && cfg.RunMode == config.RunModeSimple {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &UsageRepriceService{
		UsageRepriceRepository: repo, wheel: wheel, billing: b, keys: keys, subs: subs, cancel: cancel,
	}
	wheel.ScheduleRecurring("usage_reprice", 3*time.Second, func() { s.run(ctx) })
	wheel.ScheduleRecurring("usage_reprice_refresh", 15*time.Second, func() {
		ctx, stop := context.WithTimeout(ctx, 90*time.Second)
		defer stop()
		err := repo.Refresh(ctx, func(start, end time.Time) error {
			if err := agg.recomputeRange(ctx, start, end); err != nil {
				return err
			}
			if dashboard.cache != nil {
				return dashboard.cache.DeleteDashboardStats(ctx)
			}
			return nil
		})
		if err != nil {
			slog.Warn("reprice dashboard refresh pending", "error", err)
		}
	})
	return s
}

func (s *UsageRepriceService) Stop() {
	if s == nil {
		return
	}
	s.cancel()
	s.wheel.Cancel("usage_reprice")
	s.wheel.Cancel("usage_reprice_refresh")
}

func (s *UsageRepriceService) run(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	for range 32 {
		more, err := s.Step(ctx)
		if err != nil {
			slog.Error("reprice worker", "error", err)
			break
		}
		if !more {
			break
		}
	}
	err := s.SyncCaches(ctx, func(i RepriceItem, gid int64) error {
		s.keys.InvalidateAuthCacheByUserID(ctx, i.UserID)
		var err error
		if i.SubscriptionID == nil {
			err = s.billing.InvalidateUserBalance(ctx, i.UserID)
			if overlay, ok := s.billing.userPlatformQuotaRepo.(platformAdjustmentReader); ok {
				err = errors.Join(err, overlay.InvalidateAdjustment(ctx, i.UserID, i.Platform))
			}
		} else {
			s.subs.InvalidateSubCacheSync(i.UserID, gid)
			err = s.billing.InvalidateSubscription(ctx, i.UserID, gid)
		}
		return errors.Join(err, s.billing.InvalidateAPIKeyRateLimit(ctx, i.KeyID))
	})
	if err != nil {
		slog.Warn("reprice cache invalidation pending", "error", err)
	}
}

// This overlay is only added at read time. Never feed it to the real-time
// Redis snapshot writer, which replaces all three base counters on flush.
type platformAdjustmentReader interface {
	PlatformAdjustment(context.Context, int64, string) (UserPlatformQuotaRecord, error)
	InvalidateAdjustment(context.Context, int64, string) error
}

func (s *BillingCacheService) platformAdjustment(ctx context.Context, uid int64, platform string, limited bool) UserPlatformQuotaRecord {
	if r, ok := s.userPlatformQuotaRepo.(platformAdjustmentReader); ok && limited {
		rec, err := r.PlatformAdjustment(ctx, uid, platform)
		if err != nil {
			slog.Warn("quota adjustment lookup failed", "error", err)
			return UserPlatformQuotaRecord{}
		}
		now := time.Now()
		if quotaWindowExpired(rec.DailyWindowStart, timezone.StartOfDay(now)) {
			rec.DailyUsageUSD = 0
		}
		if quotaWindowExpired(rec.WeeklyWindowStart, timezone.StartOfWeek(now)) {
			rec.WeeklyUsageUSD = 0
		}
		if monthlyQuotaWindowExpired(rec.MonthlyWindowStart, now) {
			rec.MonthlyUsageUSD = 0
		}
		return rec
	}
	return UserPlatformQuotaRecord{}
}
