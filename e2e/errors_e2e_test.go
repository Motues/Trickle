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

// TestErrorIssueWorkflow drives the browser errors dashboard end to end: two
// fingerprints in different environments, resolving an issue, filtering by
// status/search/environment, and jumping from an occurrence to its session.
//
//	go test -tags e2e ./e2e -run TestErrorIssueWorkflow -v
func TestErrorIssueWorkflow(t *testing.T) {
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "errors.db")
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "E2E Errors", "errors.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	now := time.Now()
	sessions := []store.Session{
		{
			ID: "err-s1", WebsiteID: site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop",
			Screen: "1920x1080", Language: "zh-CN", Country: "CN", City: "Beijing",
			CreatedAt: now.Add(-30 * time.Minute).Unix(),
		},
		{
			ID: "err-s2", WebsiteID: site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop",
			Screen: "1440x900", Language: "en-US", Country: "US", City: "San Francisco",
			CreatedAt: now.Add(-25 * time.Minute).Unix(),
		},
	}
	events := []store.Event{
		{
			WebsiteID: site.ID, SessionID: "err-s1", VisitID: "err-v1",
			CreatedAt: now.Add(-25 * time.Minute).Unix(), EventType: 1,
			URLPath: "/checkout", Hostname: "errors.example.com",
		},
		{
			WebsiteID: site.ID, SessionID: "err-s2", VisitID: "err-v2",
			CreatedAt: now.Add(-15 * time.Minute).Unix(), EventType: 1,
			URLPath: "/pricing", Hostname: "errors.example.com",
		},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	errorEvents := []store.ErrorEvent{
		{
			WebsiteID: site.ID, SessionID: "err-s1", VisitID: "err-v1",
			CreatedAt:   now.Add(-25 * time.Minute).Unix(),
			Fingerprint: "err-fp-prod", Name: "TypeError",
			Message:  "Cannot read properties of undefined (reading total)",
			PagePath: "/checkout", Release: "v1.2.0", Environment: "production",
			Browser: "Chrome", OS: "Windows", Device: "desktop", Country: "CN",
			EventKey: "err-e2e-1",
		},
		{
			WebsiteID: site.ID, SessionID: "err-s1", VisitID: "err-v1",
			CreatedAt:   now.Add(-5 * time.Minute).Unix(),
			Fingerprint: "err-fp-prod", Name: "TypeError",
			Message:  "Cannot read properties of undefined (reading total)",
			PagePath: "/checkout", Release: "v1.2.0", Environment: "production",
			Browser: "Chrome", OS: "Windows", Device: "desktop", Country: "CN",
			EventKey: "err-e2e-2",
		},
		{
			WebsiteID: site.ID, SessionID: "err-s2", VisitID: "err-v2",
			CreatedAt:   now.Add(-15 * time.Minute).Unix(),
			Fingerprint: "err-fp-stage", Name: "ReferenceError",
			Message:  "featureFlag is not defined",
			PagePath: "/pricing", Release: "v1.2.1", Environment: "staging",
			Browser: "Firefox", OS: "macOS", Device: "desktop", Country: "US",
			Handled: true, EventKey: "err-e2e-3",
		},
	}
	for _, event := range errorEvents {
		if _, err := st.InsertErrorEvent(ctx, event); err != nil {
			t.Fatalf("InsertErrorEvent(%s): %v", event.EventKey, err)
		}
	}
	if err := auth.EnsureAdmin(ctx, st, "e2e-errors-password", nil); err != nil {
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
	col := collect.New(st, ing, nil, collect.Options{Secret: []byte("e2e-errors-secret"), SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath, ErrorsEnabled: true},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager([]byte("e2e-errors-secret"), auth.DefaultTTL, st),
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
		)...,
	)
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
				t.Fatalf("evaluate body text: %v", err)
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
	waitSelector := func(selector string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(runCtx, 10*time.Second)
		defer cancel()
		if _, err := chromedp.Run(ctx, chromedp.WaitVisible(chromedp.CSS(selector))); err != nil {
			t.Fatalf("wait selector %s: %v (body: %s)", selector, err, bodyText(runCtx))
		}
	}
	gotoHash := func(hash string) {
		t.Helper()
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](fmt.Sprintf("location.hash = %q", hash))); err != nil {
			t.Fatalf("navigate to %s: %v", hash, err)
		}
	}
	clickByText := func(selector, label string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const el = [...document.querySelectorAll(%q)].find((node) => node.textContent.trim() === %q);
			if (!el) throw new Error(%q);
			el.click();
		})()`, selector, label, "element not found: "+selector+" "+label)
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](expression)); err != nil {
			t.Fatalf("click %q (%s): %v (body: %s)", label, selector, err, bodyText(runCtx))
		}
	}
	rowNames := func() []string {
		t.Helper()
		expression := `[...document.querySelectorAll(".clickable-row")].map((row) => row.querySelector(".error-group-name")?.textContent.trim() ?? "")`
		names, err := chromedp.Run(runCtx, chromedp.Evaluate[[]string](expression))
		if err != nil {
			t.Fatalf("read group rows: %v", err)
		}
		return names
	}
	waitRows := func(want ...string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		wanted := strings.Join(want, "|")
		for {
			got := strings.Join(rowNames(), "|")
			if got == wanted {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("groups = %q, want %q (body: %s)", got, wanted, bodyText(runCtx))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	clickRowAction := func(name, label string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const row = [...document.querySelectorAll(".clickable-row")].find((r) => r.querySelector(".error-group-name")?.textContent.trim() === %q);
			if (!row) throw new Error(%q);
			const button = [...row.querySelectorAll(".error-row-actions button")].find((b) => b.textContent.trim() === %q);
			if (!button) throw new Error(%q);
			button.click();
		})()`, name, "row not found: "+name, label, "action not found: "+label)
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](expression)); err != nil {
			t.Fatalf("click action %q on %s: %v (body: %s)", label, name, err, bodyText(runCtx))
		}
	}
	waitStatus := func(name, want string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const row = [...document.querySelectorAll(".clickable-row")].find((r) => r.querySelector(".error-group-name")?.textContent.trim() === %q);
			return row?.querySelector(".error-status")?.textContent.trim() ?? "";
		})()`, name)
		deadline := time.Now().Add(20 * time.Second)
		for {
			got, err := chromedp.Run(runCtx, chromedp.Evaluate[string](expression))
			if err != nil {
				t.Fatalf("read status for %s: %v", name, err)
			}
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("status for %s = %q, want %q (body: %s)", name, got, want, bodyText(runCtx))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	apiStatus := func(fingerprint string) string {
		t.Helper()
		expression := fmt.Sprintf(`(async () => {
			const endAt = Date.now();
			const startAt = endAt - 24 * 60 * 60 * 1000;
			const response = await fetch("/api/websites/%s/errors?startAt=" + startAt + "&endAt=" + endAt);
			if (!response.ok) throw new Error("errors status " + response.status);
			const payload = await response.json();
			return payload.groups.find((group) => group.fingerprint === %q)?.status ?? "";
		})()`, site.ID, fingerprint)
		got, err := chromedp.Run(runCtx, chromedp.Evaluate[string](expression, chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatalf("fetch error status for %s: %v", fingerprint, err)
		}
		return got
	}
	waitAPIStatus := func(fingerprint, want string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			got := apiStatus(fingerprint)
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("API status for %s = %q, want %q", fingerprint, got, want)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitChip := func(field, value string) {
		t.Helper()
		expression := `[...document.querySelectorAll(".filter-bar .chip")].map((chip) => (chip.querySelector(".chip-field")?.textContent.trim() ?? "") + "=" + (chip.querySelector(".chip-value")?.textContent.trim() ?? ""))`
		wanted := field + "=" + value
		deadline := time.Now().Add(20 * time.Second)
		for {
			chips, err := chromedp.Run(runCtx, chromedp.Evaluate[[]string](expression))
			if err != nil {
				t.Fatalf("read filter chips: %v", err)
			}
			found := false
			for _, chip := range chips {
				if chip == wanted {
					found = true
					break
				}
			}
			if found {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("chips = %v, want %q", chips, wanted)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	clickMetric := func(title, value string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const card = [...document.querySelectorAll(".metric-card")].find((c) => c.querySelector(".metric-title")?.textContent.trim() === %q);
			if (!card) throw new Error(%q);
			const row = [...card.querySelectorAll(".metric-row")].find((r) => r.querySelector(".metric-value")?.textContent.trim() === %q);
			if (!row) throw new Error(%q);
			row.click();
		})()`, title, "metric card not found: "+title, value, "metric row not found: "+value)
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](expression)); err != nil {
			t.Fatalf("click metric %s=%s: %v (body: %s)", title, value, err, bodyText(runCtx))
		}
	}
	clickRow := func(name string) {
		t.Helper()
		expression := fmt.Sprintf(`(() => {
			const row = [...document.querySelectorAll(".clickable-row")].find((r) => r.querySelector(".error-group-name")?.textContent.trim() === %q);
			if (!row) throw new Error(%q);
			row.click();
		})()`, name, "row not found: "+name)
		if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](expression)); err != nil {
			t.Fatalf("open detail for %s: %v (body: %s)", name, err, bodyText(runCtx))
		}
	}
	waitHash := func(part string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			got, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`location.hash`))
			if err != nil {
				t.Fatalf("read location hash: %v", err)
			}
			if strings.Contains(got, part) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("hash = %q, want it to contain %q (body: %s)", got, part, bodyText(runCtx))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Evaluate[any](`localStorage.setItem("trickle.locale", "zh-CN")`)); err != nil {
		t.Fatalf("pin dashboard language: %v", err)
	}
	if _, err := chromedp.Run(runCtx, chromedp.Reload()); err != nil {
		t.Fatalf("reload with pinned language: %v", err)
	}
	waitText("登录")
	waitSelector(`input[name="username"]`)
	if err := chromedp.Do(runCtx,
		chromedp.SetValue(`input[name="username"]`, "admin"),
		chromedp.SetValue(`input[name="password"]`, "e2e-errors-password"),
		chromedp.Click(`button[type="submit"]`),
	); err != nil {
		t.Fatalf("login: %v", err)
	}
	waitText("E2E Errors")

	// The errors dashboard loads both fingerprints and their environments.
	gotoHash(fmt.Sprintf("#/websites/%s/errors", site.ID))
	waitText("按指纹分组")
	waitRows("TypeError", "ReferenceError")
	waitText("production")
	waitText("staging")

	// Resolve the production issue; the status survives in the API and the UI.
	clickRowAction("TypeError", "解决")
	waitStatus("TypeError", "已解决")
	waitAPIStatus("err-fp-prod", "resolved")
	clickByText(".errors-status-tabs button", "已解决")
	waitRows("TypeError")
	waitChip("状态", "已解决")
	clickByText(".errors-status-tabs button", "全部")
	waitRows("TypeError", "ReferenceError")

	// Searching narrows to the matching message; clearing restores both groups.
	if _, err := chromedp.Run(runCtx, chromedp.SetValue(`.search-input`, "featureFlag")); err != nil {
		t.Fatalf("fill error search: %v", err)
	}
	waitRows("ReferenceError")
	waitChip("搜索", "featureFlag")
	clickByText(".errors-toolbar button", "清除")
	waitRows("TypeError", "ReferenceError")

	// Clicking an environment card filters to the staging issue.
	clickMetric("环境", "staging")
	waitRows("ReferenceError")
	waitChip("环境", "staging")

	// Opening the occurrence session deep-links into the sessions drawer.
	clickRow("ReferenceError")
	waitText("错误详情")
	waitSelector(".error-occurrence-session")
	clickByText(".error-occurrence-session", "查看会话")
	waitHash("session=err-s2")
	waitText("会话 err-s2")
}
