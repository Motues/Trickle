//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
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

// TestTodoDashboardFeatures drives the comparison selector, AI traffic report,
// reports deep links and row filters, linked visitor profiles and typed event
// property analysis in a real browser.
//
//	go test -tags e2e ./e2e -run TestTodoDashboardFeatures -v
//
// It requires web/dist to be built (pnpm --dir web run build) and Chrome/Edge.
func TestTodoDashboardFeatures(t *testing.T) {
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := fmt.Sprintf("%s/todo-features.db", dir)
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "E2E TODO", "todo.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	now := time.Now()
	sessions := []store.Session{
		{ID: "tf-s1", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", Screen: "1920x1080", Language: "zh-CN", Country: "CN", City: "Beijing", DistinctID: "visitor-a", CreatedAt: now.Add(-time.Hour).Unix()},
		{ID: "tf-s2", WebsiteID: site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop", Screen: "1440x900", Language: "en-US", Country: "US", City: "New York", DistinctID: "visitor-a", CreatedAt: now.Add(-40 * time.Minute).Unix()},
		{ID: "tf-s3", WebsiteID: site.ID, Browser: "Safari", OS: "iOS", Device: "mobile", Screen: "390x844", Language: "ja-JP", Country: "JP", City: "Tokyo", DistinctID: "visitor-b", CreatedAt: now.Add(-30 * time.Minute).Unix()},
		{ID: "tf-p1", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", Screen: "1366x768", Language: "en-US", Country: "US", City: "Austin", DistinctID: "previous-visitor", CreatedAt: now.Add(-30 * time.Hour).Unix()},
	}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "tf-s1", VisitID: "tf-v1", CreatedAt: now.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/pricing", PageTitle: "Pricing", Hostname: "todo.example.com", ReferrerDomain: "chatgpt.com"},
		{WebsiteID: site.ID, SessionID: "tf-s1", VisitID: "tf-v1", CreatedAt: now.Add(-59 * time.Minute).Unix(), EventType: 2, URLPath: "/pricing", PageTitle: "Pricing", Hostname: "todo.example.com", EventName: "purchase", Props: `{"plan":"pro","amount":10}`},
		{WebsiteID: site.ID, SessionID: "tf-s1", VisitID: "tf-v1", CreatedAt: now.Add(-58 * time.Minute).Unix(), EventType: 1, URLPath: "/checkout", PageTitle: "Checkout", Hostname: "todo.example.com"},
		{WebsiteID: site.ID, SessionID: "tf-s2", VisitID: "tf-v2", CreatedAt: now.Add(-40 * time.Minute).Unix(), EventType: 1, URLPath: "/", PageTitle: "Home", Hostname: "todo.example.com", ReferrerDomain: "perplexity.ai"},
		{WebsiteID: site.ID, SessionID: "tf-s3", VisitID: "tf-v3", CreatedAt: now.Add(-30 * time.Minute).Unix(), EventType: 1, URLPath: "/blog", PageTitle: "Blog", Hostname: "todo.example.com"},
		{WebsiteID: site.ID, SessionID: "tf-p1", VisitID: "tf-v4", CreatedAt: now.Add(-30 * time.Hour).Unix(), EventType: 1, URLPath: "/old", PageTitle: "Old", Hostname: "todo.example.com", ReferrerDomain: "chatgpt.com"},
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

	col := collect.New(st, ing, nil, collect.Options{Secret: []byte("e2e-todo-secret"), SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("e2e-todo-secret"), auth.DefaultTTL, st),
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
	waitLastOverview := func(must, mustNot string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			last, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`(() => {
				const urls = performance.getEntriesByType('resource')
					.map((entry) => entry.name)
					.filter((name) => name.includes('/overview?'));
				return urls.length ? urls[urls.length - 1] : '';
			})()`))
			if err != nil {
				t.Fatalf("read overview resource entries: %v", err)
			}
			if last != "" && (must == "" || strings.Contains(last, must)) && (mustNot == "" || !strings.Contains(last, mustNot)) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for overview request containing %q and not %q; last = %q", must, mustNot, last)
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
	clickText := func(selector, text string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const node = [...document.querySelectorAll(%q)].find((item) => item.textContent.trim() === %q);
			if (!node) throw new Error('missing element: ' + %q + ' / ' + %q);
			node.click();
		})()`, selector, text, selector, text)
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](expression)); err != nil {
			t.Fatalf("click %s %q: %v", selector, text, err)
		}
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
	waitText("E2E TODO")

	// 1. Overview comparison: request parameters, KPI label and empty compare.
	gotoHash(fmt.Sprintf("#/websites/%s", site.ID))
	waitText("较上一周期")
	waitText("上一周期访客")
	waitLastOverview("compare=prev", "compare=yoy")
	clickText(".compare-switch button", "去年同期")
	waitLastOverview("compare=yoy", "compare=prev")
	waitExpr("empty yoy comparison labels", `[...document.querySelectorAll('.kpi-vs')].every((el) => el.textContent.trim() !== '较去年同期') && !document.body.innerText.includes('去年同期访客')`)
	if pressed, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.querySelector('.compare-switch button[aria-pressed="true"]')?.textContent.trim() ?? ''`)); err != nil || pressed != "去年同期" {
		t.Fatalf("selected compare option = %q, %v; want 去年同期", pressed, err)
	}
	clickText(".compare-switch button", "不对比")
	waitLastOverview("", "compare=")
	waitExpr("no comparison labels after disabling", `document.querySelectorAll('.kpi-vs').length === 0 && !document.body.innerText.includes('上一周期访客') && !document.body.innerText.includes('去年同期访客')`)

	// 2. AI traffic report renders providers, entry pages, channels and detections.
	gotoHash(fmt.Sprintf("#/websites/%s/ai", site.ID))
	waitText("AI 流量")
	waitText("来源提供商")
	waitText("ChatGPT")
	waitText("Perplexity")
	waitText("AI 助手")
	waitText("来源网站")
	if count, err := chromedp.Run(runCtx, chromedp.Evaluate[int](`document.querySelectorAll('.ai-breakdown .clickable-row').length`)); err != nil || count < 5 {
		t.Fatalf("AI breakdown rows = %d, %v; want at least 5", count, err)
	}

	// 3. Reports deep link opens a dimension with its saved filter and clears.
	gotoHash(fmt.Sprintf("#/websites/%s/reports?type=screen&filter=screen:eq:1920x1080", site.ID))
	waitExpr("screen report tab selected", `document.querySelector('.reports-tab[data-type="screen"][aria-selected="true"]') !== null`)
	waitText("1920x1080")
	waitExpr("deep-link filter chip", `[...document.querySelectorAll('.chip')].some((chip) => chip.textContent.includes('屏幕') && chip.textContent.includes('1920x1080'))`)
	clickText(".reports-clear-all", "清空筛选和搜索")
	waitExpr("reports filters cleared", `document.querySelectorAll('.chip').length === 0`)
	// Entry page report: click a row to filter, then clear again.
	gotoHash(fmt.Sprintf("#/websites/%s/reports", site.ID))
	waitExpr("entry report tab selected", `document.querySelector('.reports-tab[data-type="entry"][aria-selected="true"]') !== null`)
	waitExpr("entry row /pricing", `document.querySelector('.reports-row[data-value="/pricing"]') !== null`)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.reports-row[data-value="/pricing"]').click()`)); err != nil {
		t.Fatalf("click entry row: %v", err)
	}
	waitExpr("row filter chip", `[...document.querySelectorAll('.chip')].some((chip) => chip.textContent.includes('入口页') && chip.textContent.includes('/pricing'))`)
	clickText(".reports-clear-all", "清空筛选和搜索")
	waitExpr("reports row filter cleared", `document.querySelectorAll('.chip').length === 0`)

	// 4. Session detail opens the linked visitor profile with merged activity.
	gotoHash(fmt.Sprintf("#/websites/%s/sessions?session=tf-s1", site.ID))
	waitText("查看关联访客")
	clickText(".panel button", "查看关联访客")
	waitExpr("visitor hash", `location.hash.includes('/visitors?distinctId=visitor-a')`)
	waitText("访客 visitor-a")
	waitText("合并活动时间线")
	waitCount(".visitor-section .data-table tbody tr", 2)
	waitCount(".visitor-event", 4)

	// 5. Event property analysis: type summary, numeric summary, trend and value filter.
	gotoHash(fmt.Sprintf("#/websites/%s/events", site.ID))
	waitText("事件")
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`(() => {
		const input = document.querySelector('.filter-field input');
		if (!input) throw new Error('event filter input missing');
		const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
		setter.call(input, 'purchase');
		input.dispatchEvent(new Event('input', { bubbles: true }));
	})()`)); err != nil {
		t.Fatalf("set event filter: %v", err)
	}
	clickText("button", "查询")
	waitText("「purchase」的属性分布")
	waitCount(".property-card", 2)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`(() => {
		const card = [...document.querySelectorAll('.property-card')].find((item) => item.querySelector('strong')?.textContent.trim() === 'amount');
		if (!card) throw new Error('amount property card missing');
		card.querySelector('button').click();
	})()`)); err != nil {
		t.Fatalf("open amount analysis: %v", err)
	}
	waitText("数值摘要")
	waitExpr("numeric value 10", `[...document.querySelectorAll('.analysis-value .value-text')].some((el) => el.textContent.trim() === '10')`)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`document.querySelector('.overlay .panel-header .icon-btn').click()`)); err != nil {
		t.Fatalf("close analysis drawer: %v", err)
	}
	waitExpr("analysis drawer closed", `document.querySelector('.overlay') === null`)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`(() => {
		const card = [...document.querySelectorAll('.property-card')].find((item) => item.querySelector('strong')?.textContent.trim() === 'plan');
		if (!card) throw new Error('plan property card missing');
		card.querySelector('button').click();
	})()`)); err != nil {
		t.Fatalf("open plan analysis: %v", err)
	}
	waitExpr("plan value pro", `[...document.querySelectorAll('.analysis-value .value-text')].some((el) => el.textContent.trim() === 'pro')`)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`(() => {
		const row = [...document.querySelectorAll('.analysis-value')].find((item) => item.textContent.includes('pro'));
		if (!row) throw new Error('pro analysis row missing');
		row.click();
	})()`)); err != nil {
		t.Fatalf("click pro property value: %v", err)
	}
	waitExpr("property filter chip", `[...document.querySelectorAll('.chip')].some((chip) => chip.textContent.includes('plan') && chip.textContent.includes('pro'))`)
}
