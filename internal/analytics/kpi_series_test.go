package analytics

import (
	"context"
	"testing"
	"time"
)

func TestKpiSeriesMatchesStatsPerBucket(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)
	q.Unit = UnitHour

	series, err := d.svc.kpiSeries(context.Background(), q)
	if err != nil {
		t.Fatalf("kpiSeries: %v", err)
	}
	if len(series) != 24 {
		t.Fatalf("points = %d, want 24", len(series))
	}

	byHour := make(map[int]KpiSeriesPoint, len(series))
	for _, p := range series {
		byHour[time.UnixMilli(p.T).In(time.UTC).Hour()] = p
	}
	want := map[int]struct {
		pageviews, visitors, visits, bounces, totaltime int64
	}{
		9:  {2, 1, 1, 0, 600},
		10: {3, 2, 2, 1, 360},
		11: {1, 1, 1, 1, 0},
		12: {0, 0, 0, 0, 0},
	}
	for hour, w := range want {
		p := byHour[hour]
		if p.Pageviews != w.pageviews || p.Visitors != w.visitors || p.Visits != w.visits ||
			p.Bounces != w.bounces || p.TotalTime != w.totaltime {
			t.Errorf("hour %d = %+v, want %+v", hour, p, w)
		}
	}

	// Totals across buckets agree with Stats for this dataset because no visit
	// spans an hour boundary.
	stats, err := d.svc.Stats(context.Background(), q, false)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	var got Totals
	for _, p := range series {
		got.Pageviews += p.Pageviews
		got.Visits += p.Visits
		got.Bounces += p.Bounces
		got.TotalTime += p.TotalTime
	}
	if got.Pageviews != stats.Pageviews || got.Visits != stats.Visits ||
		got.Bounces != stats.Bounces || got.TotalTime != stats.TotalTime {
		t.Errorf("series totals = %+v, stats = %+v", got, stats.Totals)
	}
}

func TestKpiSeriesAppliesFilters(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)
	q.Unit = UnitHour
	q.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}}

	series, err := d.svc.kpiSeries(context.Background(), q)
	if err != nil {
		t.Fatalf("kpiSeries: %v", err)
	}
	var pageviews, visits int64
	for _, p := range series {
		pageviews += p.Pageviews
		visits += p.Visits
	}
	if pageviews != 5 || visits != 3 {
		t.Fatalf("filtered pageviews/visits = %d/%d, want 5/3", pageviews, visits)
	}
	// The 9 and 11 o'clock buckets are each one Chrome visitor.
	if p := series[9]; p.Visitors != 1 || p.Pageviews != 2 {
		t.Errorf("hour 9 = %+v", p)
	}
	if p := series[11]; p.Visitors != 1 || p.Pageviews != 1 {
		t.Errorf("hour 11 = %+v", p)
	}
}
