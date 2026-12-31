package analytics

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// baseDay is the fixed "today" of the golden dataset. Using a constant keeps
// every expected number literal and reviewable by hand.
var baseDay = time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)

func at(day, hour, minute int) int64 {
	return baseDay.AddDate(0, 0, day-10).
		Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute).
		Unix()
}

type dataset struct {
	svc  *Service
	st   *store.Store
	site *store.Website
	loc  *time.Location
}

func newDataset(t *testing.T, timezone string, now time.Time) *dataset {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "analytics.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Golden", "example.com", timezone)
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	loc, err := Location(timezone)
	if err != nil {
		t.Fatalf("Location: %v", err)
	}

	seedGolden(t, st, site.ID)

	svc := New(st, Options{
		Now:    func() time.Time { return now },
		Logger: newTestLogger(),
	})
	return &dataset{svc: svc, st: st, site: site, loc: loc}
}

// seedGolden inserts four visitors and eight events:
//
//	sA / v1  10:00 "/"         google.com
//	sA / v1  10:05 "/about"    google.com
//	sA / v1  10:06 signup      (custom)
//	sA / v2  11:00 "/pricing"
//	sB / v3  10:30 "/"
//	sC / v4  09:00 "/blog"     twitter.com
//	sC / v4  09:10 "/blog/1"   twitter.com
//	sD / v5  12:00 newsletter  (custom only, no page view)
//
// Plus one page view the previous day for comparison queries.
func seedGolden(t *testing.T, st *store.Store, websiteID string) {
	t.Helper()

	sessions := []store.Session{
		{ID: "sA", WebsiteID: websiteID, Browser: "Chrome", OS: "Windows", Device: "desktop", Screen: "1920x1080", Language: "zh-CN", Country: "CN", Region: "Beijing", City: "Beijing", CreatedAt: at(10, 10, 0)},
		{ID: "sB", WebsiteID: websiteID, Browser: "Firefox", OS: "macOS", Device: "desktop", Screen: "1280x800", Language: "en-US", Country: "US", Region: "New York", City: "New York", CreatedAt: at(10, 10, 30)},
		{ID: "sC", WebsiteID: websiteID, Browser: "Chrome", OS: "iOS", Device: "mobile", Screen: "390x844", Language: "zh-CN", Country: "CN", Region: "Shanghai", City: "Shanghai", CreatedAt: at(10, 9, 0)},
		{ID: "sD", WebsiteID: websiteID, Browser: "Edge", OS: "Windows", Device: "desktop", Screen: "2560x1440", Language: "ja-JP", Country: "JP", Region: "Tokyo", City: "Tokyo", CreatedAt: at(10, 12, 0)},
	}

	events := []store.Event{
		{WebsiteID: websiteID, SessionID: "sA", VisitID: "v1", CreatedAt: at(10, 10, 0), EventType: 1, URLPath: "/", ReferrerDomain: "google.com", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sA", VisitID: "v1", CreatedAt: at(10, 10, 5), EventType: 1, URLPath: "/about", ReferrerDomain: "google.com", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sA", VisitID: "v1", CreatedAt: at(10, 10, 6), EventType: 2, URLPath: "/about", ReferrerDomain: "google.com", Hostname: "example.com", EventName: "signup", Props: `{"plan":"pro"}`},
		{WebsiteID: websiteID, SessionID: "sA", VisitID: "v2", CreatedAt: at(10, 11, 0), EventType: 1, URLPath: "/pricing", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sB", VisitID: "v3", CreatedAt: at(10, 10, 30), EventType: 1, URLPath: "/", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sC", VisitID: "v4", CreatedAt: at(10, 9, 0), EventType: 1, URLPath: "/blog", ReferrerDomain: "twitter.com", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sC", VisitID: "v4", CreatedAt: at(10, 9, 10), EventType: 1, URLPath: "/blog/1", ReferrerDomain: "twitter.com", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sD", VisitID: "v5", CreatedAt: at(10, 12, 0), EventType: 2, URLPath: "/", EventName: "newsletter", Hostname: "example.com"},
		{WebsiteID: websiteID, SessionID: "sA", VisitID: "vPrev", CreatedAt: at(9, 10, 0), EventType: 1, URLPath: "/", Hostname: "example.com"},
	}

	if err := st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func (d *dataset) dayQuery(day int) Query {
	return Query{
		WebsiteID: d.site.ID,
		Start:     at(day, 0, 0),
		End:       at(day+1, 0, 0),
		Unit:      UnitDay,
		Loc:       d.loc,
	}
}

func TestGoldenStats(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)

	stats, err := d.svc.Stats(context.Background(), q, false)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}

	want := Totals{Pageviews: 6, Visitors: 3, Visits: 4, Bounces: 2, TotalTime: 960}
	if stats.Totals != want {
		t.Fatalf("totals = %+v, want %+v", stats.Totals, want)
	}
	if stats.Comparison != nil {
		t.Fatalf("comparison = %+v, want nil", stats.Comparison)
	}
	if stats.Range.Timezone != "UTC" || stats.Range.Unit != UnitDay {
		t.Fatalf("range = %+v", stats.Range)
	}
	if stats.Range.StartAt != at(10, 0, 0)*1000 {
		t.Fatalf("range start = %d", stats.Range.StartAt)
	}
}

func TestStatsComparison(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	stats, err := d.svc.Stats(context.Background(), d.dayQuery(10), true)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Comparison == nil {
		t.Fatal("comparison is nil")
	}
	want := Totals{Pageviews: 1, Visitors: 1, Visits: 1, Bounces: 1}
	if *stats.Comparison != want {
		t.Fatalf("comparison = %+v, want %+v", *stats.Comparison, want)
	}
}

func TestStatsFilters(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	cases := []struct {
		name    string
		filters []Filter
		want    Totals
	}{
		{
			name:    "browser chrome",
			filters: []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}},
			want:    Totals{Pageviews: 5, Visitors: 2, Visits: 3, Bounces: 1, TotalTime: 960},
		},
		{
			name:    "path contains blog",
			filters: []Filter{{Field: "path", Op: "contains", Value: "blog"}},
			want:    Totals{Pageviews: 2, Visitors: 1, Visits: 1, Bounces: 0, TotalTime: 600},
		},
		{
			name:    "country in list",
			filters: []Filter{{Field: "country", Op: "in", Value: "CN,US"}},
			want:    Totals{Pageviews: 6, Visitors: 3, Visits: 4, Bounces: 2, TotalTime: 960},
		},
		{
			name:    "referrer not google",
			filters: []Filter{{Field: "referrer", Op: "neq", Value: "google.com"}},
			want:    Totals{Pageviews: 4, Visitors: 3, Visits: 3, Bounces: 2, TotalTime: 600},
		},
		{
			name:    "channel organic search",
			filters: []Filter{{Field: "channel", Op: "eq", Value: "Organic Search"}},
			want:    Totals{Pageviews: 2, Visitors: 1, Visits: 1, Bounces: 0, TotalTime: 360},
		},
		{
			name:    "not set sentinel maps to empty referrer",
			filters: []Filter{{Field: "referrer", Op: "eq", Value: "(direct)"}},
			want:    Totals{Pageviews: 2, Visitors: 2, Visits: 2, Bounces: 2, TotalTime: 0},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := d.dayQuery(10)
			q.Filters = tc.filters
			stats, err := d.svc.Stats(ctx, q, false)
			if err != nil {
				t.Fatalf("Stats: %v", err)
			}
			if stats.Totals != tc.want {
				t.Fatalf("totals = %+v, want %+v", stats.Totals, tc.want)
			}
		})
	}
}

func TestSeriesZeroFill(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))

	q := Query{
		WebsiteID: d.site.ID,
		Start:     at(9, 0, 0),
		End:       at(12, 0, 0),
		Unit:      UnitDay,
		Loc:       time.UTC,
	}
	series, err := d.svc.Pageviews(context.Background(), q)
	if err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	if len(series.Series) != 3 {
		t.Fatalf("buckets = %d, want 3", len(series.Series))
	}
	want := []SeriesPoint{
		{T: at(9, 0, 0) * 1000, Pageviews: 1, Sessions: 1},
		{T: at(10, 0, 0) * 1000, Pageviews: 6, Sessions: 3},
		{T: at(11, 0, 0) * 1000, Pageviews: 0, Sessions: 0},
	}
	for i := range want {
		if series.Series[i] != want[i] {
			t.Fatalf("bucket %d = %+v, want %+v", i, series.Series[i], want[i])
		}
	}
}

func TestSeriesHourUnit(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := Query{
		WebsiteID: d.site.ID,
		Start:     at(10, 10, 0),
		End:       at(10, 13, 0),
		Unit:      UnitHour,
		Loc:       time.UTC,
	}
	series, err := d.svc.Pageviews(context.Background(), q)
	if err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	if len(series.Series) != 3 {
		t.Fatalf("buckets = %d, want 3", len(series.Series))
	}
	if series.Series[0].Pageviews != 3 {
		t.Fatalf("10:00 bucket = %+v, want 3 pageviews", series.Series[0])
	}
	if series.Series[0].Sessions != 2 {
		t.Fatalf("10:00 sessions = %d, want 2", series.Series[0].Sessions)
	}
}

func TestMetrics(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	q := d.dayQuery(10)

	type expectation struct {
		typ    string
		values []MetricValue
	}
	cases := []expectation{
		{
			typ: "path",
			values: []MetricValue{
				{Value: "/", Count: 2, Visitors: 2},
				{Value: "/about", Count: 1, Visitors: 1},
				{Value: "/blog", Count: 1, Visitors: 1},
				{Value: "/blog/1", Count: 1, Visitors: 1},
				{Value: "/pricing", Count: 1, Visitors: 1},
			},
		},
		{
			typ: "referrer",
			values: []MetricValue{
				{Value: "(direct)", Count: 2, Visitors: 2},
				{Value: "google.com", Count: 2, Visitors: 1},
				{Value: "twitter.com", Count: 2, Visitors: 1},
			},
		},
		{
			typ: "channel",
			values: []MetricValue{
				{Value: "Direct", Count: 2, Visitors: 2},
				{Value: "Organic Search", Count: 2, Visitors: 1},
				{Value: "Organic Social", Count: 2, Visitors: 1},
			},
		},
		{
			typ: "browser",
			values: []MetricValue{
				{Value: "Chrome", Count: 5, Visitors: 2},
				{Value: "Firefox", Count: 1, Visitors: 1},
			},
		},
		{
			typ: "country",
			values: []MetricValue{
				{Value: "CN", Count: 5, Visitors: 2},
				{Value: "US", Count: 1, Visitors: 1},
			},
		},
		{
			typ: "event",
			values: []MetricValue{
				{Value: "newsletter", Count: 1, Visitors: 1},
				{Value: "signup", Count: 1, Visitors: 1},
			},
		},
		{
			typ: "entry",
			values: []MetricValue{
				{Value: "/", Count: 2, Visitors: 2},
				{Value: "/blog", Count: 1, Visitors: 1},
				{Value: "/pricing", Count: 1, Visitors: 1},
			},
		},
		{
			typ: "exit",
			values: []MetricValue{
				{Value: "/", Count: 1, Visitors: 1},
				{Value: "/about", Count: 1, Visitors: 1},
				{Value: "/blog/1", Count: 1, Visitors: 1},
				{Value: "/pricing", Count: 1, Visitors: 1},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.typ, func(t *testing.T) {
			got, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: tc.typ, Limit: 20})
			if err != nil {
				t.Fatalf("Metrics(%s): %v", tc.typ, err)
			}
			if len(got) != len(tc.values) {
				t.Fatalf("values = %+v, want %+v", got, tc.values)
			}
			for i := range tc.values {
				if got[i] != tc.values[i] {
					t.Fatalf("value %d = %+v, want %+v", i, got[i], tc.values[i])
				}
			}
		})
	}
}

func TestMetricsSearchAndLimits(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	values, err := d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "path", Search: "blog"})
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if len(values) != 2 {
		t.Fatalf("search values = %+v", values)
	}

	values, err = d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "path", Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if len(values) != 2 || values[0].Value != "/about" {
		t.Fatalf("paged values = %+v", values)
	}

	if _, err := d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "nope"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown type error = %v", err)
	}
}

func TestEventsPage(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	page, err := d.svc.Events(ctx, d.dayQuery(10), EventsQuery{Page: 1, PageSize: 3})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if page.Total != 8 {
		t.Fatalf("total = %d, want 8", page.Total)
	}
	if len(page.Data) != 3 {
		t.Fatalf("len = %d, want 3", len(page.Data))
	}
	// Newest first: newsletter 12:00, pricing 11:00, "/" 10:30.
	if page.Data[0].EventName != "newsletter" || page.Data[1].URLPath != "/pricing" || page.Data[2].URLPath != "/" {
		t.Fatalf("order = %+v", page.Data)
	}
	if page.Data[0].CreatedAt != at(10, 12, 0) {
		t.Fatalf("createdAt = %d", page.Data[0].CreatedAt)
	}

	last, err := d.svc.Events(ctx, d.dayQuery(10), EventsQuery{Page: 3, PageSize: 3})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(last.Data) != 2 || last.Data[0].URLPath != "/blog/1" {
		t.Fatalf("last page = %+v", last.Data)
	}

	filtered, err := d.svc.Events(ctx, d.dayQuery(10), EventsQuery{Event: "signup"})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if filtered.Total != 1 || filtered.Data[0].Props != `{"plan":"pro"}` {
		t.Fatalf("signup page = %+v", filtered)
	}

	if _, err := d.svc.Events(ctx, d.dayQuery(10), EventsQuery{Type: "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad type error = %v", err)
	}
}

func TestSessionsPage(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	page, err := d.svc.Sessions(ctx, d.dayQuery(10), SessionsQuery{PageSize: 10})
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if page.Total != 4 || len(page.Data) != 4 {
		t.Fatalf("page = %+v", page)
	}
	// Most recent activity first: sD 12:00, sA 11:00, sB 10:30, sC 09:10.
	order := []string{"sD", "sA", "sB", "sC"}
	for i, id := range order {
		if page.Data[i].ID != id {
			t.Fatalf("row %d = %s, want %s", i, page.Data[i].ID, id)
		}
	}
	if page.Data[0].Pageviews != 0 || page.Data[0].Events != 1 {
		t.Fatalf("sD = %+v", page.Data[0])
	}
	if page.Data[1].Pageviews != 3 || page.Data[1].Events != 1 || page.Data[1].Visits != 2 {
		t.Fatalf("sA = %+v", page.Data[1])
	}
	if page.Data[1].Duration != 3600 {
		t.Fatalf("sA duration = %d, want 3600", page.Data[1].Duration)
	}

	search, err := d.svc.Sessions(ctx, d.dayQuery(10), SessionsQuery{Search: "Chrome"})
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if search.Total != 2 {
		t.Fatalf("chrome sessions = %d, want 2", search.Total)
	}
}

func TestSessionDetail(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))

	detail, err := d.svc.Session(context.Background(), d.site.ID, "sA")
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if len(detail.Events) != 5 {
		t.Fatalf("events = %d, want 5 (includes the previous-day page view)", len(detail.Events))
	}
	if len(detail.Visits) != 3 {
		t.Fatalf("visits = %+v", detail.Visits)
	}
	second := detail.Visits[1]
	if second.ID != "v1" || second.Entry != "/" || second.Exit != "/about" || second.Pageviews != 2 || second.Events != 1 {
		t.Fatalf("visit 1 = %+v", second)
	}
	if second.StartAt != at(10, 10, 0) || second.EndAt != at(10, 10, 6) {
		t.Fatalf("visit 1 range = %+v", second)
	}
	if detail.Session.Browser != "Chrome" {
		t.Fatalf("session = %+v", detail.Session)
	}

	if _, err := d.svc.Session(context.Background(), d.site.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session error = %v", err)
	}
}

func TestTimezoneDayBuckets(t *testing.T) {
	// Shanghai is UTC+8: 16:30 UTC on Jan 10 is 00:30 local on Jan 11.
	st, err := store.Open(filepath.Join(t.TempDir(), "tz.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Shanghai", "", "Asia/Shanghai")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "a", VisitID: "v1", CreatedAt: time.Date(2026, 1, 10, 15, 30, 0, 0, time.UTC).Unix(), EventType: 1, URLPath: "/late"},
		{WebsiteID: site.ID, SessionID: "b", VisitID: "v2", CreatedAt: time.Date(2026, 1, 10, 16, 30, 0, 0, time.UTC).Unix(), EventType: 1, URLPath: "/early"},
	}
	sessions := []store.Session{
		{ID: "a", WebsiteID: site.ID, CreatedAt: time.Date(2026, 1, 10, 15, 30, 0, 0, time.UTC).Unix()},
		{ID: "b", WebsiteID: site.ID, CreatedAt: time.Date(2026, 1, 10, 16, 30, 0, 0, time.UTC).Unix()},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	loc, _ := time.LoadLocation("Asia/Shanghai")
	svc := New(st, Options{Now: func() time.Time { return baseDay }, Logger: newTestLogger()})

	q := Query{
		WebsiteID: site.ID,
		Start:     time.Date(2026, 1, 10, 0, 0, 0, 0, loc).Unix(),
		End:       time.Date(2026, 1, 12, 0, 0, 0, 0, loc).Unix(),
		Unit:      UnitDay,
		Loc:       loc,
	}
	series, err := svc.Pageviews(ctx, q)
	if err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	if len(series.Series) != 2 {
		t.Fatalf("buckets = %+v", series.Series)
	}
	wantStart := time.Date(2026, 1, 10, 0, 0, 0, 0, loc).Unix() * 1000
	if series.Series[0].T != wantStart || series.Series[0].Pageviews != 1 {
		t.Fatalf("bucket 0 = %+v, want start %d", series.Series[0], wantStart)
	}
	if series.Series[1].Pageviews != 1 {
		t.Fatalf("bucket 1 = %+v", series.Series[1])
	}
}

func TestRealtime(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 5, 0, 0, time.UTC)
	d := newDataset(t, "UTC", now)
	ctx := context.Background()

	extraSessions := []store.Session{
		{ID: "r1", WebsiteID: d.site.ID, Country: "CN", CreatedAt: now.Add(-2 * time.Minute).Unix()},
		{ID: "r2", WebsiteID: d.site.ID, Country: "US", CreatedAt: now.Add(-time.Minute).Unix()},
		{ID: "r3", WebsiteID: d.site.ID, Country: "JP", CreatedAt: now.Add(-30 * time.Second).Unix()},
	}
	extraEvents := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "r1", VisitID: "rv1", CreatedAt: now.Add(-2 * time.Minute).Unix(), EventType: 1, URLPath: "/"},
		{WebsiteID: d.site.ID, SessionID: "r2", VisitID: "rv2", CreatedAt: now.Add(-time.Minute).Unix(), EventType: 1, URLPath: "/pricing"},
		{WebsiteID: d.site.ID, SessionID: "r3", VisitID: "rv3", CreatedAt: now.Add(-30 * time.Second).Unix(), EventType: 2, URLPath: "/", EventName: "ping"},
	}
	if err := d.st.WriteBatch(ctx, extraSessions, extraEvents); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	rt, err := d.svc.Realtime(ctx, d.site.ID, time.UTC, 5)
	if err != nil {
		t.Fatalf("Realtime: %v", err)
	}
	if rt.Visitors != 2 || rt.Pageviews != 2 {
		t.Fatalf("counts = visitors %d pageviews %d", rt.Visitors, rt.Pageviews)
	}
	if len(rt.Series) != 30 {
		t.Fatalf("series buckets = %d, want 30", len(rt.Series))
	}
	// 12:03 event is bucket 27, 12:04 is bucket 28 (anchor 11:36).
	if rt.Series[27].Pageviews != 1 || rt.Series[28].Pageviews != 1 {
		t.Fatalf("series = %+v", rt.Series[26:30])
	}
	if len(rt.Pages) != 2 || len(rt.Referrers) != 1 || rt.Referrers[0].Value != "(direct)" {
		t.Fatalf("breakdowns = %+v / %+v", rt.Pages, rt.Referrers)
	}
	if len(rt.Countries) != 2 {
		t.Fatalf("countries = %+v", rt.Countries)
	}
	if rt.UpdatedAt != now.Unix()*1000 {
		t.Fatalf("updatedAt = %d", rt.UpdatedAt)
	}
}

func TestExportCSV(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	var buf bytes.Buffer
	if err := d.svc.Export(ctx, d.dayQuery(10), ExportQuery{}, &buf); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("missing UTF-8 BOM")
	}
	body := strings.TrimPrefix(buf.String(), "\uFEFF")
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(records) != 9 {
		t.Fatalf("rows = %d, want 9 (header + 8)", len(records))
	}
	if len(records[0]) != 26 {
		t.Fatalf("columns = %d, want 26", len(records[0]))
	}
	wantHeader := []string{"created_at", "date", "url_path", "url_query", "page_title", "referrer_domain",
		"country", "region", "city", "browser", "os", "device", "screen", "language",
		"event_type", "event_name", "tag", "session_id", "visit_id", "props",
		"gclid", "fbclid", "msclkid", "ttclid", "li_fat_id", "twclid"}
	for i, name := range wantHeader {
		if records[0][i] != name {
			t.Fatalf("header[%d] = %q, want %q", i, records[0][i], name)
		}
	}
	// Chronological order: the first event is the 09:00 /blog page view.
	if records[1][2] != "/blog" || records[1][14] != "pageview" {
		t.Fatalf("first row = %+v", records[1])
	}
	if records[1][3] != "" || records[1][19] != "{}" {
		t.Fatalf("first row columns = %+v", records[1])
	}

	buf.Reset()
	q := d.dayQuery(10)
	q.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}}
	if err := d.svc.Export(ctx, q, ExportQuery{}, &buf); err != nil {
		t.Fatalf("Export filtered: %v", err)
	}
	records, err = csv.NewReader(strings.NewReader(strings.TrimPrefix(buf.String(), "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(records) != 7 {
		t.Fatalf("chrome rows = %d, want 6 data rows", len(records)-1)
	}
}

func TestFilterValidation(t *testing.T) {
	cases := []string{
		"nope:eq:x",
		"path:bogus:x",
		"entry:eq:/",
		"path",
		"country:in:",
	}
	for _, raw := range cases {
		if _, err := ParseFilter(raw); err == nil {
			t.Errorf("ParseFilter(%q) = nil error", raw)
		}
	}

	valid := []string{"path:eq:/", "referrer:contains:goo", "country:in:CN,US", "channel:eq:Direct"}
	for _, raw := range valid {
		if _, err := ParseFilter(raw); err != nil {
			t.Errorf("ParseFilter(%q): %v", raw, err)
		}
	}
}

func TestBucketCap(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := Query{
		WebsiteID: d.site.ID,
		Start:     baseDay.Unix(),
		End:       baseDay.AddDate(1, 0, 0).Unix(),
		Unit:      UnitHour,
		Loc:       time.UTC,
	}
	if _, err := d.svc.Pageviews(context.Background(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hourly five-year error = %v", err)
	}
}
