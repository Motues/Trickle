package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func f64(v float64) *float64 { return &v }

func newPerf(websiteID, sessionID, path string, ts int64) store.Event {
	return store.Event{
		WebsiteID: websiteID,
		SessionID: sessionID,
		VisitID:   sessionID + "-v",
		CreatedAt: ts,
		EventType: store.EventTypePerformance,
		URLPath:   path,
	}
}

func seedVitals(t *testing.T, d *dataset, sessions []store.Session, events []store.Event) {
	t.Helper()
	if err := d.st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func vitalStatOf(m VitalMetrics, metric VitalMetric) VitalStat {
	switch metric {
	case VitalLCP:
		return m.LCP
	case VitalINP:
		return m.INP
	case VitalCLS:
		return m.CLS
	case VitalFCP:
		return m.FCP
	case VitalTTFB:
		return m.TTFB
	default:
		return VitalStat{}
	}
}

var allVitalMetrics = []VitalMetric{VitalLCP, VitalINP, VitalCLS, VitalFCP, VitalTTFB}

// assertVital checks one stat. Pass samples == 0 for the expected empty shape.
func assertVital(t *testing.T, label string, got VitalStat, samples int64, p75 float64, rating VitalRating) {
	t.Helper()
	if got.Samples != samples {
		t.Errorf("%s samples = %d, want %d", label, got.Samples, samples)
	}
	if samples == 0 {
		if got.P75 != nil {
			t.Errorf("%s p75 = %v, want null", label, *got.P75)
		}
		if got.Rating != nil {
			t.Errorf("%s rating = %v, want null", label, *got.Rating)
		}
		return
	}
	if got.P75 == nil {
		t.Errorf("%s p75 = nil, want %v", label, p75)
	} else if *got.P75 != p75 {
		t.Errorf("%s p75 = %v, want %v", label, *got.P75, p75)
	}
	if got.Rating == nil {
		t.Errorf("%s rating = nil, want %s", label, rating)
	} else if *got.Rating != rating {
		t.Errorf("%s rating = %s, want %s", label, *got.Rating, rating)
	}
}

func assertNoVitals(t *testing.T, label string, m VitalMetrics) {
	t.Helper()
	for _, metric := range allVitalMetrics {
		got := vitalStatOf(m, metric)
		if got.Samples != 0 || got.P75 != nil || got.Rating != nil {
			t.Errorf("%s %s = %+v, want empty stat", label, metric, got)
		}
	}
}

func groupByValue(t *testing.T, groups []VitalGroup, value string) VitalGroup {
	t.Helper()
	for _, group := range groups {
		if group.Value == value {
			return group
		}
	}
	t.Fatalf("group %q not found in %+v", value, groups)
	return VitalGroup{}
}

func groupValues(groups []VitalGroup) []string {
	values := make([]string, len(groups))
	for i, group := range groups {
		values[i] = group.Value
	}
	return values
}

func TestVitalRatingThresholds(t *testing.T) {
	cases := []struct {
		metric VitalMetric
		value  float64
		want   VitalRating
	}{
		{VitalLCP, 0, VitalGood},
		{VitalLCP, 2500, VitalGood},
		{VitalLCP, 2500.01, VitalNeedsImprovement},
		{VitalLCP, 4000, VitalNeedsImprovement},
		{VitalLCP, 4000.01, VitalPoor},
		{VitalINP, 200, VitalGood},
		{VitalINP, 200.01, VitalNeedsImprovement},
		{VitalINP, 500, VitalNeedsImprovement},
		{VitalINP, 500.01, VitalPoor},
		{VitalCLS, 0.10, VitalGood},
		{VitalCLS, 0.1001, VitalNeedsImprovement},
		{VitalCLS, 0.25, VitalNeedsImprovement},
		{VitalCLS, 0.2501, VitalPoor},
		{VitalFCP, 1800, VitalGood},
		{VitalFCP, 1800.01, VitalNeedsImprovement},
		{VitalFCP, 3000, VitalNeedsImprovement},
		{VitalFCP, 3000.01, VitalPoor},
		{VitalTTFB, 800, VitalGood},
		{VitalTTFB, 800.01, VitalNeedsImprovement},
		{VitalTTFB, 1800, VitalNeedsImprovement},
		{VitalTTFB, 1800.01, VitalPoor},
	}
	for _, tc := range cases {
		if got := vitalRating(tc.metric, tc.value); got != tc.want {
			t.Errorf("vitalRating(%s, %v) = %s, want %s", tc.metric, tc.value, got, tc.want)
		}
	}
}

// TestVitalsNearestRank builds pages with 1..8 LCP samples and checks the
// nearest-rank p75 for every count: 1-based rank ceil(0.75 * n).
func TestVitalsNearestRank(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	var (
		events []store.Event
		allLCP []float64
		minute int
	)
	for n := 1; n <= 8; n++ {
		path := fmt.Sprintf("/n%d", n)
		for i := 0; i < n; i++ {
			value := float64(1000 * (i + 1))
			event := newPerf(d.site.ID, "nr-s", path, at(11, 10, minute))
			event.LCP = f64(value)
			events = append(events, event)
			allLCP = append(allLCP, value)
			minute++
		}
	}
	seedVitals(t, d, []store.Session{{
		ID: "nr-s", WebsiteID: d.site.ID, Browser: "Chrome", Device: "desktop",
	}}, events)

	res, err := d.svc.Vitals(ctx, d.dayQuery(11), VitalsQuery{PageLimit: 8, MinSamples: 1})
	if err != nil {
		t.Fatalf("Vitals: %v", err)
	}
	if len(res.Pages) != 8 {
		t.Fatalf("pages = %d, want 8", len(res.Pages))
	}
	wantOrder := []string{"/n8", "/n7", "/n6", "/n5", "/n4", "/n3", "/n2", "/n1"}
	if got := groupValues(res.Pages); !slices.Equal(got, wantOrder) {
		t.Fatalf("page order = %v, want %v", got, wantOrder)
	}
	for n := 1; n <= 8; n++ {
		path := fmt.Sprintf("/n%d", n)
		group := groupByValue(t, res.Pages, path)
		if group.Samples != int64(n) {
			t.Errorf("%s samples = %d, want %d", path, group.Samples, n)
		}
		rank := (3*n + 3) / 4
		want := float64(1000 * rank)
		assertVital(t, path+" lcp", group.Metrics.LCP, int64(n), want, vitalRating(VitalLCP, want))
		assertVital(t, path+" inp", group.Metrics.INP, 0, 0, "")
	}

	sort.Float64s(allLCP)
	overallRank := (3*len(allLCP) + 3) / 4
	wantOverall := allLCP[overallRank-1]
	assertVital(t, "overall lcp", res.Overall.LCP, int64(len(allLCP)), wantOverall,
		vitalRating(VitalLCP, wantOverall))
	assertVital(t, "overall inp", res.Overall.INP, 0, 0, "")
}

func seedVitalsGrouping(t *testing.T, d *dataset) {
	t.Helper()

	sessions := []store.Session{
		{ID: "vs1", WebsiteID: d.site.ID, Browser: "Chrome", Device: "desktop"},
		{ID: "vs2", WebsiteID: d.site.ID, Browser: "Firefox", Device: "desktop"},
		{ID: "vs3", WebsiteID: d.site.ID, Browser: "Safari", Device: "mobile"},
	}

	e1 := newPerf(d.site.ID, "vs1", "/a", at(11, 10, 0))
	e1.LCP, e1.INP, e1.CLS, e1.FCP, e1.TTFB = f64(2000), f64(150), f64(0.05), f64(1000), f64(500)
	e2 := newPerf(d.site.ID, "vs1", "/a", at(11, 10, 1))
	e2.LCP, e2.TTFB = f64(3000), f64(900)
	e3 := newPerf(d.site.ID, "vs2", "/b", at(11, 10, 2))
	e3.LCP, e3.FCP = f64(1500), f64(800)
	e4 := newPerf(d.site.ID, "vs3", "/b", at(11, 10, 3))
	e4.LCP, e4.CLS = f64(4500), f64(0.3)

	// A pageview with a stray vital value must be ignored: only event_type=5
	// contributes to the panel.
	pageview := newPerf(d.site.ID, "vs1", "/a", at(11, 10, 4))
	pageview.EventType = store.EventTypePageView
	pageview.LCP = f64(9999)
	// A performance event without any reading must not count as a sample.
	empty := newPerf(d.site.ID, "vs1", "/a", at(11, 10, 5))

	seedVitals(t, d, sessions, []store.Event{e1, e2, e3, e4, pageview, empty})
}

func TestVitalsGrouping(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	seedVitalsGrouping(t, d)
	ctx := context.Background()

	res, err := d.svc.Vitals(ctx, d.dayQuery(11), VitalsQuery{MinSamples: 1})
	if err != nil {
		t.Fatalf("Vitals: %v", err)
	}

	// Overall: each metric has its own non-null sample set and p75.
	assertVital(t, "overall lcp", res.Overall.LCP, 4, 3000, VitalNeedsImprovement)
	assertVital(t, "overall inp", res.Overall.INP, 1, 150, VitalGood)
	assertVital(t, "overall cls", res.Overall.CLS, 2, 0.3, VitalPoor)
	assertVital(t, "overall fcp", res.Overall.FCP, 2, 1000, VitalGood)
	assertVital(t, "overall ttfb", res.Overall.TTFB, 2, 900, VitalNeedsImprovement)

	if got, want := groupValues(res.Pages), []string{"/a", "/b"}; !slices.Equal(got, want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
	pageA := groupByValue(t, res.Pages, "/a")
	if pageA.Samples != 2 {
		t.Errorf("/a samples = %d, want 2", pageA.Samples)
	}
	assertVital(t, "/a lcp", pageA.Metrics.LCP, 2, 3000, VitalNeedsImprovement)
	assertVital(t, "/a inp", pageA.Metrics.INP, 1, 150, VitalGood)
	assertVital(t, "/a cls", pageA.Metrics.CLS, 1, 0.05, VitalGood)
	assertVital(t, "/a fcp", pageA.Metrics.FCP, 1, 1000, VitalGood)
	assertVital(t, "/a ttfb", pageA.Metrics.TTFB, 2, 900, VitalNeedsImprovement)

	pageB := groupByValue(t, res.Pages, "/b")
	if pageB.Samples != 2 {
		t.Errorf("/b samples = %d, want 2", pageB.Samples)
	}
	assertVital(t, "/b lcp", pageB.Metrics.LCP, 2, 4500, VitalPoor)
	assertVital(t, "/b inp", pageB.Metrics.INP, 0, 0, "")
	assertVital(t, "/b cls", pageB.Metrics.CLS, 1, 0.3, VitalPoor)
	assertVital(t, "/b fcp", pageB.Metrics.FCP, 1, 800, VitalGood)
	assertVital(t, "/b ttfb", pageB.Metrics.TTFB, 0, 0, "")

	if got, want := groupValues(res.Devices), []string{"desktop", "mobile"}; !slices.Equal(got, want) {
		t.Fatalf("devices = %v, want %v", got, want)
	}
	desktop := groupByValue(t, res.Devices, "desktop")
	if desktop.Samples != 3 {
		t.Errorf("desktop samples = %d, want 3", desktop.Samples)
	}
	assertVital(t, "desktop lcp", desktop.Metrics.LCP, 3, 3000, VitalNeedsImprovement)
	assertVital(t, "desktop inp", desktop.Metrics.INP, 1, 150, VitalGood)
	assertVital(t, "desktop cls", desktop.Metrics.CLS, 1, 0.05, VitalGood)
	assertVital(t, "desktop fcp", desktop.Metrics.FCP, 2, 1000, VitalGood)
	assertVital(t, "desktop ttfb", desktop.Metrics.TTFB, 2, 900, VitalNeedsImprovement)
	mobile := groupByValue(t, res.Devices, "mobile")
	if mobile.Samples != 1 {
		t.Errorf("mobile samples = %d, want 1", mobile.Samples)
	}
	assertVital(t, "mobile lcp", mobile.Metrics.LCP, 1, 4500, VitalPoor)
	assertVital(t, "mobile cls", mobile.Metrics.CLS, 1, 0.3, VitalPoor)
	assertVital(t, "mobile fcp", mobile.Metrics.FCP, 0, 0, "")

	if got, want := groupValues(res.Browsers), []string{"Chrome", "Firefox", "Safari"}; !slices.Equal(got, want) {
		t.Fatalf("browsers = %v, want %v", got, want)
	}
	chrome := groupByValue(t, res.Browsers, "Chrome")
	if chrome.Samples != 2 {
		t.Errorf("Chrome samples = %d, want 2", chrome.Samples)
	}
	assertVital(t, "Chrome lcp", chrome.Metrics.LCP, 2, 3000, VitalNeedsImprovement)
	assertVital(t, "Chrome ttfb", chrome.Metrics.TTFB, 2, 900, VitalNeedsImprovement)
	firefox := groupByValue(t, res.Browsers, "Firefox")
	if firefox.Samples != 1 {
		t.Errorf("Firefox samples = %d, want 1", firefox.Samples)
	}
	assertVital(t, "Firefox lcp", firefox.Metrics.LCP, 1, 1500, VitalGood)
	assertVital(t, "Firefox fcp", firefox.Metrics.FCP, 1, 800, VitalGood)
	safari := groupByValue(t, res.Browsers, "Safari")
	if safari.Samples != 1 {
		t.Errorf("Safari samples = %d, want 1", safari.Samples)
	}
	assertVital(t, "Safari lcp", safari.Metrics.LCP, 1, 4500, VitalPoor)
	assertVital(t, "Safari cls", safari.Metrics.CLS, 1, 0.3, VitalPoor)

	wantRange := RangeInfo{
		StartAt:  at(11, 0, 0) * 1000,
		EndAt:    at(12, 0, 0) * 1000,
		Unit:     UnitDay,
		Timezone: "UTC",
	}
	if res.Range != wantRange {
		t.Errorf("range = %+v, want %+v", res.Range, wantRange)
	}
}

func TestVitalsFiltersAndSearch(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	seedVitalsGrouping(t, d)
	ctx := context.Background()

	cases := []struct {
		name         string
		filters      []Filter
		search       string
		wantLCP      float64
		wantSamples  int64
		wantPages    []string
		wantDevices  []string
		wantBrowsers []string
	}{
		{
			name:         "browser",
			filters:      []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}},
			wantLCP:      3000,
			wantSamples:  2,
			wantPages:    []string{"/a"},
			wantDevices:  []string{"desktop"},
			wantBrowsers: []string{"Chrome"},
		},
		{
			name:         "device",
			filters:      []Filter{{Field: "device", Op: "eq", Value: "mobile"}},
			wantLCP:      4500,
			wantSamples:  1,
			wantPages:    []string{"/b"},
			wantDevices:  []string{"mobile"},
			wantBrowsers: []string{"Safari"},
		},
		{
			name:         "path",
			filters:      []Filter{{Field: "path", Op: "eq", Value: "/b"}},
			wantLCP:      4500,
			wantSamples:  2,
			wantPages:    []string{"/b"},
			wantDevices:  []string{"desktop", "mobile"},
			wantBrowsers: []string{"Firefox", "Safari"},
		},
		{
			name:         "path contains",
			filters:      []Filter{{Field: "path", Op: "contains", Value: "/a"}},
			wantLCP:      3000,
			wantSamples:  2,
			wantPages:    []string{"/a"},
			wantDevices:  []string{"desktop"},
			wantBrowsers: []string{"Chrome"},
		},
		{
			name:         "search",
			search:       "b",
			wantLCP:      4500,
			wantSamples:  2,
			wantPages:    []string{"/b"},
			wantDevices:  []string{"desktop", "mobile"},
			wantBrowsers: []string{"Firefox", "Safari"},
		},
		{
			name: "filters intersect",
			filters: []Filter{
				{Field: "browser", Op: "eq", Value: "Chrome"},
				{Field: "path", Op: "eq", Value: "/b"},
			},
			wantSamples:  0,
			wantPages:    []string{},
			wantDevices:  []string{},
			wantBrowsers: []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := d.dayQuery(11)
			q.Filters = tc.filters
			q.Search = tc.search

			res, err := d.svc.Vitals(ctx, q, VitalsQuery{MinSamples: 1})
			if err != nil {
				t.Fatalf("Vitals: %v", err)
			}
			assertVital(t, "overall lcp", res.Overall.LCP, tc.wantSamples, tc.wantLCP,
				vitalRating(VitalLCP, tc.wantLCP))
			if got := groupValues(res.Pages); !slices.Equal(got, tc.wantPages) {
				t.Errorf("pages = %v, want %v", got, tc.wantPages)
			}
			if got := groupValues(res.Devices); !slices.Equal(got, tc.wantDevices) {
				t.Errorf("devices = %v, want %v", got, tc.wantDevices)
			}
			if got := groupValues(res.Browsers); !slices.Equal(got, tc.wantBrowsers) {
				t.Errorf("browsers = %v, want %v", got, tc.wantBrowsers)
			}
		})
	}
}

func TestVitalsPageThresholdsAndLimits(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	counts := map[string]int{"/p1": 6, "/p2": 4, "/p3": 5, "/p4": 7, "/p5": 6}
	var events []store.Event
	minute := 0
	for _, path := range []string{"/p1", "/p2", "/p3", "/p4", "/p5"} {
		for i := 0; i < counts[path]; i++ {
			event := newPerf(d.site.ID, "pl-s", path, at(11, 12, minute))
			event.LCP = f64(1000)
			events = append(events, event)
			minute++
		}
	}
	seedVitals(t, d, []store.Session{{
		ID: "pl-s", WebsiteID: d.site.ID, Browser: "Chrome", Device: "desktop",
	}}, events)

	// Defaults: minSamples = 5 and pageLimit = 10. /p2 (4 samples) is hidden;
	// pages with equal sample counts fall back to the path ascending.
	res, err := d.svc.Vitals(ctx, d.dayQuery(11), VitalsQuery{})
	if err != nil {
		t.Fatalf("Vitals: %v", err)
	}
	if got, want := groupValues(res.Pages), []string{"/p4", "/p1", "/p5", "/p3"}; !slices.Equal(got, want) {
		t.Fatalf("default pages = %v, want %v", got, want)
	}
	assertVital(t, "overall lcp", res.Overall.LCP, 28, 1000, VitalGood)

	// Raising minSamples empties the page list without touching overall.
	res, err = d.svc.Vitals(ctx, d.dayQuery(11), VitalsQuery{MinSamples: 8})
	if err != nil {
		t.Fatalf("Vitals minSamples: %v", err)
	}
	if len(res.Pages) != 0 {
		t.Fatalf("minSamples=8 pages = %v, want none", groupValues(res.Pages))
	}
	assertVital(t, "overall lcp below page threshold", res.Overall.LCP, 28, 1000, VitalGood)

	// Lower minSamples and a smaller page limit select the top two pages.
	res, err = d.svc.Vitals(ctx, d.dayQuery(11), VitalsQuery{MinSamples: 1, PageLimit: 2})
	if err != nil {
		t.Fatalf("Vitals limit: %v", err)
	}
	if got, want := groupValues(res.Pages), []string{"/p4", "/p1"}; !slices.Equal(got, want) {
		t.Fatalf("limit=2 pages = %v, want %v", got, want)
	}
}

func TestVitalsEmpty(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	// Day 12 has no events at all.
	res, err := d.svc.Vitals(ctx, d.dayQuery(12), VitalsQuery{})
	if err != nil {
		t.Fatalf("Vitals: %v", err)
	}
	assertNoVitals(t, "empty overall", res.Overall)
	if res.Pages == nil || res.Devices == nil || res.Browsers == nil {
		t.Fatalf("empty groups must be [] not null: %+v", res)
	}
	if len(res.Pages) != 0 || len(res.Devices) != 0 || len(res.Browsers) != 0 {
		t.Fatalf("empty groups = %d/%d/%d", len(res.Pages), len(res.Devices), len(res.Browsers))
	}

	// Day 10 has only pageviews in the golden dataset; performance events are
	// required, so the panel stays empty.
	res, err = d.svc.Vitals(ctx, d.dayQuery(10), VitalsQuery{MinSamples: 1})
	if err != nil {
		t.Fatalf("Vitals pageviews only: %v", err)
	}
	assertNoVitals(t, "pageviews only", res.Overall)
	if len(res.Pages) != 0 {
		t.Fatalf("pageviews only pages = %v, want none", groupValues(res.Pages))
	}

	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		"\"pages\":[]",
		"\"devices\":[]",
		"\"browsers\":[]",
		"\"p75\":null",
		"\"rating\":null",
		"\"samples\":0",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("empty response missing %s: %s", want, raw)
		}
	}
}

func TestVitalsRangeInfo(t *testing.T) {
	d := newDataset(t, "Asia/Shanghai", baseDay.Add(12*time.Hour))
	q := Query{
		WebsiteID: d.site.ID,
		Start:     at(11, 0, 0),
		End:       at(12, 0, 0),
		Unit:      UnitDay,
		Loc:       d.loc,
	}
	res, err := d.svc.Vitals(context.Background(), q, VitalsQuery{})
	if err != nil {
		t.Fatalf("Vitals: %v", err)
	}
	want := RangeInfo{
		StartAt:  at(11, 0, 0) * 1000,
		EndAt:    at(12, 0, 0) * 1000,
		Unit:     UnitDay,
		Timezone: "Asia/Shanghai",
	}
	if res.Range != want {
		t.Fatalf("range = %+v, want %+v", res.Range, want)
	}
}

func TestVitalsValidation(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	badRange := d.dayQuery(11)
	badRange.End = badRange.Start
	if _, err := d.svc.Vitals(ctx, badRange, VitalsQuery{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty range error = %v, want ErrInvalid", err)
	}

	badFilter := d.dayQuery(11)
	badFilter.Filters = []Filter{{Field: "entry", Op: "eq", Value: "/"}}
	if _, err := d.svc.Vitals(ctx, badFilter, VitalsQuery{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("entry filter error = %v, want ErrInvalid", err)
	}

	badSite := d.dayQuery(11)
	badSite.WebsiteID = ""
	if _, err := d.svc.Vitals(ctx, badSite, VitalsQuery{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing website error = %v, want ErrInvalid", err)
	}
}
