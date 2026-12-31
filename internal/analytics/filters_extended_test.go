package analytics

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func seedFilterExtensionData(t *testing.T, d *dataset) {
	t.Helper()
	sessions := []store.Session{
		{ID: "sX", WebsiteID: d.site.ID, Browser: "Chrome", OS: "Linux", Device: "desktop", DistinctID: "user-42", Props: `{"plan":"pro","meta":{"tier":"gold"},"deep":{"level":{"three":"ok"}}}`, CreatedAt: at(10, 13, 0)},
		{ID: "sY", WebsiteID: d.site.ID, Browser: "Firefox", OS: "macOS", Device: "mobile", DistinctID: "user-7", Props: `{"plan":"free"}`, CreatedAt: at(10, 13, 0)},
	}
	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "sX", VisitID: "vX1", CreatedAt: at(10, 13, 1), EventType: 1, URLPath: "/pricing", URLQuery: "utm_source=news", PageTitle: "Pricing – Trickle", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sX", VisitID: "vX2", CreatedAt: at(10, 13, 2), EventType: 1, URLPath: "/docs", PageTitle: "Docs", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sY", VisitID: "vY1", CreatedAt: at(10, 13, 3), EventType: 1, URLPath: "/blog", URLQuery: "utm_source=twitter", PageTitle: "Blog post", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sY", VisitID: "vY2", CreatedAt: at(10, 13, 4), EventType: 1, URLPath: "/pricing", PageTitle: "Pricing old", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sY", VisitID: "vY2", CreatedAt: at(10, 13, 5), EventType: 1, URLPath: "/checkout", PageTitle: "Checkout", Hostname: "example.com"},
	}
	if err := d.st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func TestExtendedFilterFieldsAndOps(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	seedFilterExtensionData(t, d)
	ctx := context.Background()

	cases := []struct {
		name    string
		filters []Filter
		match   string
		search  string
		wantPV  int64
	}{
		{name: "query equals", filters: []Filter{{Field: "query", Op: "eq", Value: "utm_source=news"}}, wantPV: 1},
		{name: "title contains", filters: []Filter{{Field: "title", Op: "contains", Value: "Pricing"}}, wantPV: 2},
		{name: "distinct id", filters: []Filter{{Field: "distinct_id", Op: "eq", Value: "user-42"}}, wantPV: 2},
		{name: "session property", filters: []Filter{{Field: "sprop.plan", Op: "eq", Value: "pro"}}, wantPV: 2},
		{name: "nested session property", filters: []Filter{{Field: "sprop.meta.tier", Op: "eq", Value: "gold"}}, wantPV: 2},
		{name: "three level session property", filters: []Filter{{Field: "sprop.deep.level.three", Op: "eq", Value: "ok"}}, wantPV: 2},
		{name: "entry page uses visit first pageview", filters: []Filter{{Field: "distinct_id", Op: "eq", Value: "user-7"}, {Field: "entry_page", Op: "eq", Value: "/pricing"}}, wantPV: 2},
		{name: "entry page ignores later pageview", filters: []Filter{{Field: "distinct_id", Op: "eq", Value: "user-7"}, {Field: "entry_page", Op: "eq", Value: "/checkout"}}, wantPV: 0},
		{name: "exit page uses visit last pageview", filters: []Filter{{Field: "distinct_id", Op: "eq", Value: "user-7"}, {Field: "exit_page", Op: "eq", Value: "/checkout"}}, wantPV: 2},
		{name: "exit page ignores entry pageview", filters: []Filter{{Field: "distinct_id", Op: "eq", Value: "user-7"}, {Field: "exit_page", Op: "eq", Value: "/pricing"}}, wantPV: 0},
		{name: "not contains", filters: []Filter{{Field: "distinct_id", Op: "eq", Value: "user-42"}, {Field: "query", Op: "not_contains", Value: "utm_source="}}, wantPV: 1},
		{name: "and default needs both", filters: []Filter{{Field: "query", Op: "eq", Value: "utm_source=news"}, {Field: "title", Op: "eq", Value: "Docs"}}, wantPV: 0},
		{name: "or matches either", filters: []Filter{{Field: "query", Op: "eq", Value: "utm_source=news"}, {Field: "title", Op: "eq", Value: "Docs"}}, match: FilterMatchAny, wantPV: 2},
		{name: "or stays inside filter group when combined with search", filters: []Filter{{Field: "query", Op: "contains", Value: "twitter"}, {Field: "title", Op: "eq", Value: "Docs"}}, match: FilterMatchAny, search: "Pricing", wantPV: 0},
		{name: "injection is a bound value", filters: []Filter{{Field: "title", Op: "contains", Value: `' OR 1=1 --`}}, wantPV: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := d.dayQuery(10)
			q.Filters = tc.filters
			q.Match = tc.match
			q.Search = tc.search
			stats, err := d.svc.Stats(ctx, q, false)
			if err != nil {
				t.Fatalf("Stats: %v", err)
			}
			if stats.Pageviews != tc.wantPV {
				t.Fatalf("pageviews = %d, want %d", stats.Pageviews, tc.wantPV)
			}
		})
	}
}

func TestExtendedFiltersAcrossEndpoints(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	seedFilterExtensionData(t, d)
	ctx := context.Background()

	q := d.dayQuery(10)
	q.Filters = []Filter{{Field: "sprop.plan", Op: "eq", Value: "pro"}}

	series, err := d.svc.PageviewsWithCompare(ctx, q, false)
	if err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	var pv int64
	for _, p := range series.Series {
		pv += p.Pageviews
	}
	if pv != 2 {
		t.Fatalf("series pageviews = %d, want 2", pv)
	}

	metrics, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "path", Limit: 20})
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if len(metrics) != 2 {
		t.Fatalf("metrics = %+v, want two paths", metrics)
	}

	events, err := d.svc.Events(ctx, q, EventsQuery{PageSize: 50})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if events.Total != 2 {
		t.Fatalf("events total = %d, want 2", events.Total)
	}

	sessions, err := d.svc.Sessions(ctx, q, SessionsQuery{PageSize: 20})
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if sessions.Total != 1 || len(sessions.Data) != 1 || sessions.Data[0].ID != "sX" {
		t.Fatalf("sessions = %+v, want sX only", sessions)
	}

	var buf bytes.Buffer
	if err := d.svc.Export(ctx, q, ExportQuery{}, &buf); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if strings.Count(strings.TrimSpace(buf.String()), "\n") != 2 {
		t.Fatalf("export lines = %q, want header + 2 rows", buf.String())
	}

	if _, err := d.svc.Vitals(ctx, q, VitalsQuery{}); err != nil {
		t.Fatalf("Vitals: %v", err)
	}
}

func TestExtendedFilterValidation(t *testing.T) {
	for _, raw := range []string{
		"sprop.deep.a.b.c:eq:x",
		"sprop.bad-key:eq:x",
		"sprop.:eq:x",
		"sprop.a:regex:x",
		"path:regex:x",
		"bogus:eq:x",
	} {
		if _, err := ParseFilter(raw); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseFilter(%q) err = %v, want ErrInvalid", raw, err)
		}
	}

	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)
	q.Match = "sometimes"
	if _, err := d.svc.Stats(context.Background(), q, false); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid match err = %v, want ErrInvalid", err)
	}
	q = d.dayQuery(10)
	for i := 0; i < 11; i++ {
		q.Filters = append(q.Filters, Filter{Field: "path", Op: "eq", Value: "/"})
	}
	if _, err := d.svc.Stats(context.Background(), q, false); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many filters err = %v, want ErrInvalid", err)
	}
}
