package analytics

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestOverviewMatchesDedicatedEndpoints(t *testing.T) {
	cases := []struct {
		name     string
		timezone string
		mutate   func(*Query)
	}{
		{name: "plain", timezone: "UTC"},
		{name: "compare", timezone: "UTC", mutate: func(q *Query) { q.Unit = UnitHour }},
		{name: "filters and search", timezone: "Asia/Shanghai", mutate: func(q *Query) {
			q.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}}
			q.Search = "blog"
		}},
		{name: "multiple filters", timezone: "UTC", mutate: func(q *Query) {
			q.Filters = []Filter{
				{Field: "country", Op: "in", Value: "CN,US"},
				{Field: "path", Op: "contains", Value: "blog"},
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newDataset(t, tc.timezone, baseDay.Add(12*time.Hour))
			q := d.dayQuery(10)
			if q.Unit == "" {
				q.Unit = UnitDay
			}
			if tc.mutate != nil {
				tc.mutate(&q)
			}
			ctx := context.Background()

			got, err := d.svc.Overview(ctx, q, true)
			if err != nil {
				t.Fatalf("Overview: %v", err)
			}

			wantStats, err := d.svc.Stats(ctx, q, true)
			if err != nil {
				t.Fatalf("Stats: %v", err)
			}
			if !reflect.DeepEqual(got.Stats, wantStats) {
				t.Fatalf("stats = %+v, want %+v", got.Stats, wantStats)
			}

			wantSeries, err := d.svc.PageviewsWithCompare(ctx, q, true)
			if err != nil {
				t.Fatalf("Pageviews: %v", err)
			}
			if !reflect.DeepEqual(got.Pageviews, wantSeries) {
				t.Fatalf("pageviews = %+v, want %+v", got.Pageviews, wantSeries)
			}
			if len(got.KpiSeries) != len(wantSeries.Series) {
				t.Fatalf("kpiSeries points = %d, want %d", len(got.KpiSeries), len(wantSeries.Series))
			}
			var seriesTotals Totals
			for _, p := range got.KpiSeries {
				seriesTotals.Pageviews += p.Pageviews
				seriesTotals.Visits += p.Visits
				seriesTotals.Bounces += p.Bounces
				seriesTotals.TotalTime += p.TotalTime
			}
			if seriesTotals.Pageviews != got.Stats.Pageviews || seriesTotals.Visits != got.Stats.Visits ||
				seriesTotals.Bounces != got.Stats.Bounces || seriesTotals.TotalTime != got.Stats.TotalTime {
				t.Errorf("kpiSeries totals = %+v, stats = %+v", seriesTotals, got.Stats.Totals)
			}

			if len(got.Metrics) != len(OverviewMetricTypes) {
				t.Fatalf("metrics keys = %d, want %d", len(got.Metrics), len(OverviewMetricTypes))
			}
			for _, typ := range OverviewMetricTypes {
				want, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: typ, Limit: overviewMetricLimit, Search: q.Search})
				if err != nil {
					t.Fatalf("Metrics(%s): %v", typ, err)
				}
				if !reflect.DeepEqual(got.Metrics[typ], want) {
					t.Errorf("metrics[%s] = %+v, want %+v", typ, got.Metrics[typ], want)
				}
			}

			wantCountries, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "country", Limit: overviewCountryLimit, Search: q.Search})
			if err != nil {
				t.Fatalf("Metrics(country, 100): %v", err)
			}
			if !reflect.DeepEqual(got.Countries, wantCountries) {
				t.Fatalf("countries = %+v, want %+v", got.Countries, wantCountries)
			}
			if len(got.Metrics["country"]) > overviewMetricLimit {
				t.Fatalf("country card has %d rows, want at most %d", len(got.Metrics["country"]), overviewMetricLimit)
			}
		})
	}
}

func TestOverviewEmptyData(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(13) // no events on day 13
	ctx := context.Background()

	got, err := d.svc.Overview(ctx, q, true)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if got.Stats.Pageviews != 0 || got.Stats.Visitors != 0 || got.Stats.Comparison == nil {
		t.Fatalf("stats = %+v", got.Stats)
	}
	if got.Pageviews == nil || len(got.Pageviews.Series) == 0 {
		t.Fatalf("pageviews = %+v", got.Pageviews)
	}
	for _, point := range got.Pageviews.Series {
		if point.Pageviews != 0 || point.Sessions != 0 {
			t.Fatalf("series point = %+v, want zero", point)
		}
	}
	if got.Countries == nil || len(got.Countries) != 0 {
		t.Fatalf("countries = %#v, want empty non-nil slice", got.Countries)
	}
	for _, typ := range OverviewMetricTypes {
		values, ok := got.Metrics[typ]
		if !ok || values == nil || len(values) != 0 {
			t.Errorf("metrics[%s] = %#v (present %v), want empty non-nil slice", typ, values, ok)
		}
	}

	// The sections must still agree with the dedicated endpoints on empty data.
	wantSeries, err := d.svc.PageviewsWithCompare(ctx, q, true)
	if err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	if !reflect.DeepEqual(got.Pageviews, wantSeries) {
		t.Fatalf("pageviews = %+v, want %+v", got.Pageviews, wantSeries)
	}
}

func TestOverviewCountryQueryIsNotDuplicated(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)
	q.Unit = UnitDay
	ctx := context.Background()

	var mu sync.Mutex
	counts := map[string]int{}
	d.svc.queryHook = func(label string) {
		mu.Lock()
		counts[label]++
		mu.Unlock()
	}

	// What the old overview page produced: separate stats/pageviews requests,
	// ten top-10 metric cards, and an eleventh country query for the map.
	if _, err := d.svc.Stats(ctx, q, true); err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if _, err := d.svc.Pageviews(ctx, q); err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	for _, typ := range OverviewMetricTypes {
		if _, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: typ, Limit: overviewMetricLimit}); err != nil {
			t.Fatalf("Metrics(%s): %v", typ, err)
		}
	}
	if _, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "country", Limit: overviewCountryLimit}); err != nil {
		t.Fatalf("Metrics(country, 100): %v", err)
	}
	mu.Lock()
	before := map[string]int{}
	for k, v := range counts {
		before[k] = v
	}
	counts = map[string]int{}
	mu.Unlock()

	if _, err := d.svc.Overview(ctx, q, false); err != nil {
		t.Fatalf("Overview: %v", err)
	}
	mu.Lock()
	after := map[string]int{}
	for k, v := range counts {
		after[k] = v
	}
	mu.Unlock()

	if after["metrics:country"] != 1 {
		t.Errorf("overview queried country %d times, want 1", after["metrics:country"])
	}
	totalBefore, totalAfter := 0, 0
	for _, n := range before {
		totalBefore += n
	}
	for _, n := range after {
		totalAfter += n
	}
	if totalBefore != 2+1+len(OverviewMetricTypes)+1 {
		t.Fatalf("baseline queries = %d, expected 14", totalBefore)
	}
	if totalAfter != 1+1+1+len(OverviewMetricTypes) {
		t.Errorf("overview queries = %d, want %d", totalAfter, 1+1+1+len(OverviewMetricTypes))
	}
	if totalAfter >= totalBefore {
		t.Errorf("overview queries = %d, want fewer than the old page's %d", totalAfter, totalBefore)
	}
}

func TestOverviewRejectsInvalidQuery(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	cases := []struct {
		name   string
		mutate func(*Query)
	}{
		{name: "no website", mutate: func(q *Query) { q.WebsiteID = "" }},
		{name: "bad range", mutate: func(q *Query) { q.End = q.Start }},
		{name: "bad filter", mutate: func(q *Query) { q.Filters = []Filter{{Field: "nope", Op: "eq", Value: "x"}} }},
		{name: "entry filter", mutate: func(q *Query) { q.Filters = []Filter{{Field: "entry", Op: "eq", Value: "/"}} }},
		{name: "too many filters", mutate: func(q *Query) {
			for i := 0; i < 11; i++ {
				q.Filters = append(q.Filters, Filter{Field: "path", Op: "eq", Value: "/"})
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := d.dayQuery(10)
			tc.mutate(&q)
			if _, err := d.svc.Overview(context.Background(), q, false); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}

	if _, err := d.svc.Overview(context.Background(), d.dayQuery(10), false); err != nil {
		t.Fatalf("valid overview: %v", err)
	}
}
