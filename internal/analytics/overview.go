package analytics

import (
	"context"
	"sync"
	"time"
)

// OverviewMetricTypes is the fixed set of dimension breakdowns returned by
// Overview. It mirrors the ten ranking cards on the dashboard overview. Country
// is queried once with the map's larger limit, and its first ten rows also fill
// the ranking card, so the country dimension is not aggregated twice.
var OverviewMetricTypes = []string{
	"path",
	"referrer",
	"browser",
	"os",
	"device",
	"country",
	"region",
	"city",
	"channel",
	"event",
}

const (
	overviewMetricLimit  = 10
	overviewCountryLimit = 100
)

// OverviewResult is the one-request payload behind the dashboard overview.
// Every section equals the response of its dedicated endpoint for the same
// query: Stats with the compare flag, Pageviews, and top-10 Metrics. Metrics
// holds every type in OverviewMetricTypes; country is also available in full
// (up to 100 rows) in Countries, and Metrics["country"] is its top ten.
type OverviewResult struct {
	Stats     *Stats        `json:"stats"`
	Pageviews *SeriesResult `json:"pageviews"`
	// KpiSeries powers the overview KPI sparklines: one point per bucket with
	// pageviews, visitors, visits, bounces and totaltime. It uses the same
	// range, filters and search as Stats and Pageviews, and no comparison.
	KpiSeries []KpiSeriesPoint         `json:"kpiSeries"`
	Metrics   map[string][]MetricValue `json:"metrics"`
	Countries []MetricValue            `json:"countries"`
}

// Overview runs every query the overview needs and returns one payload. The
// independent aggregates execute concurrently against the read pool, and the
// country dimension is fetched once: the map gets the full list while the
// ranking card reuses its first ten rows.
func (s *Service) Overview(ctx context.Context, q Query, compare bool) (*OverviewResult, error) {
	mode := CompareNone
	if compare {
		mode = ComparePrevious
	}
	return s.OverviewMode(ctx, q, mode)
}

// OverviewMode is Overview with the comparison window selected by mode. The
// clock is captured once so KPI and trend windows cannot drift apart.
func (s *Service) OverviewMode(ctx context.Context, q Query, mode CompareMode) (*OverviewResult, error) {
	return s.overviewAt(ctx, q, mode, s.now())
}

func (s *Service) overviewAt(ctx context.Context, q Query, mode CompareMode, now time.Time) (*OverviewResult, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	if err := validateCompareMode(mode); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	out := &OverviewResult{
		Metrics: make(map[string][]MetricValue, len(OverviewMetricTypes)),
	}
	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		mu.Unlock()
	}
	run := func(fn func() (func(), error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			apply, err := fn()
			if err != nil {
				fail(err)
				return
			}
			mu.Lock()
			apply()
			mu.Unlock()
		}()
	}

	run(func() (func(), error) {
		stats, err := s.statsAt(ctx, q, mode, now)
		if err != nil {
			return nil, err
		}
		return func() { out.Stats = stats }, nil
	})
	run(func() (func(), error) {
		pageviews, err := s.pageviewsCompareAt(ctx, q, mode, now)
		if err != nil {
			return nil, err
		}
		return func() { out.Pageviews = pageviews }, nil
	})
	run(func() (func(), error) {
		series, err := s.kpiSeries(ctx, q)
		if err != nil {
			return nil, err
		}
		return func() { out.KpiSeries = series }, nil
	})

	for _, typ := range OverviewMetricTypes {
		typ := typ
		limit := overviewMetricLimit
		if typ == "country" {
			limit = overviewCountryLimit
		}
		run(func() (func(), error) {
			values, err := s.Metrics(ctx, q, MetricsQuery{
				Type:   typ,
				Limit:  limit,
				Search: q.Search,
			})
			if err != nil {
				return nil, err
			}
			if typ != "country" {
				return func() { out.Metrics[typ] = values }, nil
			}
			top := values
			if len(top) > overviewMetricLimit {
				top = top[:overviewMetricLimit]
			}
			return func() {
				out.Countries = values
				out.Metrics[typ] = top
			}, nil
		})
	}

	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
