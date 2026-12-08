package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/traffic"
)

func TestTrafficDateRange(t *testing.T) {
	meta := traffic.Metadata{Timezone: "America/New_York", Today: "2026-12-08"}
	start, end, err := TrafficDateRange(meta, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if start.Format(time.DateOnly) != "2026-11-09" || end.Format(time.DateOnly) != meta.Today {
		t.Fatal("default range must be 30 calendar days")
	}
	// Includes the DST change, without assuming each local day is 24 hours.
	start, end, err = TrafficDateRange(meta, "2026-10-31", "2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	days := 0
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days++
	}
	if days != 3 {
		t.Fatal("DST day lost")
	}
	for _, pair := range [][2]string{{"2026-02-30", "2026-12-08"}, {"2026-12-08", "2026-12-07"}, {"2025-01-01", "2026-12-08"}, {"2026-12-08", "2026-12-09"}} {
		if _, _, err = TrafficDateRange(meta, pair[0], pair[1]); err == nil {
			t.Fatalf("accepted invalid range %v", pair)
		}
	}
}

type trafficHistoryRepository struct {
	TrafficRepository
	values map[string]traffic.Bytes
}

func (r trafficHistoryRepository) Daily(context.Context, string, string) (map[string]traffic.Bytes, error) {
	return r.values, nil
}

func TestTrafficTrendDistinguishesMissingHistoryAndZero(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	meta := traffic.Metadata{
		Timezone: loc.String(), Today: "2026-11-03",
		StartedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, loc),
	}
	svc := NewTrafficService(trafficHistoryRepository{values: map[string]traffic.Bytes{
		"2026-11-01": {ClientReceived: 17, UpstreamSent: 13},
	}})
	start, end, err := TrafficDateRange(meta, "2026-10-31", "2026-11-03")
	if err != nil {
		t.Fatal(err)
	}
	trend, err := svc.Trend(context.Background(), meta, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(trend.Points) != 4 || trend.Points[0].Bytes != nil {
		t.Fatalf("missing history must remain null: %+v", trend.Points)
	}
	if trend.Points[1].Bytes == nil || trend.Points[1].Bytes.ClientReceived != 17 {
		t.Fatal("first collection day must contain its partial totals")
	}
	for _, point := range trend.Points[2:] {
		if point.Bytes == nil || *point.Bytes != (traffic.Bytes{}) {
			t.Fatal("days after collection began must be zero rather than absent")
		}
	}
}
