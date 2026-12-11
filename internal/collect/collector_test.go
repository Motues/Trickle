package collect

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/store"
)

const testUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type testEnv struct {
	st   *store.Store
	ing  *ingest.Ingester
	col  *Collector
	site *store.Website
	now  time.Time
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "collect.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	site, err := st.CreateWebsite(context.Background(), "Test", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	ing := ingest.New(st, ingest.Options{QueueSize: 64, BatchSize: 8, FlushInterval: 5 * time.Millisecond})
	ing.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(ctx)
	})

	env := &testEnv{
		st:   st,
		ing:  ing,
		site: site,
		now:  time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	}
	env.col = New(st, ing, nil, Options{
		Secret:       []byte("test-secret"),
		SaltRotation: "month",
		Now:          func() time.Time { return env.now },
	})
	return env
}

func testClient() Client {
	return Client{IP: "203.0.113.7", UserAgent: testUA}
}

func (e *testEnv) pageview(url, referrer string) *Request {
	return &Request{
		Type: TypeEvent,
		Payload: Payload{
			Website:  e.site.ID,
			URL:      url,
			Referrer: referrer,
			Hostname: "example.com",
			Title:    "Test page",
			Screen:   "1920x1080",
			Language: "zh-CN",
		},
	}
}

func waitEvents(t *testing.T, st *store.Store, siteID string, want int64) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		n, err := st.CountEvents(context.Background(), siteID)
		if err == nil && n >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	n, _ := st.CountEvents(context.Background(), siteID)
	t.Fatalf("timed out waiting for %d events, have %d", want, n)
}

func TestPageView(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	res, err := env.col.Handle(ctx, env.pageview(
		"https://example.com/pricing?utm_source=hn&utm_medium=social&utm_campaign=launch",
		"https://news.ycombinator.com/item?id=1",
	), testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(res.SessionID) != 32 || len(res.VisitID) != 32 {
		t.Fatalf("session/visit = %q/%q", res.SessionID, res.VisitID)
	}
	if res.Cache == "" {
		t.Fatal("empty cache token")
	}

	waitEvents(t, env.st, env.site.ID, 1)
	events, err := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}

	e := events[0]
	if e.EventType != store.EventTypePageView {
		t.Errorf("event type = %d", e.EventType)
	}
	if e.URLPath != "/pricing" {
		t.Errorf("path = %q", e.URLPath)
	}
	if e.URLQuery != "utm_source=hn&utm_medium=social&utm_campaign=launch" {
		t.Errorf("query = %q", e.URLQuery)
	}
	if e.UTMSource != "hn" || e.UTMMedium != "social" || e.UTMCampaign != "launch" {
		t.Errorf("utm = %q/%q/%q", e.UTMSource, e.UTMMedium, e.UTMCampaign)
	}
	if e.ReferrerDomain != "news.ycombinator.com" || e.ReferrerPath != "/item" {
		t.Errorf("referrer = %q %q", e.ReferrerDomain, e.ReferrerPath)
	}
	if e.Hostname != "example.com" || e.PageTitle != "Test page" {
		t.Errorf("hostname/title = %q/%q", e.Hostname, e.PageTitle)
	}
	if e.SessionID != res.SessionID || e.VisitID != res.VisitID {
		t.Errorf("event ids do not match the result")
	}
}

func TestSelfReferrerDropped(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	if _, err := env.col.Handle(ctx, env.pageview("https://example.com/a", "https://example.com/b"), testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	events, err := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if events[0].ReferrerDomain != "" || events[0].ReferrerPath != "" {
		t.Errorf("self referrer kept: %q %q", events[0].ReferrerDomain, events[0].ReferrerPath)
	}
}

func TestCustomEvent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	req := env.pageview("https://example.com/pricing", "")
	req.Payload.Name = "signup"
	req.Payload.Data = json.RawMessage(`{"plan":"pro","seats":3}`)
	req.Payload.Tag = "cta"

	res, err := env.col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	events, _ := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	e := events[0]
	if e.EventType != store.EventTypeCustom {
		t.Errorf("event type = %d", e.EventType)
	}
	if e.EventName != "signup" || e.Tag != "cta" {
		t.Errorf("name/tag = %q/%q", e.EventName, e.Tag)
	}
	if e.Props != `{"plan":"pro","seats":3}` {
		t.Errorf("props = %q", e.Props)
	}
	if e.SessionID != res.SessionID {
		t.Error("session mismatch")
	}
}

func TestPerformanceEvent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	lcp, cls := 1200.5, 0.03
	req := env.pageview("https://example.com/", "")
	req.Type = TypePerformance
	req.Payload.LCP = &lcp
	req.Payload.CLS = &cls

	if _, err := env.col.Handle(ctx, req, testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	events, _ := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	e := events[0]
	if e.EventType != store.EventTypePerformance {
		t.Errorf("event type = %d", e.EventType)
	}
	if e.LCP == nil || *e.LCP != lcp || e.CLS == nil || *e.CLS != cls {
		t.Errorf("vitals = %v/%v", e.LCP, e.CLS)
	}
	if e.Props != "{}" {
		t.Errorf("props = %q", e.Props)
	}
}

func TestIdentifyUpdatesSession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	req := env.pageview("https://example.com/", "")
	req.Type = TypeIdentify
	req.Payload.ID = "user-42"
	req.Payload.Data = json.RawMessage(`{"plan":"team"}`)

	res, err := env.col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var distinctID, props string
	for time.Now().Before(deadline) {
		err := env.st.Writer().QueryRowContext(ctx,
			`SELECT distinct_id, props FROM session WHERE id = ?`, res.SessionID).Scan(&distinctID, &props)
		if err == nil && distinctID == "user-42" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if distinctID != "user-42" || props != `{"plan":"team"}` {
		t.Fatalf("session identity = %q / %q", distinctID, props)
	}
}

func TestBotDropped(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	client := Client{IP: "203.0.113.7", UserAgent: "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"}
	res, err := env.col.Handle(ctx, env.pageview("https://example.com/", ""), client)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !res.Bot {
		t.Fatal("bot was not detected")
	}

	time.Sleep(50 * time.Millisecond)
	n, _ := env.st.CountEvents(ctx, env.site.ID)
	if n != 0 {
		t.Fatalf("bot produced %d events", n)
	}
}

func TestUnknownWebsite(t *testing.T) {
	env := newTestEnv(t)

	req := env.pageview("https://example.com/", "")
	req.Payload.Website = "00000000-0000-4000-8000-000000000000"

	_, err := env.col.Handle(context.Background(), req, testClient())
	if !errors.Is(err, ErrWebsiteNotFound) {
		t.Fatalf("Handle = %v, want ErrWebsiteNotFound", err)
	}
}

func TestInvalidPayload(t *testing.T) {
	env := newTestEnv(t)

	req := env.pageview("https://example.com/", "")
	unknown := &Request{Type: "unknown", Payload: req.Payload}
	if _, err := env.col.Handle(context.Background(), unknown, testClient()); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("unknown type = %v", err)
	}

	badURL := env.pageview("not-a-url", "")
	if _, err := env.col.Handle(context.Background(), badURL, testClient()); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("bad url = %v", err)
	}

	badProps := env.pageview("https://example.com/", "")
	badProps.Payload.Data = json.RawMessage(`["not","an","object"]`)
	if _, err := env.col.Handle(context.Background(), badProps, testClient()); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("array props = %v", err)
	}
}

func TestCacheTokenReuse(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	first, err := env.col.Handle(ctx, env.pageview("https://example.com/a", ""), testClient())
	if err != nil {
		t.Fatalf("first Handle: %v", err)
	}

	client := testClient()
	client.CacheToken = first.Cache

	env.now = env.now.Add(2 * time.Minute)
	second, err := env.col.Handle(ctx, env.pageview("https://example.com/b", ""), client)
	if err != nil {
		t.Fatalf("second Handle: %v", err)
	}

	if second.SessionID != first.SessionID {
		t.Errorf("session changed: %q -> %q", first.SessionID, second.SessionID)
	}
	if second.VisitID != first.VisitID {
		t.Errorf("visit changed within 30 minutes: %q -> %q", first.VisitID, second.VisitID)
	}
}

func TestVisitExpiresAfterInactivity(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	first, err := env.col.Handle(ctx, env.pageview("https://example.com/a", ""), testClient())
	if err != nil {
		t.Fatalf("first Handle: %v", err)
	}

	client := testClient()
	client.CacheToken = first.Cache

	env.now = env.now.Add(31 * time.Minute)
	second, err := env.col.Handle(ctx, env.pageview("https://example.com/b", ""), client)
	if err != nil {
		t.Fatalf("second Handle: %v", err)
	}

	if second.SessionID != first.SessionID {
		t.Errorf("session changed after inactivity: %q -> %q", first.SessionID, second.SessionID)
	}
	if second.VisitID == first.VisitID {
		t.Error("visit did not rotate after 31 minutes of inactivity")
	}
}

func TestInvalidCacheTokenIsIgnored(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	client := testClient()
	client.CacheToken = "garbage"

	res, err := env.col.Handle(ctx, env.pageview("https://example.com/", ""), client)
	if err != nil {
		t.Fatalf("Handle with garbage token: %v", err)
	}
	if res.SessionID == "" || res.VisitID == "" {
		t.Fatal("no ids returned")
	}
}

func TestHistoricalTimestamp(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	req := env.pageview("https://example.com/old", "")
	req.Payload.Timestamp = env.now.Add(-2 * time.Hour).Unix()

	if _, err := env.col.Handle(ctx, req, testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	events, _ := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if events[0].CreatedAt != req.Payload.Timestamp {
		t.Errorf("created_at = %d, want %d", events[0].CreatedAt, req.Payload.Timestamp)
	}

	// A timestamp far in the past is ignored rather than trusted.
	req.Payload.Timestamp = env.now.AddDate(-1, 0, 0).Unix()
	if _, err := env.col.Handle(ctx, req, testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 2)
	events, _ = env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if events[0].CreatedAt != env.now.Unix() {
		t.Errorf("old timestamp was trusted: %d", events[0].CreatedAt)
	}
}
