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

// TestTodoFollowupImprovements drives the five follow-up improvements in a
// real browser: ad click ID UTM tabs, aggregate CSV downloads, session
// deletion with UV recalculation, KPI sparklines, trend bar pinning and
// bucket zoom, and the 12/24-hour time preference.
//
//	go test -tags e2e ./e2e -run TestTodoFollowupImprovements -v
//
// It requires web/dist to be built and Chrome/Edge.
func TestTodoFollowupImprovements(t *testing.T) {
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "todo-followup.db")
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "E2E Followup", "followup.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	now := time.Now()
	sessions := []store.Session{
		{ID: "e2e-old", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", Screen: "1920x1080", Language: "zh-CN", Country: "CN", City: "Beijing", CreatedAt: now.Add(-30 * time.Hour).Unix()},
		{ID: "e2e-now", WebsiteID: site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop", Screen: "1440x900", Language: "en-US", Country: "US", City: "New York", CreatedAt: now.Add(-2 * time.Hour).Unix()},
		{ID: "e2e-bounce", WebsiteID: site.ID, Browser: "Safari", OS: "iOS", Device: "mobile", Screen: "390x844", Language: "ja-JP", Country: "JP", City: "Tokyo", CreatedAt: now.Add(-time.Hour).Unix()},
		{ID: "e2e-click", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", Screen: "1366x768", Language: "en-US", Country: "US", City: "Austin", CreatedAt: now.Add(-90 * time.Minute).Unix()},
		{ID: "e2e-del", WebsiteID: site.ID, Browser: "Edge", OS: "Windows", Device: "desktop", Screen: "1280x720", Language: "en-US", Country: "GB", City: "London", CreatedAt: now.Add(-70 * time.Minute).Unix()},
	}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "e2e-old", VisitID: "e2e-v-old", CreatedAt: now.Add(-30 * time.Hour).Unix(), EventType: 1, URLPath: "/old", PageTitle: "Old", Hostname: "followup.example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-now", VisitID: "e2e-v-now", CreatedAt: now.Add(-2 * time.Hour).Unix(), EventType: 1, URLPath: "/home", PageTitle: "Home", Hostname: "followup.example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-now", VisitID: "e2e-v-now", CreatedAt: now.Add(-115 * time.Minute).Unix(), EventType: 1, URLPath: "/about", PageTitle: "About", Hostname: "followup.example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-now", VisitID: "e2e-v-now", CreatedAt: now.Add(-114 * time.Minute).Unix(), EventType: 2, URLPath: "/about", PageTitle: "About", Hostname: "followup.example.com", EventName: "signup"},
		{WebsiteID: site.ID, SessionID: "e2e-bounce", VisitID: "e2e-v-bounce", CreatedAt: now.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/pricing", PageTitle: "Pricing", Hostname: "followup.example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-click", VisitID: "e2e-v-click", CreatedAt: now.Add(-90 * time.Minute).Unix(), EventType: 1, URLPath: "/click", PageTitle: "Click", Hostname: "followup.example.com", Gclid: "gclid-123"},
		{WebsiteID: site.ID, SessionID: "e2e-click", VisitID: "e2e-v-click", CreatedAt: now.Add(-80 * time.Minute).Unix(), EventType: 1, URLPath: "/next", PageTitle: "Next", Hostname: "followup.example.com"},
		{WebsiteID: site.ID, SessionID: "e2e-del", VisitID: "e2e-v-del", CreatedAt: now.Add(-70 * time.Minute).Unix(), EventType: 1, URLPath: "/delete-me", PageTitle: "Delete Me", Hostname: "followup.example.com"},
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
	col := collect.New(st, ing, nil, collect.Options{Secret: []byte("e2e-followup-secret"), SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("e2e-followup-secret"), auth.DefaultTTL, st),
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

	waitExpr := func(description, expression string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			got, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](expression))
			if err != nil {
				t.Fatalf("evaluate %s: %v", description, err)
			}
			if got {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s (body: %s)", description, bodyText(runCtx))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitText := func(text string) {
		t.Helper()
		waitExpr(fmt.Sprintf("text %q", text), fmt.Sprintf(`document.body && document.body.innerText.includes(%q)`, text))
	}
	waitCount := func(selector string, want int) {
		t.Helper()
		waitExpr(fmt.Sprintf("%d %s", want, selector), fmt.Sprintf(`document.querySelectorAll(%q).length === %d`, selector, want))
	}
	gotoHash := func(hash string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf("location.hash = %q", hash))); err != nil {
			t.Fatalf("navigate to %s: %v", hash, err)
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
	fetchText := func(urlExpression string) (int, string, string) {
		t.Helper()
		type fetchResult struct {
			Status int    `json:"status"`
			Type   string `json:"type"`
			Text   string `json:"text"`
		}
		expression := fmt.Sprintf(`(async () => {
			const target = %s;
			const response = await fetch(target);
			return { status: response.status, type: response.headers.get('content-type') || '', text: await response.text() };
		})()`, urlExpression)
		got, err := chromedp.Run(runCtx, chromedp.Evaluate[fetchResult](expression, chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatalf("fetch %s: %v", urlExpression, err)
		}
		return got.Status, got.Type, got.Text
	}

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`localStorage.setItem('trickle.locale', 'zh-CN')`)); err != nil {
		t.Fatalf("pin dashboard language: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Reload()); err != nil {
		t.Fatalf("reload with pinned language: %v", err)
	}
	waitText("登录")
	if err := chromedp.Do(runCtx,
		chromedp.WaitVisible(`input[name="username"]`),
		chromedp.SendKeys(`input[name="username"]`, "admin"),
		chromedp.SendKeys(`input[name="password"]`, "e2e-password"),
		chromedp.Click(`button[type="submit"]`),
	); err != nil {
		t.Fatalf("login: %v", err)
	}
	waitText("E2E Followup")

	// Overview: KPI sparklines, aggregate CSV, and 7-day range for day buckets.
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("较上一周期")
	chooseRangePreset("最近 7 天")
	waitText("最近 7 天")
	waitCount(".kpi-sparkline", 5)
	waitExpr("overview sparkline paths", `document.querySelectorAll('.kpi-sparkline path').length >= 10`)
	status, contentType, overviewCSV := fetchText(`document.querySelector('.export-csv-link').href`)
	if status != 200 || !strings.HasPrefix(contentType, "text/csv") {
		t.Fatalf("overview export status/type = %d %q", status, contentType)
	}
	for _, want := range []string{
		"section,key,value,count,visitors,previous,change,unit",
		"kpi,pageviews,7,",
		"dimension,path,",
		"dimension,channel,",
	} {
		if !strings.Contains(overviewCSV, want) {
			t.Errorf("overview CSV missing %q\n%s", want, overviewCSV)
		}
	}

	// Ad click ID tab on the UTM report and aggregate metrics CSV.
	gotoHash(fmt.Sprintf("#/websites/%s/utm", site.ID))
	waitText("UTM 报告")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.utm-tab[data-type="gclid"]`))); err != nil {
		t.Fatalf("click ID tab missing: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.utm-tab[data-type="gclid"]').click()`)); err != nil {
		t.Fatalf("open click ID tab: %v", err)
	}
	waitText("gclid-123")
	if got, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`(() => {
		const row = [...document.querySelectorAll('.utm-row')].find((item) => item.dataset.value === 'gclid-123');
		return row ? row.querySelector('.utm-cell-pageviews').textContent.trim() + '/' + row.querySelector('.utm-cell-visitors').textContent.trim() : '';
	})()`)); err != nil || got != "2/1" {
		t.Fatalf("gclid row = %q (%v), want 2/1", got, err)
	}
	status, contentType, clickCSV := fetchText(`document.querySelector('.export-csv-link').href`)
	if status != 200 || !strings.HasPrefix(contentType, "text/csv") || !strings.Contains(clickCSV, "gclid,gclid-123,2,1") {
		t.Fatalf("gclid export = %d %q body=%q", status, contentType, clickCSV)
	}

	// Session deletion via the drawer, with immediate UV recalculation.
	statsURL := fmt.Sprintf(`'/api/websites/%s/stats?startAt=%d&endAt=%d'`, site.ID, now.Add(-8*24*time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli())
	beforeStatus, _, beforeBody := fetchText(statsURL)
	if beforeStatus != 200 || !strings.Contains(beforeBody, `"pageviews":7`) || !strings.Contains(beforeBody, `"visitors":5`) {
		t.Fatalf("stats before delete = %d %s", beforeStatus, beforeBody)
	}
	gotoHash(fmt.Sprintf("#/websites/%s/sessions?session=e2e-del", site.ID))
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.session-delete`))); err != nil {
		t.Fatalf("delete session button missing: %v", err)
	}
	// This session has no distinct ID, so wait for the timeline heading instead.
	waitText("时间线")
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.session-delete').click()`)); err != nil {
		t.Fatalf("open delete confirm: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.delete-confirm-action`))); err != nil {
		t.Fatalf("delete confirm button missing: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.delete-confirm-action').click()`)); err != nil {
		t.Fatalf("confirm session delete: %v", err)
	}
	waitExpr("drawer closed after delete", `document.querySelector('.session-delete') === null && !location.hash.includes('session=e2e-del')`)
	afterStatus, _, afterBody := fetchText(statsURL)
	if afterStatus != 200 || !strings.Contains(afterBody, `"pageviews":6`) || !strings.Contains(afterBody, `"visitors":4`) || !strings.Contains(afterBody, `"bounces":2`) {
		t.Fatalf("stats after delete = %d %s", afterStatus, afterBody)
	}
	deletedStatus, _, _ := fetchText(fmt.Sprintf(`'/api/websites/%s/sessions/e2e-del'`, site.ID))
	if deletedStatus != 404 {
		t.Fatalf("deleted session detail status = %d, want 404", deletedStatus)
	}

	// 12/24-hour preference applies globally and persists.
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.time-format-toggle`))); err != nil {
		t.Fatalf("time format toggle missing: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.time-format-toggle').click()`)); err != nil {
		t.Fatalf("toggle 12h: %v", err)
	}
	waitExpr("12h toggle state", `document.querySelector('.time-format-toggle')?.dataset.timeFormat === '12h' && localStorage.getItem('trickle.timeFormat') === '12h'`)
	waitExpr("12h localized time", `/上午|下午/.test(document.body.innerText)`)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.time-format-toggle').click()`)); err != nil {
		t.Fatalf("toggle 24h: %v", err)
	}
	waitExpr("24h toggle state", `document.querySelector('.time-format-toggle')?.dataset.timeFormat === '24h' && localStorage.getItem('trickle.timeFormat') === '24h'`)

	// Trend chart: single click pins the numeric tooltip, zoom button switches
	// the range to the clicked day bucket.
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("最近 7 天")
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.chart-svg`))); err != nil {
		t.Fatalf("trend chart missing: %v", err)
	}
	beforeRange, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.querySelector('.range-summary').textContent.trim()`))
	if err != nil {
		t.Fatalf("read range before zoom: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`(() => {
		const svg = document.querySelector('.chart-svg');
		const rect = svg.getBoundingClientRect();
		const event = new MouseEvent('click', { bubbles: true, clientX: rect.left + rect.width * 0.62, clientY: rect.top + rect.height * 0.5 });
		svg.dispatchEvent(event);
	})()`)); err != nil {
		t.Fatalf("click chart bar: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.chart-tooltip.is-pinned`))); err != nil {
		t.Fatalf("pinned tooltip missing: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.WaitVisible(chromedp.CSS(`.chart-tooltip-zoom`))); err != nil {
		t.Fatalf("chart zoom button missing: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.chart-tooltip-zoom').click()`)); err != nil {
		t.Fatalf("zoom chart: %v", err)
	}
	waitExpr("range changed after zoom", fmt.Sprintf(`document.querySelector('.range-trigger-text') !== null && document.querySelector('.range-trigger-text').textContent.trim() !== %q`, beforeRange))
}
