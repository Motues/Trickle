package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/retention"
	"github.com/Motues/trickle/internal/store"
)

const testPassword = "test-password"

var testPasswordHash = func() string {
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		panic(err)
	}
	return hash
}()

type testServer struct {
	ts        *httptest.Server
	st        *store.Store
	ing       *ingest.Ingester
	site      *store.Website
	auth      *auth.Manager
	srv       *Server
	retention *retention.Manager
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	return newTestServerConfig(t, nil)
}

// newTestServerConfig builds the standard test server, optionally adjusting the
// configuration (used to exercise the collection throttles with small limits).
func newTestServerConfig(t *testing.T, mutate func(*config.Config)) *testServer {
	t.Helper()
	return newTestServerLogging(t, mutate, nil)
}

// newTestServerLogging is newTestServerConfig with a custom logger, so tests can
// assert on the lines the server emits.
func newTestServerLogging(t *testing.T, mutate func(*config.Config), log *slog.Logger) *testServer {
	t.Helper()
	return newTestServerWithOptions(t, mutate, log, nil)
}

// newTestServerWithOptions also lets a test adjust the collector options, e.g.
// to point the online GeoIP providers at an httptest server.
func newTestServerWithOptions(t *testing.T, mutate func(*config.Config), log *slog.Logger, configureCollector func(*collect.Options)) *testServer {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "api.db")
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Test", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	if log == nil {
		log = quietLogger()
	}
	ing := ingest.New(st, ingest.Options{QueueSize: 256, BatchSize: 32, FlushInterval: 5 * time.Millisecond, Logger: log})
	ing.Start()

	collectorOptions := collect.Options{
		Secret:       []byte("test-secret"),
		SaltRotation: "month",
		Logger:       log,
	}
	if configureCollector != nil {
		configureCollector(&collectorOptions)
	}
	col := collect.New(st, ing, nil, collectorOptions)

	cfg := config.Config{
		Addr:           ":0",
		DBPath:         dbPath,
		ClientIPHeader: "X-Forwarded-For",
		TrustedProxies: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.0/8"),
			netip.MustParsePrefix("::1/128"),
		},
		QueueSize:     256,
		BatchSize:     32,
		FlushInterval: 5 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&cfg)
	}

	if _, err := st.CreateUser(ctx, "admin", testPasswordHash, "admin"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	authMgr := auth.NewManager([]byte("test-secret"), auth.DefaultTTL, st)
	analyticsSvc := analytics.New(st, analytics.Options{Logger: log})
	ret := retention.New(st, retention.Options{
		RetentionDays:   cfg.RetentionDays,
		Interval:        cfg.RetentionInterval,
		VacuumThreshold: cfg.RetentionVacuumThreshold,
		Logger:          log,
	})

	return newTestServerWithDeps(t, testServerDeps{
		config:    cfg,
		store:     st,
		ingester:  ing,
		collector: col,
		auth:      authMgr,
		analytics: analyticsSvc,
		retention: ret,
		logger:    log,
		site:      site,
	})
}

type testServerDeps struct {
	config    config.Config
	store     *store.Store
	ingester  *ingest.Ingester
	collector *collect.Collector
	auth      *auth.Manager
	analytics *analytics.Service
	retention *retention.Manager
	logger    *slog.Logger
	site      *store.Website
	webFS     fs.FS
}

func newTestServerWithDeps(t *testing.T, deps testServerDeps) *testServer {
	t.Helper()

	srv := New(Deps{
		Config:    deps.config,
		Store:     deps.store,
		Collector: deps.collector,
		Ingester:  deps.ingester,
		Auth:      deps.auth,
		Analytics: deps.analytics,
		Retention: deps.retention,
		Logger:    deps.logger,
		Version:   "test",
		WebFS:     deps.webFS,
	})
	ts := httptest.NewServer(srv.Handler())

	t.Cleanup(func() {
		ts.Close()
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = deps.ingester.Stop(stopCtx)
		_ = deps.store.Close()
	})

	return &testServer{ts: ts, st: deps.store, ing: deps.ingester, site: deps.site, auth: deps.auth, srv: srv, retention: deps.retention}
}

func (s *testServer) event(typ, url string) map[string]any {
	if typ == "" {
		typ = collect.TypeEvent
	}
	return map[string]any{
		"type": typ,
		"payload": map[string]any{
			"website":  s.site.ID,
			"url":      url,
			"hostname": "example.com",
			"title":    "Test",
			"screen":   "1920x1080",
			"language": "zh-CN",
		},
	}
}

func doJSON(t *testing.T, method, url string, body any, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	return doClientJSON(t, http.DefaultClient, method, url, body, headers)
}

func doClientJSON(t *testing.T, client *http.Client, method, url string, body any, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// The Go default user-agent ("Go-http-client/1.1") is classified as a bot;
	// tests act like a browser unless they override the header.
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, resp.Header, payload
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

func TestSendAndCacheReuse(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/send", s.event("", "https://example.com/pricing"), nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	var first sendResponse
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if first.Cache == "" || first.SessionID == "" || first.VisitID == "" {
		t.Fatalf("incomplete response: %s", body)
	}

	waitEvents(t, s.st, s.site.ID, 1)

	status, _, body = doJSON(t, http.MethodPost, s.ts.URL+"/api/send",
		s.event("", "https://example.com/next"),
		map[string]string{"X-Umami-Cache": first.Cache},
	)
	if status != http.StatusOK {
		t.Fatalf("second status = %d", status)
	}
	var second sendResponse
	if err := json.Unmarshal(body, &second); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if second.SessionID != first.SessionID {
		t.Errorf("session changed: %q -> %q", first.SessionID, second.SessionID)
	}
	if second.VisitID != first.VisitID {
		t.Errorf("visit changed within the window")
	}

	waitEvents(t, s.st, s.site.ID, 2)
}

func TestCORSPreflight(t *testing.T) {
	s := newTestServer(t)

	status, header, _ := doJSON(t, http.MethodOptions, s.ts.URL+"/api/send", nil, map[string]string{
		"Origin":                         "https://example.com",
		"Access-Control-Request-Method":  "POST",
		"Access-Control-Request-Headers": "content-type",
	})
	if status != http.StatusNoContent {
		t.Fatalf("preflight status = %d", status)
	}
	if got := header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("allow-origin = %q", got)
	}
	allow := strings.ToLower(header.Get("Access-Control-Allow-Headers"))
	for _, want := range []string{"content-type", "x-umami-cache"} {
		if !strings.Contains(allow, want) {
			t.Errorf("allow-headers %q missing %q", allow, want)
		}
	}
}

func TestBotBeep(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/send",
		s.event("", "https://example.com/"),
		map[string]string{"User-Agent": "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"},
	)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(string(body), "beep") {
		t.Fatalf("body = %s, want beep", body)
	}

	time.Sleep(50 * time.Millisecond)
	if n, _ := s.st.CountEvents(context.Background(), s.site.ID); n != 0 {
		t.Fatalf("bot produced %d events", n)
	}
}

func TestSendUnknownWebsite(t *testing.T) {
	s := newTestServer(t)

	payload := s.event("", "https://example.com/")
	payload["payload"].(map[string]any)["website"] = "11111111-1111-4111-8111-111111111111"

	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/send", payload, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

func TestSendInvalidJSON(t *testing.T) {
	s := newTestServer(t)

	req, _ := http.NewRequest(http.MethodPost, s.ts.URL+"/api/send", strings.NewReader("{"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestBatch(t *testing.T) {
	s := newTestServer(t)

	batch := []map[string]any{
		s.event("", "https://example.com/a"),
		s.event("", "https://example.com/b"),
	}
	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/batch", batch, nil)
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	waitEvents(t, s.st, s.site.ID, 2)
}

func TestErrorTypeIsNoop(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/send",
		map[string]any{"type": "error", "payload": map[string]any{"website": s.site.ID, "message": "boom"}}, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if strings.TrimSpace(string(body)) != "{}" {
		t.Fatalf("body = %s", body)
	}

	time.Sleep(30 * time.Millisecond)
	if n, _ := s.st.CountEvents(context.Background(), s.site.ID); n != 0 {
		t.Fatalf("error report produced %d events", n)
	}
}

func TestScript(t *testing.T) {
	s := newTestServer(t)

	status, header, body := doJSON(t, http.MethodGet, s.ts.URL+"/script.js", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if ct := header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("content-type = %q", ct)
	}
	for _, want := range []string{"/api/send", "x-umami-cache"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("script missing %q", want)
		}
	}
	etag := header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}

	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/script.js", nil, map[string]string{"If-None-Match": etag})
	if status != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", status)
	}
}

func TestHealth(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/healthz", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}

	var health healthResponse
	if err := json.Unmarshal(body, &health); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !health.OK {
		t.Fatalf("health = %+v", health)
	}
	// Liveness is minimal and unauthenticated: no database, queue or config
	// details may leak. Readiness and metrics carry the dependency checks.
	if strings.TrimSpace(string(body)) != `{"ok":true}` {
		t.Fatalf("health body = %s, want minimal ok response", body)
	}
}

func TestAccessLogPolicy(t *testing.T) {
	t.Run("debug logs the resolved client address", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		s := newTestServerLogging(t, nil, logger)

		status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil,
			map[string]string{"X-Forwarded-For": "203.0.113.9"})
		if status != http.StatusOK {
			t.Fatalf("status = %d", status)
		}

		logs := buf.String()
		if !strings.Contains(logs, "level=DEBUG") {
			t.Errorf("successful request is not logged at debug: %s", logs)
		}
		// The reverse proxy address is 127.0.0.1 in tests; the log must show the
		// forwarded client instead of the peer.
		if !strings.Contains(logs, "ip=203.0.113.9") {
			t.Errorf("resolved client IP missing from log: %s", logs)
		}
		if strings.Contains(logs, "remote=") {
			t.Errorf("log still contains the raw remote address: %s", logs)
		}
	})

	t.Run("info drops 2xx but keeps 4xx", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		s := newTestServerLogging(t, nil, logger)

		if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil, nil); status != http.StatusOK {
			t.Fatalf("status = %d", status)
		}
		if strings.Contains(buf.String(), "msg=http") {
			t.Errorf("successful request was logged at info: %s", buf.String())
		}

		if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/missing", nil, nil); status != http.StatusUnauthorized {
			t.Fatalf("unauthenticated status = %d", status)
		}
		logs := buf.String()
		if !strings.Contains(logs, "msg=http") || !strings.Contains(logs, "status=401") {
			t.Errorf("failed request is missing from info log: %s", logs)
		}
	})
}

func TestSendRejectsGET(t *testing.T) {
	s := newTestServer(t)

	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/send", nil, nil)
	if status != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", status)
	}
}
