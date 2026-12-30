//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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
		Auth:      auth.NewManager([]byte("e2e-ui-secret"), auth.DefaultTTL, st),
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
	waitString := func(expression, want string) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			got, err := chromedp.Run(runCtx, chromedp.Evaluate[string](expression))
			if err != nil {
				t.Fatalf("evaluate %q: %v", expression, err)
			}
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %q from %q, have %q", want, expression, got)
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
	chooseLocale := func(label string) {
		t.Helper()
		opened, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](`(() => {
			const trigger = document.querySelector(".locale-trigger");
			if (!trigger) return false;
			trigger.click();
			return true;
		})()`))
		if err != nil || !opened {
			t.Fatalf("open the language menu: %v (opened=%v)", err, opened)
		}
		ctx, cancel := context.WithTimeout(runCtx, 10*time.Second)
		defer cancel()
		if _, err := chromedp.Run(ctx, chromedp.WaitVisible(chromedp.CSS(`.locale-popover`))); err != nil {
			t.Fatalf("wait for the language menu: %v", err)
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
	// Pin the language before asserting copy: the dashboard follows the browser
	// language on a first visit, and a headless Chrome profile may report either
	// English or Chinese depending on the host.
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`localStorage.setItem('trickle.locale', 'zh-CN')`,
	)); err != nil {
		t.Fatalf("pin dashboard language: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Reload()); err != nil {
		t.Fatalf("reload with pinned language: %v", err)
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
	// The sign-in page has its own language menu, so an English visitor can
	// switch before authenticating.
	chooseLocale("English")
	waitText("Sign in")
	waitString(`document.documentElement.lang`, "en")
	saveShot("login-en")
	chooseLocale("简体中文")
	waitText("登录")
	// A rejected sign-in is a server error mapped to localized copy by the
	// dashboard, so exercise that path before the successful login.
	if err := chromedp.Do(runCtx,
		chromedp.SetValue(`input[name="username"]`, "admin"),
		chromedp.SetValue(`input[name="password"]`, "wrong-password"),
		chromedp.Click(`button[type="submit"]`),
	); err != nil {
		t.Fatalf("submit a rejected login: %v", err)
	}
	waitText("用户名或密码错误")
	if _, err := chromedp.Run(runCtx, chromedp.SetValue(`input[name="username"]`, "")); err != nil {
		t.Fatalf("clear username after a rejected login: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.SetValue(`input[name="password"]`, "")); err != nil {
		t.Fatalf("clear password after a rejected login: %v", err)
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
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.data-table tbody tr`))); err != nil {
		t.Fatalf("sessions table did not render: %v", err)
	}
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

	// Instance-wide settings are a top-bar tab now: the account menu must no
	// longer offer them, and the tab has to drive the navigation.
	if err := chromedp.Do(runCtx, chromedp.Click(chromedp.CSS(`.user-trigger`))); err != nil {
		t.Fatalf("open account menu: %v", err)
	}
	waitCount(`[...document.querySelectorAll('.user-popover .user-item')]
		.filter((el) => el.textContent.trim() === '系统设置').length`, 0)
	waitCount(`[...document.querySelectorAll('.user-popover .user-item')]
		.filter((el) => el.textContent.trim() === '账户设置').length`, 1)

	// A local release host makes the city-database flow deterministic: the page
	// probes it, downloads from it, and reports the mounted month without
	// touching the network.
	payload, err := os.ReadFile(filepath.Join("..", "internal", "collect", "data", "dbip-country-lite.mmdb.gz"))
	if err != nil {
		t.Fatalf("read test geoip database: %v", err)
	}
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer release.Close()
	if status, err := chromedp.Run(runCtx, chromedp.Evaluate[int](fmt.Sprintf(`(() => {
		return fetch('/api/settings/geoip/local/source', {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json', 'X-Trickle-Client': 'dashboard' },
			body: JSON.stringify({ urlTemplate: %q }),
		}).then((response) => response.status)
	})()`, release.URL+"/dbip-city-lite-{month}.mmdb.gz"), chromedp.EvalAwaitPromise)); err != nil || status != 200 {
		t.Fatalf("point the download at the test release host: %d (%v)", status, err)
	}

	if err := chromedp.Do(runCtx, chromedp.Click(chromedp.CSS(`.topnav-links a[href="#/settings"]`))); err != nil {
		t.Fatalf("open system settings from the top bar: %v", err)
	}
	waitText("IP 归属地")
	if selected, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](
		`document.querySelector('.topnav-links a[href="#/settings"]').classList.contains('selected')`,
	)); err != nil || !selected {
		t.Fatalf("system settings tab is not selected after navigating: %v", err)
	}
	saveShot("system-settings")

	// The page is split into one section per address; the index on the right
	// switches between them instead of one long scroll.
	if err := chromedp.Do(runCtx, chromedp.WaitVisible(chromedp.CSS(`.settings-toc`))); err != nil {
		t.Fatalf("wait for the settings index: %v", err)
	}
	waitCount(`document.querySelectorAll('.settings-toc-item').length`, 6)
	waitCount(`document.querySelectorAll('.settings-toc-item.is-active').length`, 1)

	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.settings-toc-item[href="#/settings/local"]`)),
		chromedp.WaitVisible(chromedp.CSS(`.file-drop`)),
	); err != nil {
		t.Fatalf("switch to the local city database section: %v", err)
	}
	if href, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`document.querySelector('.settings-toc-item.is-active').getAttribute('href')`,
	)); err != nil || href != "#/settings/local" {
		t.Fatalf("active section = %q (%v), want the city database", href, err)
	}
	// Only one section is rendered at a time.
	if visible, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](
		`document.querySelector('.geoip-test-form').offsetParent !== null`,
	)); err != nil || visible {
		t.Fatalf("the test form is visible on another section (%v)", err)
	}

	// The newest release is the current month and nothing is mounted yet, so the
	// primary button downloads it; afterwards it reports the mounted month and
	// refuses to download the same release again.
	if err := chromedp.Do(runCtx,
		chromedp.WaitVisible(chromedp.CSS(`.geoip-download .btn-primary`)),
		chromedp.Click(chromedp.CSS(`.geoip-download .btn-primary`)),
	); err != nil {
		t.Fatalf("start the city database download: %v", err)
	}
	wantMonth := time.Now().UTC().Format("2006-01")
	const installedExpr = `(() => {
		const section = [...document.querySelectorAll('.settings-section')]
			.find((el) => el.querySelector('.file-drop'));
		return section?.querySelector('.geoip-status dd')?.textContent.trim() ?? '';
	})()`
	waitString(installedExpr, wantMonth)
	// Once that release is mounted the primary action refuses to download it
	// again, which the label states instead of hiding it.
	waitCount(`[...document.querySelectorAll('.geoip-download .btn')]
		.filter((el) => el.textContent.trim() === '已是最新版本').length`, 1)
	saveShot("system-settings-local")

	// On a narrow viewport the index turns into a strip above the content.
	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(390, 900)); err != nil {
		t.Fatalf("mobile viewport: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if stacked, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](`(() => {
		const nav = document.querySelector('.settings-toc');
		const main = document.querySelector('.settings-main');
		if (!nav || !main) return false;
		return nav.getBoundingClientRect().bottom <= main.getBoundingClientRect().top + 1;
	})()`)); err != nil || !stacked {
		t.Fatalf("settings index is not stacked above the content on a narrow viewport: %v (%v)", stacked, err)
	}
	saveShot("system-settings-mobile")
	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(1440, 1000)); err != nil {
		t.Fatalf("desktop viewport: %v", err)
	}

	if err := chromedp.Do(runCtx,
		chromedp.Click(chromedp.CSS(`.settings-toc-item[href="#/settings/test"]`)),
		chromedp.WaitVisible(chromedp.CSS(`.geoip-test-form`)),
	); err != nil {
		t.Fatalf("switch to the test section: %v", err)
	}

	// A deep link opens its own section, and the top bar stays selected.
	gotoHash("#/settings/local")
	if err := chromedp.Do(runCtx, chromedp.WaitVisible(chromedp.CSS(`.file-drop`))); err != nil {
		t.Fatalf("open the city database section by link: %v", err)
	}
	if selected, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](
		`document.querySelector('.topnav-links a[href="#/settings"]').classList.contains('selected')`,
	)); err != nil || !selected {
		t.Fatalf("system settings tab lost its selection on a section link: %v", err)
	}

	// Release the mapped database before the temporary directory goes away:
	// Windows keeps an open map from being deleted.
	if status, err := chromedp.Run(runCtx, chromedp.Evaluate[int](
		`fetch('/api/settings/geoip/local/remove', {
			method: 'POST',
			headers: { 'X-Trickle-Client': 'dashboard' },
		}).then((response) => response.status)`, chromedp.EvalAwaitPromise,
	)); err != nil || status != 200 {
		t.Fatalf("remove the managed geoip database: %d (%v)", status, err)
	}

	// Scrollbar gutter: a long page and a short page must center the container
	// at the same x, otherwise switching views shifts the whole layout.
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("访客分布")
	if err := chromedp.Do(runCtx, chromedp.WaitVisible(chromedp.CSS(`.world-map-svg`))); err != nil {
		t.Fatalf("wait for the visitor map: %v", err)
	}
	// The South China Sea layers are part of the map's completeness.
	waitCount(`document.querySelectorAll('.world-map-island').length`, 3)
	if dashes, err := chromedp.Run(runCtx, chromedp.Evaluate[int](
		`document.querySelectorAll('.world-map-sea-line').length`,
	)); err != nil || dashes != 1 {
		t.Fatalf("nine-dash line layer missing: %d (%v)", dashes, err)
	}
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

	// Language switching: the top-bar menu changes every label immediately,
	// updates <html lang>, and the choice survives a reload. Switch back to
	// leave the browser profile in its default state.
	chooseLocale("English")
	waitText("Account settings")
	waitString(`document.documentElement.lang`, "en")
	waitString(`document.title`, "Trickle · Web Analytics")
	waitCount(`[...document.querySelectorAll('.topnav-links a')]
		.filter((el) => el.textContent.trim() === 'Websites').length`, 1)
	if stored, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
		`localStorage.getItem('trickle.locale') ?? ''`,
	)); err != nil || stored != "en" {
		t.Fatalf("stored language = %q (%v), want en", stored, err)
	}
	saveShot("account-en")

	// English copy is longer than Chinese; the dashboard must not gain a
	// horizontal scrollbar at desktop or phone widths.
	expectNoOverflow := func(label string) {
		t.Helper()
		overflow, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](
			`document.documentElement.scrollWidth > document.documentElement.clientWidth + 1`,
		))
		if err != nil {
			t.Fatalf("measure overflow on %s: %v", label, err)
		}
		if overflow {
			offenders, detailErr := chromedp.Run(runCtx, chromedp.Evaluate[[]string](`(() => {
				const width = document.documentElement.clientWidth;
				const items = [...document.querySelectorAll("body *")]
					.filter((el) => el.getBoundingClientRect().width > 0 && el.getBoundingClientRect().right > width + 1 && !el.closest(".table-scroll, .site-tabs"))
					.map((el) => ({
						name: el.tagName.toLowerCase() + "." + [...el.classList].join("."),
						right: Math.round(el.getBoundingClientRect().right),
						scrollWidth: el.scrollWidth,
						clientWidth: el.clientWidth,
						overflowX: getComputedStyle(el).overflowX,
					}));
				items.sort((a, b) => b.right - a.right);
				const scrollBox = document.querySelector(".table-scroll");
				return [
					"document scrollWidth=" + document.documentElement.scrollWidth + " clientWidth=" + width + " innerWidth=" + window.innerWidth,
					"table-scroll right=" + (scrollBox ? Math.round(scrollBox.getBoundingClientRect().right) : -1) + " width=" + (scrollBox ? Math.round(scrollBox.getBoundingClientRect().width) : -1) + " overflowX=" + (scrollBox ? getComputedStyle(scrollBox).overflowX : "-"),
				]
					.concat(items.slice(0, 10).map((item) => item.name + " right=" + item.right + " scroll=" + item.scrollWidth + " client=" + item.clientWidth + " overflowX=" + item.overflowX));
			})()`))
			t.Fatalf("%s overflows horizontally in English (offenders: %v, diagnostics: %v)", label, offenders, detailErr)
		}
	}
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("Visitor locations")
	waitCount(`document.querySelectorAll('.world-map-country.has-data').length`, len(sessions))
	expectNoOverflow("overview (en, desktop)")
	saveShot("overview-en")

	// The custom calendar follows the language too: English month title and
	// Monday-first weekday headings.
	chooseRangePreset("Custom")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.calendar-popover`))); err != nil {
		t.Fatalf("open the custom calendar in English: %v", err)
	}
	waitText("Mon")
	waitText("Start time")
	waitText("Apply")
	saveShot("custom-range-en")
	if _, err := chromedp.Run(runCtx, chromedp.KeyEvent("\x1b")); err != nil {
		t.Fatalf("close the custom calendar: %v", err)
	}

	gotoHash("#/settings")
	waitText("IP geolocation")
	expectNoOverflow("system settings (en, desktop)")
	saveShot("system-settings-en")

	gotoHash(fmt.Sprintf("#/websites/%s/events", site.ID))
	waitText("Event name")
	expectNoOverflow("events (en, desktop)")
	saveShot("events-en")

	gotoHash(fmt.Sprintf("#/websites/%s/sessions", site.ID))
	waitText("First visit")
	expectNoOverflow("sessions (en, desktop)")
	saveShot("sessions-en")

	gotoHash(fmt.Sprintf("#/websites/%s/settings", site.ID))
	waitText("Tracking code")
	expectNoOverflow("site settings (en, desktop)")
	saveShot("settings-en")

	gotoHash("#/")
	waitText("All websites")
	expectNoOverflow("websites (en, desktop)")
	saveShot("websites-en")

	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(390, 900)); err != nil {
		t.Fatalf("English mobile viewport: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	expectNoOverflow("system settings (en, mobile)")
	// The provider badge must keep its full label instead of being flexed down
	// to an unreadable fragment on a phone.
	if clipped, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](`(() => {
		const badge = document.querySelector('.settings-head .badge');
		return badge ? badge.scrollWidth > badge.clientWidth + 1 : false;
	})()`)); err != nil || clipped {
		t.Fatalf("provider badge is truncated on a narrow English viewport: %v (%v)", clipped, err)
	}
	if clipped, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](`(() => {
		const toc = document.querySelector('.settings-toc');
		return toc ? toc.scrollWidth > toc.clientWidth + 1 : false;
	})()`)); err != nil || clipped {
		t.Fatalf("settings index is clipped on a narrow English viewport: %v (%v)", clipped, err)
	}
	saveShot("system-settings-en-mobile")
	// A hash change is deterministic here; the index itself was already
	// exercised at desktop width above.
	gotoHash("#/settings/local")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.file-drop`))); err != nil {
		t.Fatalf("open the local city database section on a phone: %v", err)
	}
	expectNoOverflow("system settings local (en, mobile)")
	saveShot("system-settings-en-local-mobile")
	gotoHash(fmt.Sprintf("#/websites/%s/events", site.ID))
	waitText("Event name")
	expectNoOverflow("events (en, mobile)")
	saveShot("events-en-mobile")
	gotoHash(fmt.Sprintf("#/websites/%s/sessions", site.ID))
	waitText("First visit")
	expectNoOverflow("sessions (en, mobile)")
	saveShot("sessions-en-mobile")
	gotoHash(fmt.Sprintf("#/websites/%s/realtime", site.ID))
	waitText("Current visitors")
	expectNoOverflow("realtime (en, mobile)")
	saveShot("realtime-en-mobile")
	gotoHash(fmt.Sprintf("#/websites/%s/settings", site.ID))
	waitText("Tracking code")
	expectNoOverflow("site settings (en, mobile)")
	saveShot("settings-en-mobile")
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("Visitor locations")
	expectNoOverflow("overview (en, mobile)")
	saveShot("overview-en-mobile")
	if _, err := chromedp.Run(runCtx, chromedp.EmulateViewport(1440, 1000)); err != nil {
		t.Fatalf("restore desktop viewport: %v", err)
	}
	gotoHash("#/account")
	waitText("Account settings")

	if _, err := chromedp.Run(runCtx, chromedp.Reload()); err != nil {
		t.Fatalf("reload in English: %v", err)
	}
	waitText("Account settings")
	waitString(`document.documentElement.lang`, "en")

	chooseLocale("简体中文")
	waitText("账户设置")
	waitString(`document.documentElement.lang`, "zh-CN")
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
