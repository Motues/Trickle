//go:build e2e

package e2e

import (
	"context"
	"encoding/base32"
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

// TestTwoFactorSetupLoginAndDisable drives the account page and the two-step
// login in a real browser: enable 2FA (password -> QR/secret -> TOTP code ->
// one-time recovery codes), sign out, sign back in with password + TOTP, then
// disable 2FA with the current password.
//
//	go test -tags e2e ./e2e -run TestTwoFactor -v
func TestTwoFactorSetupLoginAndDisable(t *testing.T) {
	assets, ok := web.Dist()
	if !ok {
		t.Skip("web/dist is not built; run pnpm --dir web run build")
	}
	browser := findBrowser(t)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "twofa.db")
	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if _, err := st.CreateWebsite(ctx, "2FA Site", "example.com", "UTC"); err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if err := auth.EnsureAdmin(ctx, st, "e2e-password", nil); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ing := ingest.New(st, ingest.Options{QueueSize: 256, BatchSize: 32, FlushInterval: 10 * time.Millisecond, Logger: log})
	ing.Start()
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(stopCtx)
	}()
	secretBytes := []byte("e2e-2fa-secret-value")
	col := collect.New(st, ing, nil, collect.Options{Secret: secretBytes, SaltRotation: "month", Logger: log})
	srv := httptest.NewServer(httpapi.New(httpapi.Deps{
		Config:    config.Config{DBPath: dbPath},
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      auth.NewManager(secretBytes, auth.DefaultTTL, st),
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
		expr := fmt.Sprintf("document.body && document.body.innerText.includes(%q)", text)
		for {
			found, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](expr))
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
	clickButton := func(label string) {
		t.Helper()
		expr := fmt.Sprintf(`(() => {
			const b = [...document.querySelectorAll("button")].find(el => el.textContent.trim() === %q);
			if (!b) return false;
			b.click();
			return true;
		})()`, label)
		clicked, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](expr))
		if err != nil || !clicked {
			t.Fatalf("click button %q: %v (found=%v, body=%s)", label, err, clicked, bodyText(runCtx))
		}
	}
	login := func(code string) {
		t.Helper()
		waitSelector(`.login-screen input[name="username"]`)
		waitSelector(`.login-screen input[name="password"]`)
		if err := chromedp.Do(runCtx,
			chromedp.SetValue(`.login-screen input[name="username"]`, "admin"),
			chromedp.SetValue(`.login-screen input[name="password"]`, "e2e-password"),
		); err != nil {
			t.Fatalf("submit password: %v", err)
		}
		submitLoginForm(t, runCtx)
		if code != "" {
			waitText("双因素认证")
			waitSelector(`.login-screen input[name="code"]`)
			if err := chromedp.Do(runCtx,
				chromedp.SetValue(`.login-screen input[name="code"]`, code),
			); err != nil {
				t.Fatalf("submit verification code: %v", err)
			}
			submitLoginForm(t, runCtx)
		}
		waitText("全部站点")
	}
	logout := func() {
		t.Helper()
		clicked, err := chromedp.Run(runCtx, chromedp.Evaluate[bool](`(() => { const el = document.querySelector(".user-trigger"); if (!el) return false; el.click(); return true; })()`))
		if err != nil || !clicked {
			t.Fatalf("open user menu: %v (clicked=%v)", err, clicked)
		}
		waitSelector(`.user-popover`)
		clickButton("退出登录")
		waitSelector(`.login-screen input[name="username"]`)
	}
	totpCodeFor := func(secret string, at time.Time) string {
		t.Helper()
		key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
		if err != nil {
			t.Fatalf("decode TOTP secret: %v", err)
		}
		return auth.TOTPCodeAt(key, auth.TOTPStep(at))
	}

	if _, err := chromedp.Run(runCtx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	waitSelector(`input[name="username"]`)
	login("")

	// Enable 2FA from the account page.
	gotoHash("#/account")
	waitText("账户设置")
	waitText("启用双因素认证")
	clickButton("启用双因素认证")
	waitSelector(`.panel--modal`)
	waitSelector(`.panel--modal input[name="password"]`)
	if err := chromedp.Do(runCtx,
		chromedp.SetValue(`.panel--modal input[name="password"]`, "e2e-password"),
		chromedp.Click(`.panel--modal button[type="submit"]`),
	); err != nil {
		t.Fatalf("submit setup password: %v", err)
	}
	waitSelector(`.twofa-secret-value`)
	secret, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.querySelector(".twofa-secret-value").textContent.trim()`))
	if err != nil || secret == "" {
		t.Fatalf("read manual secret: %v", err)
	}
	qrSrc, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.querySelector(".twofa-qr")?.getAttribute("src") ?? ""`))
	if err != nil || !strings.HasPrefix(qrSrc, "data:image/svg+xml;base64,") {
		t.Fatalf("QR image source = %q, %v", qrSrc, err)
	}
	enableCode := totpCodeFor(secret, time.Now())
	if err := chromedp.Do(runCtx,
		chromedp.SetValue(`.panel--modal input[name="code"]`, enableCode),
		chromedp.Click(`.panel--modal button[type="submit"]`),
	); err != nil {
		t.Fatalf("submit enable code: %v", err)
	}
	waitSelector(`.twofa-codes li`)
	count, err := chromedp.Run(runCtx, chromedp.Evaluate[int](`document.querySelectorAll(".twofa-codes li").length`))
	if err != nil || count != auth.RecoveryCodeCount {
		t.Fatalf("recovery code count = %d, %v; want %d", count, err, auth.RecoveryCodeCount)
	}
	clickButton("我已保存恢复码")
	if _, err := chromedp.Run(runCtx, chromedp.WaitNotPresent(chromedp.CSS(".panel--modal"))); err != nil {
		t.Fatalf("recovery panel did not close: %v", err)
	}
	waitSelector(`.twofa-remaining`)
	waitText("已启用")

	// Password-only login now stops at the second factor.
	logout()
	login(totpCodeFor(secret, time.Now().Add(auth.TOTPPeriod)))
	waitText("2FA Site")

	// The account page shows the enabled state and lets the password disable 2FA.
	gotoHash("#/account")
	waitText("账户设置")
	waitText("剩余恢复码：10 个")
	clickButton("关闭双因素认证")
	waitSelector(`.panel--modal input[name="password"]`)
	if err := chromedp.Do(runCtx,
		chromedp.SetValue(`.panel--modal input[name="password"]`, "e2e-password"),
		chromedp.Click(`.panel--modal button[type="submit"]`),
	); err != nil {
		t.Fatalf("submit disable password: %v", err)
	}
	waitText("未启用")

	// Disabling restores the one-step login.
	logout()
	login("")
	if _, err := st.GetUserTOTP(ctx, mustAdminID(t, st)); err == nil {
		t.Fatal("TOTP row still exists after browser disable flow")
	}
}

func mustAdminID(t *testing.T, st *store.Store) string {
	t.Helper()
	user, err := st.GetUserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	return user.ID
}

// submitLoginForm submits the visible login form through the DOM instead of a
// synthetic mouse click, which can land on a transient overlay while the app
// swaps between the dashboard and the login screen.
func submitLoginForm(t *testing.T, ctx context.Context) {
	t.Helper()
	submitted, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
		const form = document.querySelector('.login-screen form');
		if (!form) return false;
		form.requestSubmit();
		return true;
	})()`))
	if err != nil || !submitted {
		t.Fatalf("submit login form: %v (submitted=%v, body: %s)", err, submitted, bodyText(ctx))
	}
}
