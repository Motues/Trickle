//go:build e2e

// Package e2e drives a real browser against the real tracker script.
//
//	go test -tags e2e ./e2e -run TestOfficialTracker -v
//
// It needs Chrome or Edge installed; set TRICKLE_E2E_BROWSER to an explicit
// executable to override auto-detection.
package e2e

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/httpapi"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/store"
)

func findBrowser(t *testing.T) string {
	t.Helper()

	if path := os.Getenv("TRICKLE_E2E_BROWSER"); path != "" {
		return path
	}

	candidates := []string{
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	for _, name := range []string{"msedge", "chrome", "chromium", "google-chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}

	t.Skip("no Chrome/Edge installation found; set TRICKLE_E2E_BROWSER")
	return ""
}

func countEvents(t *testing.T, db *sql.DB, websiteID string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event WHERE website_id = ?`, websiteID).Scan(&n); err != nil {
		t.Fatalf("count events: %v", err)
	}
	return n
}

func TestOfficialTrackerCollectsEvents(t *testing.T) {
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "e2e.db")

	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "E2E", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	level := slog.LevelError
	if os.Getenv("TRICKLE_E2E_DEBUG") != "" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ing := ingest.New(st, ingest.Options{
		QueueSize:     4096,
		BatchSize:     64,
		FlushInterval: 10 * time.Millisecond,
		Logger:        log,
	})
	ing.Start()
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = ing.Stop(stopCtx)
	}()

	col := collect.New(st, ing, nil, collect.Options{
		Secret:       []byte("e2e-secret"),
		SaltRotation: "month",
		Logger:       log,
	})

	// The pages are served from 127.0.0.1, so give the website that domain.
	// The first page still uses data-website-id; the second one omits it and
	// must be resolved from the request hostname.
	pageDomain := "127.0.0.1"
	if _, err := st.UpdateWebsite(ctx, site.ID, store.WebsiteUpdate{Domain: &pageDomain}); err != nil {
		t.Fatalf("UpdateWebsite: %v", err)
	}
	col.InvalidateWebsite(site.ID)

	cfg := config.Config{
		DBPath:         dbPath,
		ClientIPHeader: "X-Forwarded-For",
		TrustedProxies: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.0/8"),
			netip.MustParsePrefix("::1/128"),
		},
	}
	api := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    cfg,
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("e2e-secret"), auth.DefaultTTL, st),
		Analytics: analytics.New(st, analytics.Options{Logger: log}),
		Logger:    log,
		Version:   "e2e",
	}).Handler())
	defer api.Close()

	// The page lives on a different origin than the API, which exercises the
	// real cross-origin CORS path the tracker uses in production.
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		snippet := fmt.Sprintf(`<script defer src="%s/script.js" data-website-id="%s"></script>`, api.URL, site.ID)
		if r.URL.Path == "/no-id" {
			snippet = fmt.Sprintf(`<script defer src="%s/script.js"></script>`, api.URL)
		}
		fmt.Fprintf(w, `<!doctype html>
<html><head><meta charset="utf-8"><title>Trickle E2E</title></head>
<body><h1>tracker test</h1>
%s
</body></html>`, snippet)
	}))
	defer page.Close()

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(browser),
			chromedp.Headless,
			chromedp.NoFirstRun,
			chromedp.NoDefaultBrowserCheck,
			// Headless Edge advertises "HeadlessChrome", which the bot filter
			// rejects by design. Present a regular browser UA for the test.
			chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"),
		)...)
	defer cancelAlloc()

	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	runCtx, cancelRun := context.WithTimeout(browserCtx, 90*time.Second)
	defer cancelRun()

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(page.URL+"/")); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	// Wait for the tracker to install itself on window.
	deadline := time.Now().Add(15 * time.Second)
	for {
		runtimeType, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`typeof window.umami`))
		if err != nil {
			t.Fatalf("evaluate: %v", err)
		}
		if runtimeType == "object" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("window.umami never appeared")
		}
		time.Sleep(100 * time.Millisecond)
	}

	const events = 100
	script := fmt.Sprintf(`(async () => {
		for (let i = 0; i < %d; i++) {
			await window.umami.track('bench', { i: i });
		}
		return 'done';
	})()`, events)

	result, err := chromedp.Run(runCtx, chromedp.Evaluate[string](script, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("track loop: %v", err)
	}
	if result != "done" {
		t.Fatalf("track loop returned %q", result)
	}

	// One automatic page view plus the 100 custom events.
	want := events + 1
	deadline = time.Now().Add(20 * time.Second)
	for countEvents(t, st.Writer(), site.ID) < want {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: have %d events, want %d", countEvents(t, st.Writer(), site.ID), want)
		}
		time.Sleep(50 * time.Millisecond)
	}

	got := countEvents(t, st.Writer(), site.ID)
	if got != want {
		t.Fatalf("events = %d, want %d", got, want)
	}

	// All 100 custom events must share one session and one visit, which proves
	// the x-umami-cache round-trip works.
	var sessions, visits int
	if err := st.Writer().QueryRow(
		`SELECT COUNT(DISTINCT session_id), COUNT(DISTINCT visit_id)
		 FROM event WHERE website_id = ? AND event_name = 'bench'`, site.ID,
	).Scan(&sessions, &visits); err != nil {
		t.Fatalf("distinct query: %v", err)
	}
	if sessions != 1 {
		t.Errorf("custom events came from %d sessions, want 1", sessions)
	}
	if visits != 1 {
		t.Errorf("custom events came from %d visits, want 1", visits)
	}

	var pageviews int
	if err := st.Writer().QueryRow(
		`SELECT COUNT(*) FROM event WHERE website_id = ? AND event_type = 1`, site.ID,
	).Scan(&pageviews); err != nil {
		t.Fatalf("pageview query: %v", err)
	}
	if pageviews < 1 {
		t.Errorf("no page view was recorded")
	}

	// Domain mode: the same tracker, installed without data-website-id, must be
	// resolved from the page hostname (127.0.0.1 -> website.domain).
	if _, err := chromedp.Run(runCtx, chromedp.Navigate(page.URL+"/no-id")); err != nil {
		t.Fatalf("navigate to no-id page: %v", err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for {
		runtimeType, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`typeof window.umami`))
		if err != nil {
			t.Fatalf("evaluate no-id tracker: %v", err)
		}
		if runtimeType == "object" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("window.umami never appeared on the no-id page")
		}
		time.Sleep(100 * time.Millisecond)
	}

	domainResult, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`window.umami.track('domain-mode').then(() => 'ok')`,
		chromedp.EvalAwaitPromise,
	))
	if err != nil {
		t.Fatalf("track without website id: %v", err)
	}
	if domainResult != "ok" {
		t.Fatalf("track without website id returned %q", domainResult)
	}

	// The auto page view and the custom event both belong to the resolved site.
	want += 2
	deadline = time.Now().Add(20 * time.Second)
	for countEvents(t, st.Writer(), site.ID) < want {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after domain mode: have %d events, want %d", countEvents(t, st.Writer(), site.ID), want)
		}
		time.Sleep(50 * time.Millisecond)
	}

	var domainPath string
	if err := st.Writer().QueryRow(
		`SELECT url_path FROM event WHERE website_id = ? AND event_name = 'domain-mode' ORDER BY id DESC LIMIT 1`,
		site.ID,
	).Scan(&domainPath); err != nil {
		t.Fatalf("domain mode event query: %v", err)
	}
	if domainPath != "/no-id" {
		t.Errorf("domain mode event url_path = %q, want /no-id", domainPath)
	}

	final := countEvents(t, st.Writer(), site.ID)
	if final != want {
		t.Fatalf("events after domain mode = %d, want %d", final, want)
	}
	if err := st.Writer().QueryRow(
		`SELECT COUNT(*) FROM event WHERE website_id = ? AND event_type = 1`, site.ID,
	).Scan(&pageviews); err != nil {
		t.Fatalf("final pageview query: %v", err)
	}

	t.Logf("recorded %d events (%d page views, %d custom) in %d session(s)",
		final, pageviews, events+1, sessions)
}
