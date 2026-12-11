package service

import (
	"context"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
)

type TrafficAccount struct {
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	Deleted     bool   `json:"deleted"`
	traffic.Bytes
}
type TrafficRepository interface {
	traffic.Store
	Metadata(context.Context) (traffic.Metadata, error)
	BatchAccounts(context.Context, []int64, string) (map[int64]TrafficAccountWindow, error)
	Totals(context.Context, string) (TrafficTotals, error)
	Sum(context.Context, string, string) (traffic.Bytes, error)
	Daily(context.Context, string, string) (map[string]traffic.Bytes, error)
	Accounts(context.Context, string, string, string, int, int) ([]TrafficAccount, int, error)
}

type TrafficService struct{ repo TrafficRepository }

func NewTrafficService(repo TrafficRepository) *TrafficService { return &TrafficService{repo: repo} }

type TrafficSummary struct {
	traffic.Metadata
	TrafficTotals
}
type TrafficTotals struct {
	TotalBytes traffic.Bytes `json:"total_bytes"`
	TodayBytes traffic.Bytes `json:"today_bytes"`
	MonthBytes traffic.Bytes `json:"month_bytes"`
}
type TrafficPoint struct {
	Date  string         `json:"date"`
	Bytes *traffic.Bytes `json:"bytes"` // nil means before collection began, not zero usage.
}
type TrafficTrend struct {
	traffic.Metadata
	StartDate string         `json:"start_date"`
	EndDate   string         `json:"end_date"`
	Points    []TrafficPoint `json:"points"`
}
type TrafficAccounts struct {
	traffic.Metadata
	Items    []TrafficAccount `json:"items"`
	Total    int              `json:"total"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
}

func (s *TrafficService) Summary(ctx context.Context) (*TrafficSummary, error) {
	meta, err := s.repo.Metadata(ctx)
	if err != nil {
		return nil, err
	}
	totals, err := s.repo.Totals(ctx, meta.Today)
	if err != nil {
		return nil, err
	}
	return &TrafficSummary{Metadata: meta, TrafficTotals: totals}, nil
}

func TrafficDateRange(meta traffic.Metadata, start, end string) (time.Time, time.Time, error) {
	loc, err := time.LoadLocation(meta.Timezone)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if end == "" {
		end = meta.Today
	}
	e, err := time.ParseInLocation(time.DateOnly, end, loc)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid end_date")
	}
	if start == "" {
		start = e.AddDate(0, 0, -29).Format(time.DateOnly)
	}
	b, err := time.ParseInLocation(time.DateOnly, start, loc)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid start_date")
	}
	if e.Before(b) || e.After(b.AddDate(0, 0, 365)) || end > meta.Today {
		return time.Time{}, time.Time{}, fmt.Errorf("date range must be between 1 and 366 days and not in the future")
	}
	return b, e, nil
}
func (s *TrafficService) Metadata(ctx context.Context) (traffic.Metadata, error) {
	return s.repo.Metadata(ctx)
}
func (s *TrafficService) Trend(ctx context.Context, meta traffic.Metadata, start, end time.Time) (*TrafficTrend, error) {
	b, e := start.Format(time.DateOnly), end.Format(time.DateOnly)
	values, err := s.repo.Daily(ctx, b, e)
	if err != nil {
		return nil, err
	}
	loc, _ := time.LoadLocation(meta.Timezone)
	first := meta.StartedAt.In(loc).Format(time.DateOnly)
	result := &TrafficTrend{Metadata: meta, StartDate: b, EndDate: e, Points: make([]TrafficPoint, 0)}
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		point := TrafficPoint{Date: date}
		if date >= first {
			value := values[date]
			point.Bytes = &value
		}
		result.Points = append(result.Points, point)
	}
	return result, nil
}
func (s *TrafficService) Accounts(ctx context.Context, meta traffic.Metadata, start, end time.Time, search string, page, size int) (*TrafficAccounts, error) {
	items, total, err := s.repo.Accounts(ctx, start.Format(time.DateOnly), end.Format(time.DateOnly), search, page, size)
	if err != nil {
		return nil, err
	}
	return &TrafficAccounts{Metadata: meta, Items: items, Total: total, Page: page, PageSize: size}, nil
}

func (s *OpenAIGatewayService) trafficCollector() *traffic.Collector {
	if s != nil {
		if source, ok := s.httpUpstream.(interface{ TrafficCollector() *traffic.Collector }); ok {
			return source.TrafficCollector()
		}
	}
	return nil
}
func (s *OpenAIGatewayService) upstreamTrafficContext(ctx context.Context, accountID int64) context.Context {
	return traffic.WithCounter(ctx, s.trafficCollector().Upstream(accountID))
}

// Account columns read only the visible IDs, over the current calendar month.
type TrafficAccountWindow struct {
	TodayBytes traffic.Bytes `json:"today_bytes"`
	MonthBytes traffic.Bytes `json:"month_bytes"`
	Stale      bool          `json:"stale"`
}
type TrafficAccountBatch struct {
	traffic.Metadata
	Accounts map[int64]TrafficAccountWindow `json:"accounts"`
}

func (s *TrafficService) BatchAccounts(ctx context.Context, ids []int64) (*TrafficAccountBatch, error) {
	meta, err := s.repo.Metadata(ctx)
	if err != nil {
		return nil, err
	}
	accounts, err := s.repo.BatchAccounts(ctx, ids, meta.Today)
	if err != nil {
		return nil, err
	}
	// A historical global warning does not implicate every account. However,
	// when no collector has flushed recently, even a measured zero is uncertain.
	if meta.CollectionDelayed(time.Now()) {
		for id, window := range accounts {
			window.Stale = true
			accounts[id] = window
		}
	}
	return &TrafficAccountBatch{Metadata: meta, Accounts: accounts}, nil
}
