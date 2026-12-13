//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// TestDashboardRenders drives the embedded dashboard in a real browser: login,
// site list, overview KPIs, realtime, events, sessions and settings.
//
//	go test -tags e2e ./e2e -run TestDashboardRenders -v
//
// It requires web/dist to be built (pnpm --dir web run build) and Chrome/Edge.
func TestDashboardRenders(t *testing.T) {
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ui.db")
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
			ID: "e2e-s1", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop",
			Screen: "1920x1080", Language: "zh-CN", Country: "CN", City: "Beijing",
			CreatedAt: now.Add(-time.Hour).Unix(),
		},
		{
			ID: "e2e-s2", WebsiteID: site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop",
			Screen: "1440x900", Language: "en-US", Country: "US", City: "New York",
			CreatedAt: now.Add(-40 * time.Minute).Unix(),
		},
		{
			ID: "e2e-s3", WebsiteID: site.ID, Browser: "Safari", OS: "iOS", Device: "mobile",
			Screen: "390x844", Language: "ja-JP", Country: "JP", City: "Tokyo",
			CreatedAt: now.Add(-30 * time.Minute).Unix(),
		},
		{
			ID: "e2e-s4", WebsiteID: site.ID, Browser: "Chrome", OS: "Android", Device: "mobile",
			Screen: "412x915", Language: "de-DE", Country: "DE", City: "Berlin",
			CreatedAt: now.Add(-20 * time.Minute).Unix(),
		},
		{
			ID: "e2e-s5", WebsiteID: site.ID, Browser: "Edge", OS: "Windows", Device: "desktop",
			Screen: "2560x1440", Language: "pt-BR", Country: "BR", City: "Sao Paulo",
			CreatedAt: now.Add(-10 * time.Minute).Unix(),
		},
	}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "e2e-s1", VisitID: "e2e-v1", CreatedAt: now.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/", PageTitle: "首页", Hostname: "example.com", ReferrerDomain: "google.com"},
		{WebsiteID: site.ID, SessionID: "e2e-s1", VisitID: "e2e-v1", CreatedAt: now.Add(-50 * time.Minute).Unix(), EventType: 1, URLPath: "/pricing", PageTitle: "价格", Hostname: "example.com", ReferrerDomain: "google.com"},
		{WebsiteID: site.ID, SessionID: "e2e-s1", VisitID: "e2e-v1", CreatedAt: now.Add(-49 * time.Minute).Unix(), EventType: 2, URLPath: "/pricing", EventName: "signup", Props: `{"plan":"pro"}`, Hostname: "example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-s1", VisitID: "e2e-v1", CreatedAt: now.Add(-time.Minute).Unix(), EventType: 1, URLPath: "/", PageTitle: "首页", Hostname: "example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-s2", VisitID: "e2e-v2", CreatedAt: now.Add(-40 * time.Minute).Unix(), EventType: 1, URLPath: "/pricing", Hostname: "example.com", ReferrerDomain: "twitter.com"},
		{WebsiteID: site.ID, SessionID: "e2e-s3", VisitID: "e2e-v3", CreatedAt: now.Add(-30 * time.Minute).Unix(), EventType: 1, URLPath: "/docs", Hostname: "example.com", ReferrerDomain: "google.co.jp"},
		{WebsiteID: site.ID, SessionID: "e2e-s4", VisitID: "e2e-v4", CreatedAt: now.Add(-20 * time.Minute).Unix(), EventType: 1, URLPath: "/", Hostname: "example.com", ReferrerDomain: "google.de"},
		{WebsiteID: site.ID, SessionID: "e2e-s5", VisitID: "e2e-v5", CreatedAt: now.Add(-10 * time.Minute).Unix(), EventType: 1, URLPath: "/docs", Hostname: "example.com", ReferrerDomain: "bing.com"},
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

	col := collect.New(st, ing, nil, collect.Options{Secret: []byte("e2e-ui-secret"), SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("e2e-ui-secret"), auth.DefaultTTL),
		Analytics: analytics.New(st, analytics.Options{Logger: log}),
		Logger:    log,
		Version:   "e2e",
		WebFS:     assets,
	}).Handler())
	defer srv.Close()

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(browser),
			chromedp.Headless,
			chromedp.NoFirstRun,
			chromedp.NoDefaultBrowserCheck,
			chromedp.WindowSize(1440, 1000),
			chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"),
		)...)
	defer cancelAlloc()

	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	runCtx, cancelRun := context.WithTimeout(browserCtx, 120*time.Second)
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
	gotoHash := func(hash string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf("location.hash = %q", hash))); err != nil {
			t.Fatalf("navigate to %s: %v", hash, err)
		}
	}
	waitCount := func(expression string, want int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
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
	assertLeftAligned := func(selector, label string) {
		t.Helper()
		aligned, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](fmt.Sprintf(`(() => {
			const table = document.querySelector(%q);
			if (!table) return false;
			const cells = [...table.querySelectorAll('th, td')];
			return cells.length > 0 && cells.every((cell) => getComputedStyle(cell).textAlign === 'left');
		})()`, selector)))
		if err != nil {
			t.Fatalf("check %s table alignment: %v", label, err)
		}
		if !aligned {
			t.Fatalf("%s table is not fully left-aligned", label)
		}
	}
	chooseRangePreset := func(label string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
			`document.querySelector('.range-select .select-trigger').click()`,
		)); err != nil {
			t.Fatalf("open range preset: %v", err)
		}
		if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.select-popover`))); err != nil {
			t.Fatalf("wait for range preset: %v", err)
		}
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf(`(() => {
			const option = [...document.querySelectorAll('.select-option')]
				.find((el) => el.textContent.trim() === %q);
			if (!option) throw new Error('range preset not found');
			option.click();
		})()`, label))); err != nil {
			t.Fatalf("choose range preset %q: %v", label, err)
		}
	}
	// The root reserves the scrollbar gutter, so the centered container must not
	// move when the page gets shorter than the viewport or an overlay locks it.
	containerLeft := func(label string) float64 {
		t.Helper()
		left, err := chromedp.Run(runCtx, chromedp.Evaluate[float64](
			`document.querySelector('.container').getBoundingClientRect().left`,
		))
		if err != nil {
			t.Fatalf("measure container on %s: %v", label, err)
		}
		return left
	}
	sameLeft := func(label string, want float64) {
		t.Helper()
		if got := containerLeft(label); got-want > 0.5 || want-got > 0.5 {
			t.Fatalf("layout shifted on %s: container left %.1f -> %.1f (scrollbar gutter not reserved?)", label, want, got)
		}
	}

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	waitText("登录")
	saveShot := func(name string) {
		t.Helper()
		data, err := chromedp.Run(runCtx, chromedp.FullScreenshot(90))
		if err != nil {
			t.Fatalf("screenshot %s: %v", name, err)
		}
		out := filepath.Join(os.TempDir(), "trickle-"+name+".jpg")
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatalf("write screenshot %s: %v", name, err)
		}
		t.Logf("%s screenshot: %s", name, out)
	}
	saveShot("login")
	if err := chromedp.Do(runCtx,
		chromedp.WaitVisible(`input[name="username"]`),
		chromedp.SendKeys(`input[name="username"]`, "admin"),
		chromedp.SendKeys(`input[name="password"]`, "e2e-password"),
		chromedp.Click(`button[type="submit"]`),
	); err != nil {
		t.Fatalf("login: %v", err)
	}

	waitText("全部站点")
	waitText("E2E 博客")
	assertLeftAligned(".site-table", "websites")
	saveShot("websites")

	// Creating a site no longer requires opening the site switcher: the top bar
	// button opens the dialog from any page.
	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.topnav-new`)),
		chromedp.WaitVisible(chromedp.CSS(`.panel--modal`)),
	); err != nil {
		t.Fatalf("open new-site dialog from the top bar: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.KeyEvent("\x1b")); err != nil {
		t.Fatalf("close new-site dialog: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitNotPresent(chromedp.CSS(`.panel--modal`))); err != nil {
		t.Fatalf("new-site dialog did not close: %v", err)
	}

	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("页面浏览量")
	waitText("/pricing")
	// The range picker is fully custom: no standalone icon and no native
	// datetime-local input is rendered.
	if icons, err := chromedp.Run(runCtx, chromedp.Evaluate[int](
		`document.querySelectorAll('.range-icon').length`,
	)); err != nil || icons != 0 {
		t.Fatalf("range calendar icon count = %d (%v), want 0", icons, err)
	}
	if nativePickers, err := chromedp.Run(runCtx, chromedp.Evaluate[int](
		`document.querySelectorAll('input[type="datetime-local"]').length`,
	)); err != nil || nativePickers != 0 {
		t.Fatalf("native datetime-local count = %d (%v), want 0", nativePickers, err)
	}
	chartCount, err := chromedp.Run(runCtx, chromedp.Evaluate[int](`document.querySelectorAll("svg").length`))
	if err != nil {
		t.Fatalf("count svg: %v", err)
	}
	if chartCount < 2 {
		t.Fatalf("svg count = %d, want at least the brand + chart", chartCount)
	}

	screenshot, err := chromedp.Run(runCtx, chromedp.FullScreenshot(90))
	if err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	out := filepath.Join(os.TempDir(), "trickle-m5-overview.jpg")
	if err := os.WriteFile(out, screenshot, 0o644); err != nil {
		t.Fatalf("write screenshot: %v", err)
	}
	t.Logf("overview screenshot: %s", out)

	// The visitor map colors every country with traffic and acts as a filter.
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(`.world-map-svg`)); err != nil {
		t.Fatalf("visitor map did not render: %v", err)
	}
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, len(sessions))
	waitText("访客分布")
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.world-map-country[data-country="US"]')
			.dispatchEvent(new MouseEvent('click', { bubbles: true }))`,
	)); err != nil {
		t.Fatalf("click US on the map: %v", err)
	}
	waitCount(`document.querySelectorAll('.chip').length`, 1)
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, 1)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.chip-remove').click()`,
	)); err != nil {
		t.Fatalf("remove country filter: %v", err)
	}
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, len(sessions))

	// China is one shape that includes Taiwan, Hong Kong, and Macao; its click
	// filters all four codes and the chip uses the readable group label.
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.world-map-country[data-country="CN"]')
			.dispatchEvent(new MouseEvent('click', { bubbles: true }))`,
	)); err != nil {
		t.Fatalf("click China on the map: %v", err)
	}
	waitCount(`document.querySelectorAll('.chip').length`, 1)
	chipText, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.chip .chip-value').textContent`,
	))
	if err != nil {
		t.Fatalf("read China filter chip: %v", err)
	}
	if strings.TrimSpace(chipText) != "中国（含台港澳）" {
		t.Fatalf("China filter chip = %q, want 中国（含台港澳）", chipText)
	}
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, 1)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.chip-remove').click()`,
	)); err != nil {
		t.Fatalf("remove China filter: %v", err)
	}
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, len(sessions))

	// The map supports zoom; the button must change the rendered scale and the
	// reset control must bring it back to 100%.
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.world-map-control').click()`,
	)); err != nil {
		t.Fatalf("zoom map in: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	zoomed, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.world-map-svg').dataset.zoom`,
	))
	if err != nil || zoomed == "100" || zoomed == "" {
		t.Fatalf("map zoom after click = %q (%v), want above 100", zoomed, err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.world-map-control-reset').click()`,
	)); err != nil {
		t.Fatalf("reset map zoom: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	reset, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.world-map-svg').dataset.zoom`,
	))
	if err != nil || reset != "100" {
		t.Fatalf("map zoom after reset = %q (%v), want 100", reset, err)
	}

	// The wheel zooms around the pointer as well.
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`(() => {
			const svg = document.querySelector('.world-map-svg');
			const rect = svg.getBoundingClientRect();
			svg.dispatchEvent(new WheelEvent('wheel', {
				deltaY: -120,
				clientX: rect.left + rect.width / 2,
				clientY: rect.top + rect.height / 2,
				bubbles: true,
				cancelable: true,
			}));
		})()`,
	)); err != nil {
		t.Fatalf("wheel zoom map: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	wheeled, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.world-map-svg').dataset.zoom`,
	))
	if err != nil || wheeled == "100" || wheeled == "" {
		t.Fatalf("map zoom after wheel = %q (%v), want above 100", wheeled, err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.world-map-control-reset').click()`,
	)); err != nil {
		t.Fatalf("reset map zoom after wheel: %v", err)
	}

	// Custom ranges use the in-house calendar. Open it from the preset menu,
	// confirm both months and the minute fields render, then apply the seeded
	// range so the fixture data stays visible.
	chooseRangePreset("自定义")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.calendar-popover`))); err != nil {
		t.Fatalf("custom range calendar did not open: %v", err)
	}
	waitCount(`document.querySelectorAll('.calendar-day').length`, 84)
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.calendar-time-input`))); err != nil {
		t.Fatalf("custom range time input missing: %v", err)
	}
	if nativePickers, err := chromedp.Run(runCtx, chromedp.Evaluate[int](
		`document.querySelectorAll('input[type="datetime-local"]').length`,
	)); err != nil || nativePickers != 0 {
		t.Fatalf("native datetime-local count = %d (%v), want 0", nativePickers, err)
	}
	time.Sleep(150 * time.Millisecond)
	saveShot("custom-range")
	initialRange, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.range-trigger-text').textContent`,
	))
	if err != nil {
		t.Fatalf("read initial custom range: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`(() => {
		const month = document.querySelectorAll('.calendar-month')[0];
		const days = [...month.querySelectorAll('.calendar-day:not(.is-outside)')];
		days[0].click();
		days[days.length - 1].click();
	})()`)); err != nil {
		t.Fatalf("select custom range days: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.SetValue(
		`.calendar-endpoint:first-child .calendar-time-input`,
		"00:05",
	)); err != nil {
		t.Fatalf("set custom range start time: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.calendar-apply').click()`,
	)); err != nil {
		t.Fatalf("apply custom range: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitNotPresent(chromedp.CSS(`.calendar-popover`))); err != nil {
		t.Fatalf("custom range calendar did not close: %v", err)
	}
	waitCount(`document.querySelectorAll('.range-trigger').length`, 1)
	updatedRange, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.range-trigger-text').textContent`,
	))
	if err != nil {
		t.Fatalf("read updated custom range: %v", err)
	}
	if strings.TrimSpace(updatedRange) == strings.TrimSpace(initialRange) {
		t.Fatalf("custom range did not change after selecting days: %q", updatedRange)
	}
	if !strings.Contains(updatedRange, "00:05") {
		t.Fatalf("custom range lost the minute-precise start time: %q", updatedRange)
	}

	// Restore the default preset for the remaining theme and page checks.
	chooseRangePreset("最近 24 小时")
	waitText("页面浏览量")

	// Drive the real theme toggle, not just the data attribute: the toggle is
	// what users click, and it is where the grey transition used to appear.
	currentTheme, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.documentElement.dataset.theme`,
	))
	if err != nil {
		t.Fatalf("read theme: %v", err)
	}
	if currentTheme != "light" {
		if _, err := chromedp.Run(runCtx, chromedp.Click(`.theme-toggle`)); err != nil {
			t.Fatalf("reset to light: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Click(`.theme-toggle`)); err != nil {
		t.Fatalf("switch to dark: %v", err)
	}
	// Read while a background transition would still be mid-flight. A grey
	// intermediate here means the theme-switch guard regressed.
	time.Sleep(60 * time.Millisecond)
	darkTrigger, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`getComputedStyle(document.querySelector('.site-select .select-trigger')).backgroundColor`,
	))
	if err != nil {
		t.Fatalf("read dark select trigger: %v", err)
	}
	if r, g, b, ok := parseRGB(darkTrigger); !ok || r+g+b > 200 {
		t.Fatalf("dark select trigger background = %q, want a dark surface", darkTrigger)
	}
	time.Sleep(200 * time.Millisecond)
	saveShot("overview-dark")
	if _, err := chromedp.Run(runCtx, chromedp.Click(`.theme-toggle`)); err != nil {
		t.Fatalf("switch to light: %v", err)
	}
	time.Sleep(250 * time.Millisecond)

	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(390, 900)); err != nil {
		t.Fatalf("mobile viewport: %v", err)
	}
	saveShot("overview-mobile")
	chooseRangePreset("自定义")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.calendar-popover`))); err != nil {
		t.Fatalf("mobile custom range calendar did not open: %v", err)
	}
	fitsViewport, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](`(() => {
		const panel = document.querySelector('.calendar-popover');
		if (!panel) return false;
		const rect = panel.getBoundingClientRect();
		return rect.left >= 0 && rect.right <= window.innerWidth + 0.5;
	})()`))
	if err != nil || !fitsViewport {
		t.Fatalf("mobile calendar is outside the viewport: %v (%v)", fitsViewport, err)
	}
	time.Sleep(150 * time.Millisecond)
	saveShot("custom-range-mobile")
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.calendar-apply').click()`,
	)); err != nil {
		t.Fatalf("apply mobile custom range: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitNotPresent(chromedp.CSS(`.calendar-popover`))); err != nil {
		t.Fatalf("mobile custom range calendar did not close: %v", err)
	}
	chooseRangePreset("最近 24 小时")
	waitText("页面浏览量")
	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(1440, 1000)); err != nil {
		t.Fatalf("desktop viewport: %v", err)
	}

	gotoHash(fmt.Sprintf("#/websites/%s/realtime", site.ID))
	waitText("当前访客")
	saveShot("realtime")

	gotoHash(fmt.Sprintf("#/websites/%s/events", site.ID))
	waitText("signup")
	assertLeftAligned(".data-table", "events")
	saveShot("events")

	gotoHash(fmt.Sprintf("#/websites/%s/sessions", site.ID))
	waitText("会话")
	assertLeftAligned(".data-table", "sessions")
	saveShot("sessions")

	gotoHash(fmt.Sprintf("#/websites/%s/settings", site.ID))
	waitText("data-website-id")
	waitText("导出 CSV")
	saveShot("settings")

	// Custom dropdowns replace the native <select>. Open the site picker from
	// the top bar and the timezone list in the settings form, check that the
	// popup renders, and confirm a mouse selection updates the trigger.
	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.site-select .select-trigger`)),
		chromedp.WaitVisible(chromedp.CSS(`.select-popover`)),
	); err != nil {
		t.Fatalf("open site selector: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	saveShot("select-site")
	if _, err := chromedp.Run(runCtx, chromedp.KeyEvent("\x1b")); err != nil {
		t.Fatalf("close site selector: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.settings-form .select-trigger`)),
		chromedp.WaitVisible(chromedp.CSS(`.select-popover`)),
	); err != nil {
		t.Fatalf("open timezone selector: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	saveShot("select-timezone")

	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`(() => {
			const option = [...document.querySelectorAll('.select-option')]
				.find(el => el.textContent.trim() === 'UTC');
			if (!option) throw new Error('UTC option not found');
			option.click();
		})()`,
	)); err != nil {
		t.Fatalf("select timezone option: %v", err)
	}
	selected, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.settings-form .select-trigger .select-value').textContent.trim()`,
	))
	if err != nil {
		t.Fatalf("read timezone trigger: %v", err)
	}
	if selected != "UTC" {
		t.Fatalf("timezone trigger = %q, want UTC", selected)
	}

	// The form is dirty now; undo so the test leaves the site unchanged.
	if _, err := chromedp.Run(runCtx, chromedp.Click(chromedp.CSS(`.form-actions .btn-ghost`))); err != nil {
		t.Fatalf("undo timezone change: %v", err)
	}

	// Instance-wide settings (not the per-site page above) configure GeoIP.
	gotoHash("#/settings")
	waitText("IP 归属地")
	waitText("测试查询")
	saveShot("system-settings")

	// Scrollbar gutter: a long page and a short page must center the container
	// at the same x, otherwise switching views shifts the whole layout.
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("访客分布")
	longPageLeft := containerLeft("overview (long page)")

	// Account settings: rename the user, check that the top bar follows, restore.
	gotoHash("#/account")
	waitText("账户设置")
	// The teleported select popover of the previous page must be gone, not left
	// floating over the new page.
	if stray, err := chromedp.Run(runCtx, chromedp.Evaluate[int](`document.querySelectorAll('.select-popover').length`)); err != nil || stray != 0 {
		t.Fatalf("stray select popover after navigation: %d (%v)", stray, err)
	}
	time.Sleep(250 * time.Millisecond)
	sameLeft("account (short page)", longPageLeft)
	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.topnav-new`)),
		chromedp.WaitVisible(chromedp.CSS(`.panel--modal`)),
	); err != nil {
		t.Fatalf("open new-site dialog on the account page: %v", err)
	}
	sameLeft("account with a modal open", longPageLeft)
	if _, err := chromedp.Run(runCtx, chromedp.KeyEvent("\x1b")); err != nil {
		t.Fatalf("close new-site dialog: %v", err)
	}
	saveShot("account")
	if _, err := chromedp.Run(runCtx, chromedp.SetValue(`input[autocomplete="username"]`, "e2e-admin")); err != nil {
		t.Fatalf("set username input: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`[...document.querySelectorAll('.settings-form button[type="submit"]')][0].click()`,
	)); err != nil {
		t.Fatalf("submit rename: %v", err)
	}
	waitText("e2e-admin")
	if _, err := chromedp.Run(runCtx, chromedp.SetValue(`input[autocomplete="username"]`, "admin")); err != nil {
		t.Fatalf("restore username input: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`[...document.querySelectorAll('.settings-form button[type="submit"]')][0].click()`,
	)); err != nil {
		t.Fatalf("submit rename back: %v", err)
	}
	waitText("账户设置")
}

func bodyText(ctx context.Context) string {
	text, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.body ? document.body.innerText.slice(0, 400) : ""`))
	return text
}

// parseRGB parses the "rgb(r, g, b)" / "rgb(r g b)" strings returned by
// getComputedStyle.
func parseRGB(value string) (r, g, b int, ok bool) {
	normalized := strings.NewReplacer("rgb", " ", "(", " ", ")", " ", ",", " ").Replace(value)
	if _, err := fmt.Sscanf(normalized, "%d %d %d", &r, &g, &b); err != nil {
		return 0, 0, 0, false
	}
	return r, g, b, true
}
