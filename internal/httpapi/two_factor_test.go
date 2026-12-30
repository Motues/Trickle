package httpapi

import (
	"context"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/auth"
)

func newJarClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{Jar: jar}
}

func totpCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	return auth.TOTPCodeAt(key, auth.TOTPStep(at))
}

func loginPassword(t *testing.T, s *testServer, client *http.Client) (int, loginResponse, []byte) {
	t.Helper()
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin",
		"password": testPassword,
	}, csrf())
	var resp loginResponse
	if status == http.StatusOK {
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("decode login response: %v (%s)", err, body)
		}
	}
	return status, resp, body
}

func enableTwoFactor(t *testing.T, s *testServer, client *http.Client) (secret string, recovery []string) {
	t.Helper()
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/setup",
		map[string]string{"currentPassword": testPassword}, csrf())
	if status != http.StatusOK {
		t.Fatalf("setup status = %d, body = %s", status, body)
	}
	var setup twoFactorSetupResponse
	if err := json.Unmarshal(body, &setup); err != nil {
		t.Fatalf("decode setup: %v (%s)", err, body)
	}
	if setup.Secret == "" || setup.OTPAuthURI == "" || !strings.HasPrefix(setup.QRCode, "data:image/svg+xml;base64,") {
		t.Fatalf("incomplete setup response: %+v", setup)
	}
	encoded, err := decodeQRDataURL(setup.QRCode)
	if err != nil || !strings.Contains(encoded, "<svg") {
		t.Fatalf("qr payload is not SVG: %v", err)
	}
	row, err := s.st.GetUserTOTP(context.Background(), "missing")
	_ = row
	_ = err

	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/enable",
		map[string]string{"code": totpCode(t, setup.Secret, time.Now())}, csrf())
	if status != http.StatusOK {
		t.Fatalf("enable status = %d, body = %s", status, body)
	}
	var enabled twoFactorRecoveryCodesResponse
	if err := json.Unmarshal(body, &enabled); err != nil {
		t.Fatalf("decode enable: %v (%s)", err, body)
	}
	if len(enabled.RecoveryCodes) != auth.RecoveryCodeCount {
		t.Fatalf("recovery codes = %d, want %d", len(enabled.RecoveryCodes), auth.RecoveryCodeCount)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/2fa", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status after enable = %d, body = %s", status, body)
	}
	var postEnable twoFactorStatusResponse
	if err := json.Unmarshal(body, &postEnable); err != nil {
		t.Fatalf("decode post-enable status: %v (%s)", err, body)
	}
	if !postEnable.Enabled || postEnable.Pending || postEnable.RecoveryCodesRemaining != auth.RecoveryCodeCount {
		t.Fatalf("post-enable status = %+v, want enabled with %d recovery codes", postEnable, auth.RecoveryCodeCount)
	}
	return setup.Secret, enabled.RecoveryCodes
}

func decodeQRDataURL(value string) (string, error) {
	const prefix = "data:image/svg+xml;base64,"
	if !strings.HasPrefix(value, prefix) {
		return "", nil
	}
	raw := strings.TrimPrefix(value, prefix)
	decoded, err := base64.StdEncoding.DecodeString(raw)
	return string(decoded), err
}

func TestTwoFactorEnableLoginAndDisable(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	other := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/2fa", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	var statusResp twoFactorStatusResponse
	if err := json.Unmarshal(body, &statusResp); err != nil || statusResp.Enabled {
		t.Fatalf("initial status = %+v, %v", statusResp, err)
	}

	// Setup requires the current password.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/setup", map[string]string{"currentPassword": "wrong"}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("setup with wrong password = %d, want 401", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/setup", map[string]string{}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("setup without password = %d, want 400", status)
	}

	secret, recovery := enableTwoFactor(t, s, client)
	// The TOTP secret is encrypted at rest and the pending row is enabled.
	row, err := s.st.GetUserTOTP(context.Background(), mustUserID(t, s, "admin"))
	if err != nil {
		t.Fatalf("GetUserTOTP: %v", err)
	}
	if !row.Enabled() {
		t.Fatal("TOTP row is not enabled after confirmation")
	}
	if row.SecretCipher == secret || strings.Contains(row.SecretCipher, secret) {
		t.Fatal("TOTP secret was stored in plaintext")
	}
	// Enabling revokes the sessions that existed before it, including the
	// second browser and the pre-enable cookie of this browser.
	status, _, _ = doClientJSON(t, other, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("other session after enable = %d, want 401", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("current session after enable = %d, want 200", status)
	}

	// A password-only login no longer yields a dashboard session.
	client = newJarClient(t)
	status, resp, body := loginPassword(t, s, client)
	if status != http.StatusOK || !resp.TwoFactorRequired || resp.Challenge == "" {
		t.Fatalf("password login status = %d, resp = %+v, body = %s", status, resp, body)
	}
	if cookie := sessionCookieOptional(t, client, s.ts.URL); cookie != "" {
		t.Fatal("password-only login issued a session cookie")
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("management API with password only = %d, want 401", status)
	}

	// Wrong code is rejected and counted; the challenge can still be retried.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": "000000"}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong TOTP = %d, want 401", status)
	}

	// Enabling consumed the current step, so a fresh login uses the next one.
	code := totpCode(t, secret, time.Now().Add(auth.TOTPPeriod))
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": code}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("valid TOTP login = %d, body = %s", status, body)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("session after TOTP login = %d, want 200", status)
	}

	// Replaying the same challenge or the same TOTP step fails.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": code}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("replayed challenge = %d, want 401", status)
	}
	// A fresh challenge cannot reuse a TOTP step that already logged in.
	replayClient := newJarClient(t)
	status, replayResp, _ := loginPassword(t, s, replayClient)
	if status != http.StatusOK || !replayResp.TwoFactorRequired {
		t.Fatalf("password login for TOTP replay = %d", status)
	}
	status, _, _ = doClientJSON(t, replayClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": replayResp.Challenge, "code": code}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("replayed TOTP step = %d, want 401", status)
	}

	// Recovery codes are single use and do not require a TOTP window.
	recoveryClient := newJarClient(t)
	status, resp, body = loginPassword(t, s, recoveryClient)
	if status != http.StatusOK || !resp.TwoFactorRequired {
		t.Fatalf("password login for recovery = %d, %s", status, body)
	}
	status, _, body = doClientJSON(t, recoveryClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": recovery[0]}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("recovery code login = %d, body = %s", status, body)
	}
	status, _, _ = doClientJSON(t, recoveryClient, http.MethodGet, s.ts.URL+"/api/auth/2fa", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("authenticated recovery client status = %d", status)
	}
	var afterRecovery twoFactorStatusResponse
	_, _, body = doClientJSON(t, recoveryClient, http.MethodGet, s.ts.URL+"/api/auth/2fa", nil, nil)
	if err := json.Unmarshal(body, &afterRecovery); err != nil || afterRecovery.RecoveryCodesRemaining != auth.RecoveryCodeCount-1 {
		t.Fatalf("recovery remaining = %+v, %v", afterRecovery, err)
	}
	// Reusing the same recovery code fails.
	reuseClient := newJarClient(t)
	status, resp, _ = loginPassword(t, s, reuseClient)
	if status != http.StatusOK || !resp.TwoFactorRequired {
		t.Fatalf("password login for recovery reuse = %d", status)
	}
	status, _, _ = doClientJSON(t, reuseClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": recovery[0]}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("reused recovery code = %d, want 401", status)
	}

	// Regenerating recovery codes requires the password or a valid code.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/recovery-codes",
		map[string]string{"currentPassword": "wrong"}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("regenerate with wrong password = %d, want 401", status)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/recovery-codes",
		map[string]string{"currentPassword": testPassword}, csrf())
	if status != http.StatusOK {
		t.Fatalf("regenerate recovery codes = %d, body = %s", status, body)
	}
	var rotated twoFactorRecoveryCodesResponse
	if err := json.Unmarshal(body, &rotated); err != nil || len(rotated.RecoveryCodes) != auth.RecoveryCodeCount {
		t.Fatalf("rotated codes = %+v, %v", rotated, err)
	}
	if rotated.RecoveryCodes[0] == recovery[1] {
		t.Fatal("regenerated recovery codes reused old values")
	}

	// Disabling requires a proof and invalidates every old session and code.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/disable",
		map[string]string{"currentPassword": "wrong"}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("disable with wrong password = %d, want 401", status)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/disable",
		map[string]string{"currentPassword": testPassword}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("disable = %d, body = %s", status, body)
	}
	status, _, _ = doClientJSON(t, recoveryClient, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("other session after disable = %d, want 401", status)
	}
	if _, err := s.st.GetUserTOTP(context.Background(), mustUserID(t, s, "admin")); err == nil {
		t.Fatal("TOTP row still exists after disable")
	}
	// After disabling, password login is back to the original 204 flow.
	plain := newJarClient(t)
	status, _, body = doClientJSON(t, plain, http.MethodPost, s.ts.URL+"/api/auth/login",
		map[string]string{"username": "admin", "password": testPassword}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("plain login after disable = %d, body = %s", status, body)
	}
}

func mustUserID(t *testing.T, s *testServer, username string) string {
	t.Helper()
	u, err := s.st.GetUserByUsername(context.Background(), username)
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	return u.ID
}

func sessionCookieOptional(t *testing.T, client *http.Client, base string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	for _, cookie := range client.Jar.Cookies(u) {
		if cookie.Name == auth.CookieName {
			return cookie.Value
		}
	}
	return ""
}
func TestTwoFactorTOTPLimiterIsPerAccount(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	secret, _ := enableTwoFactor(t, s, client)

	// Start a challenge from one address, then try codes from different
	// addresses so the IP limiter stays fresh while the per-account TOTP
	// limiter accumulates failures.
	loginClient := newJarClient(t)
	status, resp, body := loginPassword(t, s, loginClient)
	if status != http.StatusOK || !resp.TwoFactorRequired {
		t.Fatalf("password login = %d, %s", status, body)
	}
	for i := 0; i < 5; i++ {
		headers := withCSRF(map[string]string{"X-Forwarded-For": "203.0.113." + strconv.Itoa(10+i)})
		status, _, _ = doClientJSON(t, loginClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
			map[string]string{"challenge": resp.Challenge, "code": "000000"}, headers)
		if status != http.StatusUnauthorized {
			t.Fatalf("wrong TOTP attempt %d = %d, want 401", i+1, status)
		}
	}
	// A valid code from yet another address is still locked out by the
	// per-account TOTP budget.
	headers := withCSRF(map[string]string{"X-Forwarded-For": "203.0.113.99"})
	code := totpCode(t, secret, time.Now().Add(2*auth.TOTPPeriod))
	status, header, body := doClientJSON(t, loginClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": code}, headers)
	if status != http.StatusTooManyRequests {
		t.Fatalf("valid TOTP after 5 failures = %d, body = %s, want 429", status, body)
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
}

func TestTwoFactorIPLimiterCoversVerification(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	_, _ = enableTwoFactor(t, s, client)

	loginClient := newJarClient(t)
	status, resp, _ := loginPassword(t, s, loginClient)
	if status != http.StatusOK || !resp.TwoFactorRequired {
		t.Fatalf("password login = %d", status)
	}
	headers := withCSRF(map[string]string{})
	for i := 0; i < 5; i++ {
		status, _, _ = doClientJSON(t, loginClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
			map[string]string{"challenge": resp.Challenge, "code": "000000"}, headers)
		if status != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, status)
		}
	}
	status, header, _ := doClientJSON(t, loginClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": "000000"}, headers)
	if status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("6th attempt = %d, Retry-After=%q; want 429 with Retry-After", status, header.Get("Retry-After"))
	}
}

func TestTwoFactorSetupBlockedDuringForcedPasswordChange(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	hash, err := auth.HashPassword("initial-password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if _, err := s.st.CreateUserWithPasswordChange(ctx, "first", hash, "admin", true); err != nil {
		t.Fatalf("CreateUserWithPasswordChange: %v", err)
	}
	client := newJarClient(t)
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login",
		map[string]string{"username": "first", "password": "initial-password"}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("login = %d, body = %s", status, body)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/setup",
		map[string]string{"currentPassword": "initial-password"}, csrf())
	if status != http.StatusForbidden || !strings.Contains(string(body), "password_change_required") {
		t.Fatalf("setup before password change = %d, body = %s; want 403 password_change_required", status, body)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/2fa", nil, nil)
	if status != http.StatusForbidden {
		t.Fatalf("status before password change = %d, want 403", status)
	}
}

func TestTwoFactorSecretChangeAllowsRecoveryCode(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	secret, recovery := enableTwoFactor(t, s, client)

	// Simulate changing TRICKLE_SECRET: old ciphertext cannot be opened, but
	// the recovery code is an independent hash and still works.
	s.srv.auth = auth.NewManager([]byte("replacement-secret-value"), auth.DefaultTTL, s.st)
	loginClient := newJarClient(t)
	status, resp, body := loginPassword(t, s, loginClient)
	if status != http.StatusOK || !resp.TwoFactorRequired {
		t.Fatalf("password login after secret change = %d, %s", status, body)
	}
	code := totpCode(t, secret, time.Now().Add(auth.TOTPPeriod))
	status, _, body = doClientJSON(t, loginClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": code}, csrf())
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "two-factor authentication is unavailable") {
		t.Fatalf("TOTP login after secret change = %d, body = %s", status, body)
	}
	status, _, body = doClientJSON(t, loginClient, http.MethodPost, s.ts.URL+"/api/auth/login/2fa",
		map[string]string{"challenge": resp.Challenge, "code": recovery[0]}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("recovery login after secret change = %d, body = %s", status, body)
	}
}

func TestTwoFactorSetupReplacesPendingSecret(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/setup",
		map[string]string{"currentPassword": testPassword}, csrf())
	if status != http.StatusOK {
		t.Fatalf("first setup = %d, body = %s", status, body)
	}
	var first twoFactorSetupResponse
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatalf("decode first setup: %v", err)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/setup",
		map[string]string{"currentPassword": testPassword}, csrf())
	if status != http.StatusOK {
		t.Fatalf("second setup = %d, body = %s", status, body)
	}
	var second twoFactorSetupResponse
	if err := json.Unmarshal(body, &second); err != nil {
		t.Fatalf("decode second setup: %v", err)
	}
	if first.Secret == second.Secret {
		t.Fatal("restarting setup did not rotate the pending secret")
	}
	// The old pending secret is no longer accepted.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/enable",
		map[string]string{"code": totpCode(t, first.Secret, time.Now())}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("enable with old pending secret = %d, want 401", status)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/2fa/enable",
		map[string]string{"code": totpCode(t, second.Secret, time.Now())}, csrf())
	if status != http.StatusOK {
		t.Fatalf("enable with new secret = %d, body = %s", status, body)
	}
}
