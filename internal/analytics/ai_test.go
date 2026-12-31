package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestAITrafficReportAndChannel(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	sessions := []store.Session{
		{ID: "sAI1", WebsiteID: d.site.ID, DistinctID: "ai-test", CreatedAt: at(10, 15, 0)},
		{ID: "sAI2", WebsiteID: d.site.ID, DistinctID: "ai-test", CreatedAt: at(10, 15, 0)},
		{ID: "sAI3", WebsiteID: d.site.ID, DistinctID: "ai-test", CreatedAt: at(10, 15, 0)},
		{ID: "sAI4", WebsiteID: d.site.ID, DistinctID: "ai-test", CreatedAt: at(10, 15, 0)},
		{ID: "sAI5", WebsiteID: d.site.ID, DistinctID: "ai-test", CreatedAt: at(10, 15, 0)},
		{ID: "sNormal", WebsiteID: d.site.ID, DistinctID: "ai-test", CreatedAt: at(10, 15, 0)},
	}
	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "sAI1", VisitID: "vAI1", CreatedAt: at(10, 15, 1), EventType: 1, URLPath: "/pricing", ReferrerDomain: "chatgpt.com"},
		{WebsiteID: d.site.ID, SessionID: "sAI2", VisitID: "vAI2", CreatedAt: at(10, 15, 1), EventType: 1, URLPath: "/blog", ReferrerDomain: "perplexity.ai"},
		{WebsiteID: d.site.ID, SessionID: "sAI2", VisitID: "vAI2", CreatedAt: at(10, 15, 11), EventType: 1, URLPath: "/docs"},
		{WebsiteID: d.site.ID, SessionID: "sAI3", VisitID: "vAI3", CreatedAt: at(10, 15, 1), EventType: 1, URLPath: "/docs", UTMSource: "claude.ai"},
		{WebsiteID: d.site.ID, SessionID: "sAI4", VisitID: "vAI4", CreatedAt: at(10, 15, 1), EventType: 1, URLPath: "/goog", ReferrerDomain: "google.com", GoogSrc: "ai-uk"},
		{WebsiteID: d.site.ID, SessionID: "sAI5", VisitID: "vAI5", CreatedAt: at(10, 15, 1), EventType: 1, URLPath: "/ad", OppRef: "1"},
		{WebsiteID: d.site.ID, SessionID: "sNormal", VisitID: "vNormal", CreatedAt: at(10, 15, 1), EventType: 1, URLPath: "/normal"},
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	q.Filters = []Filter{{Field: "distinct_id", Op: "eq", Value: "ai-test"}}
	// Restrict to the newly inserted sessions so the golden set does not
	// obscure the AI visit arithmetic.
	report, err := d.svc.AITraffic(ctx, q, AITrafficQuery{Limit: 20})
	if err != nil {
		t.Fatalf("AITraffic: %v", err)
	}
	if report.Totals.AIVisits != 5 || report.Totals.AIVisitors != 5 {
		t.Fatalf("ai visits/visitors = %d/%d, want 5/5", report.Totals.AIVisits, report.Totals.AIVisitors)
	}
	if report.Totals.AllVisits != 6 {
		t.Fatalf("all visits = %d, want 6", report.Totals.AllVisits)
	}
	if report.Totals.AIBounces != 4 || report.Totals.AITotalTime != 600 {
		t.Fatalf("bounces/totalTime = %d/%d, want 4/600", report.Totals.AIBounces, report.Totals.AITotalTime)
	}
	if report.Totals.Share != 5.0/6.0 || report.Totals.BounceRate != 0.8 || report.Totals.AvgDuration != 120 {
		t.Fatalf("rates = %+v", report.Totals)
	}

	providers := map[string]int64{}
	for _, row := range report.Providers {
		providers[row.Value] = row.Visits
		if row.Share <= 0 {
			t.Errorf("provider %s share = %v, want positive", row.Value, row.Share)
		}
	}
	if providers["ChatGPT"] != 2 || providers["Perplexity"] != 1 || providers["Claude"] != 1 || providers["Google"] != 1 {
		t.Fatalf("providers = %+v", providers)
	}
	channels := map[string]int64{}
	for _, row := range report.Channels {
		channels[row.Value] = row.Visits
	}
	if channels["AI assistant"] != 3 || channels["AI search"] != 1 || channels["Paid AI"] != 1 {
		t.Fatalf("channels = %+v", channels)
	}
	detections := map[string]int64{}
	for _, row := range report.Detections {
		detections[row.Value] = row.Visits
	}
	if detections["referrer"] != 2 || detections["utm_source"] != 1 || detections["google_tag"] != 1 || detections["ad_reference"] != 1 {
		t.Fatalf("detections = %+v", detections)
	}
	if len(report.EntryPages) != 5 {
		t.Fatalf("entry pages = %+v, want five", report.EntryPages)
	}
	var totalSeries int64
	for _, point := range report.Series {
		totalSeries += point.Visits
	}
	if totalSeries != 5 {
		t.Fatalf("series AI visits = %d, want 5", totalSeries)
	}

	// The main channel report adds LLM for AI assistants while AI search stays
	// Organic Search and paid AI stays in the paid category.
	channelQuery := q
	channelQuery.Filters = nil
	channelsMetric, err := d.svc.Metrics(ctx, channelQuery, MetricsQuery{Type: "channel", Limit: 20})
	if err != nil {
		t.Fatalf("Metrics(channel): %v", err)
	}
	gotChannels := map[string]int64{}
	for _, row := range channelsMetric {
		gotChannels[row.Value] = row.Count
	}
	if gotChannels["LLM"] != 4 {
		t.Fatalf("LLM channel count = %d, want 4 (3 assistant visits, one with 2 pageviews)", gotChannels["LLM"])
	}
	if gotChannels["Organic Search"] != 3 {
		t.Fatalf("Organic Search count = %d, want 3 (golden google pages + Google AI search)", gotChannels["Organic Search"])
	}
	if gotChannels["Paid Search"] != 1 {
		t.Fatalf("Paid Search count = %d, want 1 (ad reference)", gotChannels["Paid Search"])
	}

	filtered := q
	filtered.Filters = []Filter{{Field: "ai_provider", Op: "eq", Value: "ChatGPT"}}
	stats, err := d.svc.Stats(ctx, filtered, false)
	if err != nil {
		t.Fatalf("Stats(ai filter): %v", err)
	}
	if stats.Visits != 2 {
		t.Fatalf("ai_provider filter visits = %d, want 2", stats.Visits)
	}
}
