package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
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

func newClientSaltCollector(t *testing.T, env *testEnv, enabled bool, logger *slog.Logger) *Collector {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	col := New(env.st, env.ing, nil, Options{
		Secret:           []byte("test-secret"),
		SaltRotation:     "month",
		EnableClientSalt: enabled,
		Now:              func() time.Time { return env.now },
		Logger:           logger,
	})
	env.col = col
	return col
}

func saltRequest(env *testEnv, salt string) *Request {
	req := env.pageview("https://example.com/a", "")
	req.Payload.Salt = salt
	return req
}

func TestClientSaltSessionDerivation(t *testing.T) {
	env := newTestEnv(t)
	col := newClientSaltCollector(t, env, true, nil)
	ctx := context.Background()
	client := testClient()

	legacy := newIdentity([]byte("test-secret"), "month").session(env.site.ID, client.IP, client.UserAgent, env.now)

	first, err := col.Handle(ctx, saltRequest(env, "2026-12-10"), client)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if first.SessionID == legacy {
		t.Error("client salt did not participate in the session")
	}
	if len(first.SessionID) != 32 {
		t.Errorf("session length = %d, want 32", len(first.SessionID))
	}

	same, err := col.Handle(ctx, saltRequest(env, "2026-12-10"), client)
	if err != nil {
		t.Fatalf("Handle same salt: %v", err)
	}
	if same.SessionID != first.SessionID {
		t.Errorf("same salt produced a different session: %q vs %q", same.SessionID, first.SessionID)
	}

	trimmed, err := col.Handle(ctx, saltRequest(env, "  2026-12-10  "), client)
	if err != nil {
		t.Fatalf("Handle trimmed salt: %v", err)
	}
	if trimmed.SessionID != first.SessionID {
		t.Error("surrounding whitespace changed the session")
	}

	other, err := col.Handle(ctx, saltRequest(env, "2026-12-11"), client)
	if err != nil {
		t.Fatalf("Handle other salt: %v", err)
	}
	if other.SessionID == first.SessionID {
		t.Error("changing the client salt did not change the session")
	}

	// Invalid, empty and overlong values follow the documented fallbacks.
	for _, salt := range []string{"", "   ", "bad salt", "bad/salt", "bad|salt", "盐"} {
		res, err := col.Handle(ctx, saltRequest(env, salt), client)
		if err != nil {
			t.Fatalf("Handle salt %q: %v", salt, err)
		}
		if res.SessionID != legacy {
			t.Errorf("invalid salt %q changed the session: %q, want legacy %q", salt, res.SessionID, legacy)
		}
	}

	// An overlong valid salt is truncated to 64 bytes, not rejected.
	long := strings.Repeat("a", 64) + "suffix"
	capped, err := col.Handle(ctx, saltRequest(env, long), client)
	if err != nil {
		t.Fatalf("Handle long salt: %v", err)
	}
	exact, err := col.Handle(ctx, saltRequest(env, strings.Repeat("a", 64)), client)
	if err != nil {
		t.Fatalf("Handle exact salt: %v", err)
	}
	if capped.SessionID != exact.SessionID {
		t.Error("overlong salt was not truncated to 64 bytes")
	}
}

func TestClientSaltDisabledIgnoresPayload(t *testing.T) {
	env := newTestEnv(t)
	col := newClientSaltCollector(t, env, false, nil)
	ctx := context.Background()
	client := testClient()

	legacy := newIdentity([]byte("test-secret"), "month").session(env.site.ID, client.IP, client.UserAgent, env.now)
	res, err := col.Handle(ctx, saltRequest(env, "2026-12-10"), client)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if res.SessionID != legacy {
		t.Errorf("disabled client salt changed the session: %q, want %q", res.SessionID, legacy)
	}
}

func TestClientSaltInvalidatesCacheToken(t *testing.T) {
	env := newTestEnv(t)
	col := newClientSaltCollector(t, env, true, nil)
	ctx := context.Background()

	first, err := col.Handle(ctx, saltRequest(env, "salt-a"), testClient())
	if err != nil {
		t.Fatalf("first Handle: %v", err)
	}

	cached := testClient()
	cached.CacheToken = first.Cache
	env.now = env.now.Add(2 * time.Minute)
	second, err := col.Handle(ctx, saltRequest(env, "salt-b"), cached)
	if err != nil {
		t.Fatalf("second Handle: %v", err)
	}
	if second.SessionID == first.SessionID {
		t.Error("changed client salt kept the old session")
	}
	if second.VisitID == first.VisitID {
		t.Error("cache token survived a client salt change")
	}

	// The same salt still reuses its own visit token.
	cachedSecond := testClient()
	cachedSecond.CacheToken = second.Cache
	env.now = env.now.Add(2 * time.Minute)
	third, err := col.Handle(ctx, saltRequest(env, "salt-b"), cachedSecond)
	if err != nil {
		t.Fatalf("third Handle: %v", err)
	}
	if third.SessionID != second.SessionID || third.VisitID != second.VisitID {
		t.Errorf("same salt did not reuse the cached visit: %q/%q vs %q/%q",
			third.SessionID, third.VisitID, second.SessionID, second.VisitID)
	}
}

func TestClientSaltKeepsServerRotation(t *testing.T) {
	env := newTestEnv(t)
	col := newClientSaltCollector(t, env, true, nil)
	ctx := context.Background()

	first, err := col.Handle(ctx, saltRequest(env, "fixed-client-salt"), testClient())
	if err != nil {
		t.Fatalf("first Handle: %v", err)
	}
	env.now = env.now.AddDate(0, 1, 0)
	second, err := col.Handle(ctx, saltRequest(env, "fixed-client-salt"), testClient())
	if err != nil {
		t.Fatalf("second Handle: %v", err)
	}
	if second.SessionID == first.SessionID {
		t.Error("server salt rotation did not apply with a client salt")
	}
}

func TestClientSaltWebsiteIsolation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	second, err := env.st.CreateWebsite(ctx, "Second", "second.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	col := newClientSaltCollector(t, env, true, nil)

	first, err := col.Handle(ctx, saltRequest(env, "shared-salt"), testClient())
	if err != nil {
		t.Fatalf("first Handle: %v", err)
	}
	otherReq := env.pageview("https://second.example/", "")
	otherReq.Payload.Website = second.ID
	otherReq.Payload.Hostname = "second.example"
	otherReq.Payload.Salt = "shared-salt"
	other, err := col.Handle(ctx, otherReq, testClient())
	if err != nil {
		t.Fatalf("second Handle: %v", err)
	}
	if first.SessionID == other.SessionID {
		t.Error("the same client salt produced the same session on two websites")
	}
}

func TestClientSaltNotPersistedOrLogged(t *testing.T) {
	env := newTestEnv(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	col := newClientSaltCollector(t, env, true, logger)
	ctx := context.Background()
	const salt = "tracker-client-salt-9f3a"

	req := env.pageview("https://example.com/private-page?token=secret", "")
	req.Payload.Salt = salt
	res, err := col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	// The collection response never echoes the raw salt.
	for name, value := range map[string]string{
		"sessionId": res.SessionID,
		"visitId":   res.VisitID,
		"cache":     res.Cache,
	} {
		if strings.Contains(value, salt) {
			t.Errorf("response %s contains the raw salt: %q", name, value)
		}
	}

	// Neither the collector logs nor any stored column contain the raw salt.
	if strings.Contains(logs.String(), salt) {
		t.Errorf("logs contain the raw salt: %s", logs.String())
	}

	var id, websiteID, browser, os, device, screen, language, country, region, city, distinctID, props string
	if err := env.st.Writer().QueryRowContext(ctx,
		`SELECT id, website_id, browser, os, device, screen, language, country, region, city, distinct_id, props FROM session WHERE id = ?`, res.SessionID,
	).Scan(&id, &websiteID, &browser, &os, &device, &screen, &language, &country, &region, &city, &distinctID, &props); err != nil {
		t.Fatalf("read session row: %v", err)
	}
	for _, value := range []string{id, websiteID, browser, os, device, screen, language, country, region, city, distinctID, props} {
		if strings.Contains(value, salt) {
			t.Errorf("stored session value contains the raw salt: %q", value)
		}
	}

	var urlPath, urlQuery, pageTitle, hostname, referrerPath, referrerDomain, utmSource, utmMedium, utmCampaign, utmContent, utmTerm, eventName, tag, eventProps string
	if err := env.st.Writer().QueryRowContext(ctx,
		`SELECT url_path, url_query, page_title, hostname, referrer_path, referrer_domain, utm_source, utm_medium, utm_campaign, utm_content, utm_term, event_name, tag, props FROM event WHERE session_id = ?`, res.SessionID,
	).Scan(&urlPath, &urlQuery, &pageTitle, &hostname, &referrerPath, &referrerDomain, &utmSource, &utmMedium, &utmCampaign, &utmContent, &utmTerm, &eventName, &tag, &eventProps); err != nil {
		t.Fatalf("read event row: %v", err)
	}
	for _, value := range []string{urlPath, urlQuery, pageTitle, hostname, referrerPath, referrerDomain, utmSource, utmMedium, utmCampaign, utmContent, utmTerm, eventName, tag, eventProps} {
		if strings.Contains(value, salt) {
			t.Errorf("stored event value contains the raw salt: %q", value)
		}
	}
}
