package analytics

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestClickIDMetricsFiltersAndEvents(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(13*24*time.Hour+12*time.Hour))
	ctx := context.Background()

	sessions := []store.Session{{
		ID: "click-s1", WebsiteID: d.site.ID, DistinctID: "click-visitor",
		Browser: "Chrome", Country: "CN", CreatedAt: at(13, 10, 0),
	}}
	events := []store.Event{
		{
			WebsiteID: d.site.ID, SessionID: "click-s1", VisitID: "vClick",
			CreatedAt: at(13, 10, 0), EventType: store.EventTypePageView,
			URLPath: "/landing", Hostname: "example.com",
			Gclid: "G1", Fbclid: "F1", Msclkid: "M1", Ttclid: "T1", LiFatID: "L1", Twclid: "W1",
		},
		{WebsiteID: d.site.ID, SessionID: "click-s1", VisitID: "vClick", CreatedAt: at(13, 10, 1), EventType: store.EventTypePageView, URLPath: "/pricing", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "click-s1", VisitID: "vClick", CreatedAt: at(13, 10, 2), EventType: store.EventTypePageView, URLPath: "/checkout", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "click-s1", VisitID: "vDirect", CreatedAt: at(13, 10, 10), EventType: store.EventTypePageView, URLPath: "/direct", Hostname: "example.com"},
		// A historical-style event with a raw msclkid but no entry value: the
		// metric/filter expression must fall back to the raw column.
		{WebsiteID: d.site.ID, SessionID: "click-s1", VisitID: "vRaw", CreatedAt: at(13, 10, 20), EventType: store.EventTypePageView, URLPath: "/raw", Hostname: "example.com", Msclkid: "MRAW"},
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if _, err := d.st.Writer().ExecContext(ctx,
		`UPDATE event SET entry_msclkid = '' WHERE website_id = ? AND visit_id = 'vRaw'`, d.site.ID); err != nil {
		t.Fatalf("clear entry_msclkid: %v", err)
	}

	q := Query{WebsiteID: d.site.ID, Start: at(13, 0, 0), End: at(14, 0, 0), Unit: UnitDay, Loc: time.UTC}

	metricCases := []struct {
		typ  string
		want []MetricValue
	}{
		{"gclid", []MetricValue{{Value: "G1", Count: 3, Visitors: 1}, {Value: "(not set)", Count: 2, Visitors: 1}}},
		{"fbclid", []MetricValue{{Value: "F1", Count: 3, Visitors: 1}, {Value: "(not set)", Count: 2, Visitors: 1}}},
		{"msclkid", []MetricValue{{Value: "M1", Count: 3, Visitors: 1}, {Value: "(not set)", Count: 1, Visitors: 1}, {Value: "MRAW", Count: 1, Visitors: 1}}},
		{"ttclid", []MetricValue{{Value: "T1", Count: 3, Visitors: 1}, {Value: "(not set)", Count: 2, Visitors: 1}}},
		{"li_fat_id", []MetricValue{{Value: "L1", Count: 3, Visitors: 1}, {Value: "(not set)", Count: 2, Visitors: 1}}},
		{"twclid", []MetricValue{{Value: "W1", Count: 3, Visitors: 1}, {Value: "(not set)", Count: 2, Visitors: 1}}},
	}
	for _, tc := range metricCases {
		got, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: tc.typ, Limit: 20})
		if err != nil {
			t.Fatalf("Metrics(%s): %v", tc.typ, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("Metrics(%s) = %+v, want %+v", tc.typ, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("Metrics(%s)[%d] = %+v, want %+v", tc.typ, i, got[i], tc.want[i])
			}
		}
	}

	// Click IDs must not reclassify the marketing channel.
	channels, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "channel", Limit: 20})
	if err != nil {
		t.Fatalf("Metrics(channel): %v", err)
	}
	if len(channels) != 1 || channels[0] != (MetricValue{Value: "Direct", Count: 5, Visitors: 1}) {
		t.Fatalf("channels = %+v, want only Direct with 5 pageviews", channels)
	}

	filterCases := []struct {
		field, value string
		pageviews    int64
	}{
		{"gclid", "G1", 3},
		{"fbclid", "F1", 3},
		{"msclkid", "M1", 3},
		{"ttclid", "T1", 3},
		{"li_fat_id", "L1", 3},
		{"twclid", "W1", 3},
		{"msclkid", "MRAW", 1},
		{"gclid", "(not set)", 2},
	}
	for _, tc := range filterCases {
		qf := q
		qf.Filters = []Filter{{Field: tc.field, Op: "eq", Value: tc.value}}
		stats, err := d.svc.Stats(ctx, qf, false)
		if err != nil {
			t.Fatalf("Stats(%s=%s): %v", tc.field, tc.value, err)
		}
		if stats.Pageviews != tc.pageviews {
			t.Fatalf("Stats(%s=%s) pageviews = %d, want %d", tc.field, tc.value, stats.Pageviews, tc.pageviews)
		}
	}
	for _, field := range []string{"gclid", "fbclid", "msclkid", "ttclid", "li_fat_id", "twclid"} {
		if _, err := ParseFilter(field + ":eq:value"); err != nil {
			t.Fatalf("ParseFilter(%s): %v", field, err)
		}
	}

	// Event API returns the raw per-event click IDs (not the entry copy).
	pages, err := d.svc.Events(ctx, q, EventsQuery{PageSize: 50})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if pages.Total != 5 {
		t.Fatalf("events total = %d, want 5", pages.Total)
	}
	byPath := make(map[string]store.Event, len(pages.Data))
	for _, e := range pages.Data {
		byPath[e.URLPath] = e
	}
	landing := byPath["/landing"]
	if landing.Gclid != "G1" || landing.Fbclid != "F1" || landing.Msclkid != "M1" ||
		landing.Ttclid != "T1" || landing.LiFatID != "L1" || landing.Twclid != "W1" {
		t.Fatalf("landing click ids = %+v", landing)
	}
	pricing := byPath["/pricing"]
	if pricing.Gclid != "" || pricing.Fbclid != "" || pricing.Msclkid != "" ||
		pricing.Ttclid != "" || pricing.LiFatID != "" || pricing.Twclid != "" {
		t.Fatalf("pricing raw click ids = %+v, want empty", pricing)
	}
	if raw := byPath["/raw"]; raw.Msclkid != "MRAW" {
		t.Fatalf("raw event msclkid = %q, want MRAW", raw.Msclkid)
	}

	// JSON keys use the canonical parameter names and expose no entry_* copy.
	encoded, err := json.Marshal(pages.Data)
	if err != nil {
		t.Fatalf("marshal events: %v", err)
	}
	var rawEvents []map[string]any
	if err := json.Unmarshal(encoded, &rawEvents); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	var rawLanding map[string]any
	for _, e := range rawEvents {
		if e["urlPath"] == "/landing" {
			rawLanding = e
		}
		for key := range e {
			if strings.HasPrefix(strings.ToLower(key), "entry") {
				t.Fatalf("event JSON exposes entry column %q", key)
			}
		}
	}
	if rawLanding == nil {
		t.Fatal("landing event missing from JSON")
	}
	for key, want := range map[string]string{
		"gclid": "G1", "fbclid": "F1", "msclkid": "M1",
		"ttclid": "T1", "li_fat_id": "L1", "twclid": "W1",
	} {
		got, ok := rawLanding[key]
		if !ok || got != want {
			t.Fatalf("event JSON %q = %v (present=%v), want %q", key, got, ok, want)
		}
	}

	// Session detail and visitor timeline run their own event queries; both
	// must scan the click columns too.
	detail, err := d.svc.Session(ctx, d.site.ID, "click-s1")
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	var foundLanding bool
	for _, e := range detail.Events {
		if e.URLPath == "/landing" {
			foundLanding = true
			if e.Gclid != "G1" || e.Twclid != "W1" {
				t.Fatalf("session detail landing click ids = %+v", e)
			}
		}
	}
	if !foundLanding {
		t.Fatal("session detail missing landing event")
	}

	profile, err := d.svc.VisitorProfile(ctx, q, VisitorQuery{DistinctID: "click-visitor"})
	if err != nil {
		t.Fatalf("VisitorProfile: %v", err)
	}
	var foundRaw, foundLandingTimeline bool
	for _, e := range profile.Timeline {
		switch e.URLPath {
		case "/raw":
			foundRaw = true
			if e.Msclkid != "MRAW" {
				t.Fatalf("timeline raw msclkid = %q, want MRAW", e.Msclkid)
			}
		case "/landing":
			foundLandingTimeline = true
			if e.LiFatID != "L1" {
				t.Fatalf("timeline landing li_fat_id = %q, want L1", e.LiFatID)
			}
		}
	}
	if !foundRaw || !foundLandingTimeline {
		t.Fatalf("visitor timeline missing events: raw=%v landing=%v", foundRaw, foundLandingTimeline)
	}
}
