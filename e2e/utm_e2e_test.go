//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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

// TestUtmReportFiltersAndOverview drives the UTM report in a real browser:
// the five dimension tables match the metrics API and seeded data, clicking a
// row filters the table and shows a chip, and "View in overview" keeps that
// filter while the overview KPIs match the same filtered numbers.
//
//	go test -tags e2e ./e2e -run TestUtmReport -v
//
// It requires web/dist to be built (pnpm --dir web run build) and Chrome/Edge.
func TestUtmReportFiltersAndOverview(t *testing.T) {
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "utm.db")
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "E2E UTM", "utm.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	now := time.Now()
	sessions := []store.Session{
		{
			ID: "utm-s1", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop",
			Screen: "1920x1080", Language: "zh-CN", Country: "CN", City: "Beijing",
			CreatedAt: now.Add(-3 * time.Hour).Unix(),
		},
		{
			ID: "utm-s2", WebsiteID: site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop",
			Screen: "1440x900", Language: "en-US", Country: "US", City: "New York",
			CreatedAt: now.Add(-2 * time.Hour).Unix(),
		},
		{
			ID: "utm-s3", WebsiteID: site.ID, Browser: "Safari", OS: "iOS", Device: "mobile",
			Screen: "390x844", Language: "en-US", Country: "GB", City: "London",
			CreatedAt: now.Add(-90 * time.Minute).Unix(),
		},
		{
			ID: "utm-s4", WebsiteID: site.ID, Browser: "Edge", OS: "Windows", Device: "desktop",
			Screen: "1366x768", Language: "de-DE", Country: "DE", City: "Berlin",
			CreatedAt: now.Add(-60 * time.Minute).Unix(),
		},
		{
			ID: "utm-s5", WebsiteID: site.ID, Browser: "Chrome", OS: "Android", Device: "mobile",
			Screen: "412x915", Language: "en-US", Country: "US", City: "Austin",
			CreatedAt: now.Add(-30 * time.Minute).Unix(),
		},
	}
	google := func(path string, at time.Time) store.Event {
		return store.Event{
			WebsiteID: site.ID, SessionID: "utm-s1", VisitID: "utm-v1",
			CreatedAt: at.Unix(), EventType: 1, URLPath: path, Hostname: "utm.example.com",
			UTMSource: "google", UTMMedium: "cpc", UTMCampaign: "spring",
			UTMContent: "banner-a", UTMTerm: "running shoes",
		}
	}
	events := []store.Event{
		google("/landing", now.Add(-3*time.Hour)),
		google("/pricing", now.Add(-170*time.Minute)),
		{
			WebsiteID: site.ID, SessionID: "utm-s2", VisitID: "utm-v2",
			CreatedAt: now.Add(-2 * time.Hour).Unix(), EventType: 1, URLPath: "/",
			Hostname: "utm.example.com", UTMSource: "google", UTMMedium: "cpc",
			UTMCampaign: "spring", UTMContent: "banner-a", UTMTerm: "running shoes",
		},
		{
			WebsiteID: site.ID, SessionID: "utm-s3", VisitID: "utm-v3",
			CreatedAt: now.Add(-90 * time.Minute).Unix(), EventType: 1, URLPath: "/blog",
			Hostname: "utm.example.com", UTMSource: "newsletter", UTMMedium: "email",
			UTMCampaign: "summer", UTMContent: "header", UTMTerm: "analytics",
		},
		{
			WebsiteID: site.ID, SessionID: "utm-s4", VisitID: "utm-v4",
			CreatedAt: now.Add(-60 * time.Minute).Unix(), EventType: 1, URLPath: "/",
			Hostname: "utm.example.com",
		},
		{
			WebsiteID: site.ID, SessionID: "utm-s5", VisitID: "utm-v5",
			CreatedAt: now.Add(-30 * time.Minute).Unix(), EventType: 1, URLPath: "/promo",
			Hostname: "utm.example.com", UTMSource: "bing", UTMMedium: "cpc",
			UTMCampaign: "winter", UTMContent: "banner-b", UTMTerm: "trickle",
		},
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
	col := collect.New(st, ing, nil, collect.Options{Secret: []byte("e2e-utm-secret"), SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("e2e-utm-secret"), auth.DefaultTTL, st),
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
	waitCount := func(expression string, want int) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			got, err := chromedp.Run(runCtx, chromedp.Evaluate[int](expression))
			if err != nil {
				t.Fatalf("evaluate %q: %v", expression, err)
			}
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %d from %q, have %d (body: %s)", want, expression, got, bodyText(runCtx))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitString := func(expression, want string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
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
	gotoHash := func(hash string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf("location.hash = %q", hash))); err != nil {
			t.Fatalf("navigate to %s: %v", hash, err)
		}
	}
	// readTable maps each visible UTM row value to [pageviews, visitors].
	readTable := func() map[string][]string {
		t.Helper()
		expression := `(() => {
			const out = {};
			document.querySelectorAll('.utm-table .utm-row').forEach((row) => {
				out[row.dataset.value] = [
					row.querySelector('.utm-cell-pageviews').textContent.trim(),
					row.querySelector('.utm-cell-visitors').textContent.trim(),
				];
			});
			return out;
		})()`
		rows, err := chromedp.Run(runCtx, chromedp.Evaluate[map[string][]string](expression))
		if err != nil {
			t.Fatalf("read UTM table: %v", err)
		}
		return rows
	}
	// fetchMetrics reads the same metrics endpoint the page uses for the last
	// 24 hours, optionally with one canonical filter.
	fetchMetrics := func(metricType, filter string) map[string][]string {
		t.Helper()
		setFilter := ""
		if filter != "" {
			setFilter = fmt.Sprintf("params.set('filter', %q);", filter)
		}
		expression := fmt.Sprintf(`(async () => {
			const endAt = Date.now();
			const startAt = endAt - 24 * 60 * 60 * 1000;
			const params = new URLSearchParams({
				type: %q,
				startAt: String(startAt),
				endAt: String(endAt),
				limit: '20',
				offset: '0',
			});
			%s
			const response = await fetch('/api/websites/%s/metrics?' + params.toString());
			if (!response.ok) throw new Error('metrics status ' + response.status);
			const payload = await response.json();
			return Object.fromEntries(payload.values.map((value) => [
				value.value,
				[String(value.count), String(value.visitors)],
			]));
		})()`, metricType, setFilter, site.ID)
		got, err := chromedp.Run(runCtx, chromedp.Evaluate[map[string][]string](expression, chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatalf("fetch %s metrics: %v", metricType, err)
		}
		return got
	}
	clickRow := func(value string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const row = [...document.querySelectorAll('.utm-table .utm-row')]
				.find((item) => item.dataset.value === %q);
			if (!row) throw new Error('UTM row not found: ' + %q);
			row.click();
		})()`, value, value)
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](expression)); err != nil {
			t.Fatalf("click UTM row %q: %v", value, err)
		}
	}
	readChip := func() (field, value string) {
		t.Helper()
		expression := `(() => {
			const chip = document.querySelector('.chip');
			if (!chip) return ['', ''];
			return [
				chip.querySelector('.chip-field')?.textContent.trim() ?? '',
				chip.querySelector('.chip-value')?.textContent.trim() ?? '',
			];
		})()`
		got, err := chromedp.Run(runCtx, chromedp.Evaluate[[]string](expression))
		if err != nil {
			t.Fatalf("read filter chip: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("unexpected filter chip payload: %v", got)
		}
		return got[0], got[1]
	}
	// fetchOverviewStats returns the three totals shown in the overview KPIs.
	fetchOverviewStats := func(filter string) map[string]string {
		t.Helper()
		expression := fmt.Sprintf(`(async () => {
			const endAt = Date.now();
			const startAt = endAt - 24 * 60 * 60 * 1000;
			const params = new URLSearchParams({
				startAt: String(startAt),
				endAt: String(endAt),
				filter: %q,
			});
			const response = await fetch('/api/websites/%s/overview?' + params.toString());
			if (!response.ok) throw new Error('overview status ' + response.status);
			const payload = await response.json();
			return {
				pageviews: String(payload.stats.pageviews),
				visitors: String(payload.stats.visitors),
				visits: String(payload.stats.visits),
			};
		})()`, filter, site.ID)
		got, err := chromedp.Run(runCtx, chromedp.Evaluate[map[string]string](expression, chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatalf("fetch overview stats: %v", err)
		}
		return got
	}

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`localStorage.setItem('trickle.locale', 'zh-CN')`,
	)); err != nil {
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
	waitText("E2E UTM")

	// The site navigation must expose the UTM report and the route must render
	// the source table by default.
	gotoHash(fmt.Sprintf("#/websites/%s/utm", site.ID))
	waitText("UTM 报告")
	waitString(`document.querySelector('.utm-tab[aria-selected="true"]')?.dataset.type ?? ''`, "utm_source")
	waitCount(`document.querySelectorAll('.utm-table .utm-row').length`, 4)
	waitText("(not set)")
	if sourceNav, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](
		`!!document.querySelector('.site-tabs a[href="#/websites/`+site.ID+`/utm"]')`,
	)); err != nil || !sourceNav {
		t.Fatalf("UTM report link missing from site navigation: %v (%v)", sourceNav, err)
	}

	// The source table matches both the seeded expectations and the metrics API.
	wantSource := map[string][]string{
		"google":     {"3", "2"},
		"newsletter": {"1", "1"},
		"bing":       {"1", "1"},
		"(not set)":  {"1", "1"},
	}
	gotSource := readTable()
	if !reflect.DeepEqual(gotSource, wantSource) {
		t.Fatalf("source table = %v, want %v", gotSource, wantSource)
	}
	apiSource := fetchMetrics("utm_source", "")
	if !reflect.DeepEqual(apiSource, wantSource) {
		t.Fatalf("utm_source API = %v, want %v", apiSource, wantSource)
	}
	// Every other dimension also renders its seeded rows and matches its API.
	wantDimensions := map[string]map[string][]string{
		"utm_medium": {
			"cpc":       {"4", "3"},
			"email":     {"1", "1"},
			"(not set)": {"1", "1"},
		},
		"utm_campaign": {
			"spring":    {"3", "2"},
			"summer":    {"1", "1"},
			"winter":    {"1", "1"},
			"(not set)": {"1", "1"},
		},
		"utm_content": {
			"banner-a":  {"3", "2"},
			"header":    {"1", "1"},
			"banner-b":  {"1", "1"},
			"(not set)": {"1", "1"},
		},
		"utm_term": {
			"running shoes": {"3", "2"},
			"analytics":     {"1", "1"},
			"trickle":       {"1", "1"},
			"(not set)":     {"1", "1"},
		},
	}
	for metricType, want := range wantDimensions {
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf(
			`document.querySelector('.utm-tab[data-type="%s"]').click()`, metricType,
		))); err != nil {
			t.Fatalf("open %s tab: %v", metricType, err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			selected, err := chromedp.Run(runCtx, chromedp.Evaluate[string](
				`document.querySelector('.utm-tab[aria-selected="true"]')?.dataset.type ?? ''`,
			))
			if err != nil {
				t.Fatalf("read selected tab: %v", err)
			}
			if selected == metricType {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("tab %s did not become active (have %q)", metricType, selected)
			}
			time.Sleep(100 * time.Millisecond)
		}
		// Wait for the table to contain a seeded row for this dimension; the
		// previous dimension's rows disappear when the request starts.
		firstValue := ""
		for value := range want {
			if value != "(not set)" {
				firstValue = value
				break
			}
		}
		waitCount(fmt.Sprintf(
			`document.querySelectorAll('.utm-table .utm-row[data-value="%s"]').length`, firstValue,
		), 1)
		got := readTable()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s table = %v, want %v", metricType, got, want)
		}
		api := fetchMetrics(metricType, "")
		if !reflect.DeepEqual(api, want) {
			t.Fatalf("%s API = %v, want %v", metricType, api, want)
		}
	}

	// Return to Source and filter by google.
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.utm-tab[data-type="utm_source"]').click()`,
	)); err != nil {
		t.Fatalf("open source tab: %v", err)
	}
	waitCount(`document.querySelectorAll('.utm-table .utm-row[data-value="google"]').length`, 1)
	clickRow("google")
	waitCount(`document.querySelectorAll('.chip').length`, 1)
	chipField, chipValue := readChip()
	if chipField != "UTM 来源" || chipValue != "google" {
		t.Fatalf("filter chip = %q / %q, want UTM 来源 / google", chipField, chipValue)
	}
	waitCount(`document.querySelectorAll('.utm-table .utm-row').length`, 1)
	waitCount(`document.querySelectorAll('.utm-table .utm-row[data-value="google"]').length`, 1)
	gotFiltered := readTable()
	wantFiltered := map[string][]string{"google": {"3", "2"}}
	if !reflect.DeepEqual(gotFiltered, wantFiltered) {
		t.Fatalf("filtered source table = %v, want %v", gotFiltered, wantFiltered)
	}
	apiFiltered := fetchMetrics("utm_source", "utm_source:eq:google")
	if !reflect.DeepEqual(apiFiltered, wantFiltered) {
		t.Fatalf("filtered utm_source API = %v, want %v", apiFiltered, wantFiltered)
	}

	// Clicking the same row again removes the filter and restores every row.
	clickRow("google")
	waitCount(`document.querySelectorAll('.chip').length`, 0)
	waitCount(`document.querySelectorAll('.utm-table .utm-row').length`, 4)
	if got := readTable(); !reflect.DeepEqual(got, wantSource) {
		t.Fatalf("source table after removing the filter = %v, want %v", got, wantSource)
	}

	// Apply the filter again, then verify it carries across dimensions: with
	// utm_source=google only the cpc medium row remains.
	waitCount(`document.querySelectorAll('.utm-table .utm-row[data-value="google"]').length`, 1)
	clickRow("google")
	waitCount(`document.querySelectorAll('.chip').length`, 1)
	waitCount(`document.querySelectorAll('.utm-table .utm-row').length`, 1)
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](
		`document.querySelector('.utm-tab[data-type="utm_medium"]').click()`,
	)); err != nil {
		t.Fatalf("open medium tab: %v", err)
	}
	waitCount(`document.querySelectorAll('.utm-table .utm-row[data-value="cpc"]').length`, 1)
	waitCount(`document.querySelectorAll('.utm-table .utm-row').length`, 1)
	gotMedium := readTable()
	wantMedium := map[string][]string{"cpc": {"3", "2"}}
	if !reflect.DeepEqual(gotMedium, wantMedium) {
		t.Fatalf("filtered medium table = %v, want %v", gotMedium, wantMedium)
	}
	apiMedium := fetchMetrics("utm_medium", "utm_source:eq:google")
	if !reflect.DeepEqual(apiMedium, wantMedium) {
		t.Fatalf("filtered utm_medium API = %v, want %v", apiMedium, wantMedium)
	}

	// "View in overview" navigates to the site overview, keeps the same filter
	// chip and shows the same filtered totals the UTM table reported.
	if err := chromedp.Do(runCtx, chromedp.Click(`.utm-overview-link`)); err != nil {
		t.Fatalf("open overview from UTM: %v", err)
	}
	waitString(`location.hash`, fmt.Sprintf("#/websites/%s", site.ID))
	waitCount(`document.querySelectorAll('.kpi .kpi-value').length`, 5)
	waitCount(`document.querySelectorAll('.chip').length`, 1)
	overviewField, overviewValue := readChip()
	if overviewField != "UTM 来源" || overviewValue != "google" {
		t.Fatalf("overview filter chip = %q / %q, want UTM 来源 / google", overviewField, overviewValue)
	}
	overviewKPIs, err := chromedp.Run(runCtx, chromedp.Evaluate[map[string]string](`(() => {
		const out = {};
		document.querySelectorAll('.kpi').forEach((card) => {
			const label = card.querySelector('.kpi-label')?.textContent.trim() ?? '';
			const value = card.querySelector('.kpi-value')?.textContent.trim() ?? '';
			out[label] = value;
		});
		return out;
	})()`))
	if err != nil {
		t.Fatalf("read overview KPIs: %v", err)
	}
	wantKPIs := map[string]string{
		"页面浏览量": "3",
		"访客数":   "2",
		"访问次数":  "2",
	}
	for label, want := range wantKPIs {
		if overviewKPIs[label] != want {
			t.Fatalf("overview KPI %q = %q, want %q (all: %v)", label, overviewKPIs[label], want, overviewKPIs)
		}
	}
	apiStats := fetchOverviewStats("utm_source:eq:google")
	if apiStats["pageviews"] != "3" || apiStats["visitors"] != "2" || apiStats["visits"] != "2" {
		t.Fatalf("filtered overview API stats = %v, want pageviews=3 visitors=2 visits=2", apiStats)
	}
	// Guard against an accidentally unfiltered overview: those totals would be
	// 6 pageviews and 5 visitors.
	if overviewKPIs["页面浏览量"] == "6" {
		t.Fatalf("overview ignored the UTM filter: %v", overviewKPIs)
	}
	if strings.TrimSpace(overviewValue) == "" {
		t.Fatalf("overview lost the UTM filter chip")
	}
}
