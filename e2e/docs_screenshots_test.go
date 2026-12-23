//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http/httptest"
	"os"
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
	"github.com/Motues/trickle/web"
)

// TestDocsScreenshots regenerates the images referenced by the READMEs. It is
// opt-in because it overwrites tracked files:
//
//	TRICKLE_DOCS_SCREENSHOTS=1 go test -tags e2e ./e2e -run TestDocsScreenshots -v
func TestDocsScreenshots(t *testing.T) {
	if os.Getenv("TRICKLE_DOCS_SCREENSHOTS") != "1" {
		t.Skip("set TRICKLE_DOCS_SCREENSHOTS=1 to regenerate docs/screenshots")
	}
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)
	outDir := filepath.Join("..", "docs", "screenshots")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("create screenshot directory: %v", err)
	}

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "screenshots.db")
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "E2E 博客", "example.com", "Asia/Shanghai")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	now := time.Now()
	sessions := []store.Session{
		{
			ID: "shot-s1", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop",
			Screen: "1920x1080", Language: "zh-CN", Country: "CN", City: "Beijing",
			CreatedAt: now.Add(-time.Hour).Unix(),
		},
		{
			ID: "shot-s2", WebsiteID: site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop",
			Screen: "1440x900", Language: "en-US", Country: "US", City: "New York",
			CreatedAt: now.Add(-40 * time.Minute).Unix(),
		},
		{
			ID: "shot-s3", WebsiteID: site.ID, Browser: "Safari", OS: "iOS", Device: "mobile",
			Screen: "390x844", Language: "ja-JP", Country: "JP", City: "Tokyo",
			CreatedAt: now.Add(-30 * time.Minute).Unix(),
		},
		{
			ID: "shot-s4", WebsiteID: site.ID, Browser: "Chrome", OS: "Android", Device: "mobile",
			Screen: "412x915", Language: "de-DE", Country: "DE", City: "Berlin",
			CreatedAt: now.Add(-20 * time.Minute).Unix(),
		},
		{
			ID: "shot-s5", WebsiteID: site.ID, Browser: "Edge", OS: "Windows", Device: "desktop",
			Screen: "2560x1440", Language: "pt-BR", Country: "BR", City: "Sao Paulo",
			CreatedAt: now.Add(-10 * time.Minute).Unix(),
		},
	}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "shot-s1", VisitID: "shot-v1", CreatedAt: now.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/", PageTitle: "首页", Hostname: "example.com", ReferrerDomain: "google.com"},
		{WebsiteID: site.ID, SessionID: "shot-s1", VisitID: "shot-v1", CreatedAt: now.Add(-50 * time.Minute).Unix(), EventType: 1, URLPath: "/pricing", PageTitle: "价格", Hostname: "example.com", ReferrerDomain: "google.com"},
		{WebsiteID: site.ID, SessionID: "shot-s1", VisitID: "shot-v1", CreatedAt: now.Add(-49 * time.Minute).Unix(), EventType: 2, URLPath: "/pricing", EventName: "signup", Props: `{"plan":"pro"}`, Hostname: "example.com"},
		{WebsiteID: site.ID, SessionID: "shot-s1", VisitID: "shot-v1", CreatedAt: now.Add(-time.Minute).Unix(), EventType: 1, URLPath: "/", PageTitle: "首页", Hostname: "example.com"},
		{WebsiteID: site.ID, SessionID: "shot-s2", VisitID: "shot-v2", CreatedAt: now.Add(-40 * time.Minute).Unix(), EventType: 1, URLPath: "/pricing", Hostname: "example.com", ReferrerDomain: "twitter.com"},
		{WebsiteID: site.ID, SessionID: "shot-s3", VisitID: "shot-v3", CreatedAt: now.Add(-30 * time.Minute).Unix(), EventType: 1, URLPath: "/docs", Hostname: "example.com", ReferrerDomain: "google.co.jp"},
		{WebsiteID: site.ID, SessionID: "shot-s4", VisitID: "shot-v4", CreatedAt: now.Add(-20 * time.Minute).Unix(), EventType: 1, URLPath: "/", Hostname: "example.com", ReferrerDomain: "google.de"},
		{WebsiteID: site.ID, SessionID: "shot-s5", VisitID: "shot-v5", CreatedAt: now.Add(-10 * time.Minute).Unix(), EventType: 1, URLPath: "/docs", Hostname: "example.com", ReferrerDomain: "bing.com"},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := auth.EnsureAdmin(ctx, st, "e2e-password", nil); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ing := ingest.New(st, ingest.Options{QueueSize: 1024, BatchSize: 64, FlushInterval: 10 * time.Millisecond, Logger: log})
	ing.Start()
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(stopCtx)
	}()

	col := collect.New(st, ing, nil, collect.Options{Secret: []byte("docs-screenshot-secret"), SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("docs-screenshot-secret"), auth.DefaultTTL, st),
		Analytics: analytics.New(st, analytics.Options{Logger: log}),
		Logger:    log,
		Version:   "docs",
		WebFS:     assets,
	}).Handler())
	defer srv.Close()

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(browser),
			chromedp.Headless,
			chromedp.NoFirstRun,
			chromedp.NoDefaultBrowserCheck,
			chromedp.WindowSize(1440, 1300),
			chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"),
		)...)
	defer cancelAlloc()

	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()
	runCtx, cancelRun := context.WithTimeout(browserCtx, 180*time.Second)
	defer cancelRun()

	waitText := func(text string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		expression := fmt.Sprintf(`document.body && document.body.innerText.includes(%q)`, text)
		for {
			found, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](expression))
			if err != nil {
				t.Fatalf("evaluate %q: %v", text, err)
			}
			if found {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %q (body: %s)", text, bodyText(runCtx))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitCount := func(expression string, want int) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			got, err := chromedp.Run(runCtx, chromedp.Evaluate[int](expression))
			if err != nil {
				t.Fatalf("evaluate %q: %v", expression, err)
			}
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %d from %q, have %d", want, expression, got)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	gotoHash := func(hash string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf("location.hash = %q", hash))); err != nil {
			t.Fatalf("navigate to %s: %v", hash, err)
		}
	}
	saveViewport := func(name string) {
		t.Helper()
		data, err := chromedp.Run(runCtx, chromedp.CaptureScreenshot())
		if err != nil {
			t.Fatalf("capture %s: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(outDir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		t.Logf("wrote %s", filepath.Join(outDir, name))
	}
	saveFull := func(name string) {
		t.Helper()
		data, err := chromedp.Run(runCtx, chromedp.FullScreenshot(90))
		if err != nil {
			t.Fatalf("capture %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		t.Logf("wrote %s", filepath.Join(outDir, name))
	}
	chooseLocale := func(label string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Click(chromedp.CSS(`.locale-trigger`))); err != nil {
			t.Fatalf("open language menu: %v", err)
		}
		if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.locale-popover`))); err != nil {
			t.Fatalf("wait for language menu: %v", err)
		}
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf(`(() => {
			const option = [...document.querySelectorAll('.locale-popover .locale-item')]
				.find((el) => el.textContent.trim() === %q);
			if (!option) throw new Error('language option not found');
			option.click();
		})()`, label))); err != nil {
			t.Fatalf("choose language %q: %v", label, err)
		}
	}

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`localStorage.setItem('trickle.locale', 'zh-CN'); localStorage.setItem('trickle.theme', 'light')`,
	)); err != nil {
		t.Fatalf("pin language and theme: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Reload()); err != nil {
		t.Fatalf("reload: %v", err)
	}

	// Sign-in page: a shorter viewport keeps the README image compact.
	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(1440, 900)); err != nil {
		t.Fatalf("login viewport: %v", err)
	}
	waitText("登录")
	time.Sleep(200 * time.Millisecond)
	saveViewport("login.jpg")

	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(1440, 1300)); err != nil {
		t.Fatalf("desktop viewport: %v", err)
	}
	if err := chromedp.Do(runCtx,
		chromedp.WaitVisible(`input[name="username"]`),
		chromedp.SendKeys(`input[name="username"]`, "admin"),
		chromedp.SendKeys(`input[name="password"]`, "e2e-password"),
		chromedp.Click(`button[type="submit"]`),
	); err != nil {
		t.Fatalf("login: %v", err)
	}
	waitText("全部站点")

	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("访客分布")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.world-map-svg`))); err != nil {
		t.Fatalf("wait for visitor map: %v", err)
	}
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, len(sessions))
	time.Sleep(350 * time.Millisecond)
	saveViewport("overview.jpg")

	if _, err := chromedp.Run(runCtx, chromedp.Click(chromedp.CSS(`.theme-toggle`))); err != nil {
		t.Fatalf("switch to dark mode: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	saveViewport("overview-dark.jpg")
	if _, err := chromedp.Run(runCtx, chromedp.Click(chromedp.CSS(`.theme-toggle`))); err != nil {
		t.Fatalf("switch back to light mode: %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	chooseLocale("English")
	waitText("Visitor locations")
	time.Sleep(250 * time.Millisecond)
	saveViewport("overview-en.jpg")
	chooseLocale("简体中文")
	waitText("访客分布")

	gotoHash(fmt.Sprintf("#/websites/%s/settings", site.ID))
	waitText("站点信息")
	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.site-select .select-trigger`)),
		chromedp.WaitVisible(chromedp.CSS(`.select-popover`)),
	); err != nil {
		t.Fatalf("open site switcher: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	saveFull("select-menu-site.jpg")
	if _, err := chromedp.Run(runCtx, chromedp.KeyEvent("\x1b")); err != nil {
		t.Fatalf("close site switcher: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitNotPresent(chromedp.CSS(`.select-popover`))); err != nil {
		t.Fatalf("site switcher did not close: %v", err)
	}

	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.settings-form .select-trigger`)),
		chromedp.WaitVisible(chromedp.CSS(`.select-popover`)),
	); err != nil {
		t.Fatalf("open timezone select: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	saveFull("select-menu.jpg")
}
