package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestReferrerAttributionAcrossVisit(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(13*24*time.Hour+12*time.Hour))
	ctx := context.Background()

	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "vAttr", CreatedAt: at(13, 10, 0), EventType: 1, URLPath: "/landing", ReferrerDomain: "google.com", ReferrerPath: "/search", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "vAttr", CreatedAt: at(13, 10, 1), EventType: 1, URLPath: "/pricing", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "vAttr", CreatedAt: at(13, 10, 2), EventType: 2, URLPath: "/pricing", EventName: "signup", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "vDirect", CreatedAt: at(13, 10, 3), EventType: 1, URLPath: "/direct", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "vDirect", CreatedAt: at(13, 10, 4), EventType: 1, URLPath: "/direct-next", Hostname: "example.com"},
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := Query{WebsiteID: d.site.ID, Start: at(13, 0, 0), End: at(14, 0, 0), Unit: UnitDay, Loc: time.UTC}

	referrers, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "referrer", Limit: 20})
	if err != nil {
		t.Fatalf("Metrics(referrer): %v", err)
	}
	if len(referrers) != 2 || referrers[0] != (MetricValue{Value: "(direct)", Count: 2, Visitors: 1}) ||
		referrers[1] != (MetricValue{Value: "google.com", Count: 2, Visitors: 1}) {
		t.Fatalf("referrers = %+v", referrers)
	}

	channels, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "channel", Limit: 20})
	if err != nil {
		t.Fatalf("Metrics(channel): %v", err)
	}
	if len(channels) != 2 || channels[0] != (MetricValue{Value: "Direct", Count: 2, Visitors: 1}) ||
		channels[1] != (MetricValue{Value: "Organic Search", Count: 2, Visitors: 1}) {
		t.Fatalf("channels = %+v", channels)
	}

	q.Filters = []Filter{{Field: "referrer", Op: "eq", Value: "google.com"}}
	stats, err := d.svc.Stats(ctx, q, false)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Pageviews != 2 || stats.Visitors != 1 || stats.Visits != 1 {
		t.Fatalf("stats = %+v, want 2 pageviews from google.com", stats.Totals)
	}

	q.Filters = []Filter{{Field: "channel", Op: "eq", Value: "Organic Search"}}
	stats, err = d.svc.Stats(ctx, q, false)
	if err != nil {
		t.Fatalf("Stats(channel): %v", err)
	}
	if stats.Pageviews != 2 {
		t.Fatalf("channel stats = %+v, want 2 pageviews", stats.Totals)
	}

	q.Filters = nil

	pages, err := d.svc.Events(ctx, q, EventsQuery{PageSize: 50})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	attributed := 0
	for _, event := range pages.Data {
		if event.VisitID != "vAttr" {
			continue
		}
		attributed++
		if event.ReferrerDomain != "google.com" || event.ReferrerPath != "/search" {
			t.Fatalf("event %q referrer = %q %q, want google.com /search", event.URLPath, event.ReferrerDomain, event.ReferrerPath)
		}
	}
	if attributed != 3 {
		t.Fatalf("attributed events = %d, want 3", attributed)
	}
}
