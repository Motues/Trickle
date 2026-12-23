package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/store"
)

func sessionCookie(t *testing.T, client *http.Client, base string) *http.Cookie {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	for _, cookie := range client.Jar.Cookies(u) {
		if cookie.Name == auth.CookieName {
			return cookie
		}
	}
	t.Fatal("session cookie is missing from the cookie jar")
	return nil
}

func cookieHeader(token string) map[string]string {
	return map[string]string{"Cookie": auth.CookieName + "=" + token}
}

func withCSRF(headers map[string]string) map[string]string {
	for k, v := range csrf() {
		headers[k] = v
	}
	return headers
}

func TestLogoutRevokesSessionAndOldCookie(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	cookie := sessionCookie(t, client, s.ts.URL)
	claims, err := s.auth.Parse(cookie.Value)
	if err != nil {
		t.Fatalf("Parse login cookie: %v", err)
	}

	status, header, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/logout", nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("logout = %d, body = %s", status, body)
	}
	if got := header.Get("Set-Cookie"); !strings.Contains(got, auth.CookieName+"=") {
		t.Fatalf("logout did not clear the cookie: %q", got)
	}

	// Replay the cookie captured before logout: it is still signed the same
	// way, so only the server-side revocation can reject it.
	old := cookieHeader(cookie.Value)
	for _, path := range []string{"/api/auth/me", "/api/websites"} {
		status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+path, nil, old)
		if status != http.StatusUnauthorized {
			t.Errorf("GET %s with logged-out cookie = %d, want 401", path, status)
		}
	}

	status, _, body = doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil, old)
	if status != http.StatusOK {
		t.Fatalf("auth status with logged-out cookie = %d, body = %s", status, body)
	}
	var authStatus authStatusResponse
	if err := json.Unmarshal(body, &authStatus); err != nil {
		t.Fatalf("decode auth status: %v", err)
	}
	if authStatus.Authenticated || authStatus.User != nil {
		t.Fatalf("auth status still authenticated after logout: %+v", authStatus)
	}

	// The row stays in SQLite with revoked_at set, which is what makes the
	// decision survive a restart.
	session, err := s.st.GetAuthSession(context.Background(), claims.SessionID)
	if err != nil {
		t.Fatalf("GetAuthSession: %v", err)
	}
	if session.RevokedAt == nil {
		t.Fatal("logout did not persist revoked_at")
	}
}

func TestMustChangePasswordFlow(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	hash, err := auth.HashPassword("initial-password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if _, err := s.st.CreateUserWithPasswordChange(ctx, "first", hash, "admin", true); err != nil {
		t.Fatalf("CreateUserWithPasswordChange: %v", err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{Jar: jar}
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login",
		map[string]string{"username": "first", "password": "initial-password"}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("login = %d, body = %s", status, body)
	}

	// Auth status exposes the flag so the dashboard can force the change form.
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/status", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("auth status = %d, body = %s", status, body)
	}
	var authStatus authStatusResponse
	if err := json.Unmarshal(body, &authStatus); err != nil {
		t.Fatalf("decode auth status: %v", err)
	}
	if !authStatus.Authenticated || authStatus.User == nil || !authStatus.User.MustChangePassword {
		t.Fatalf("auth status = %+v, want authenticated must-change user", authStatus)
	}

	for _, path := range []string{"/api/websites", "/api/tokens", "/api/settings/geoip", "/api/websites/" + s.site.ID + "/stats"} {
		status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
		if status != http.StatusForbidden || !strings.Contains(string(body), "password_change_required") {
			t.Fatalf("GET %s before password change = %d, body = %s; want 403 password_change_required", path, status, body)
		}
	}

	// Reading own identity is still allowed so the forced form can render.
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"mustChangePassword":true`) {
		t.Fatalf("GET /api/auth/me before change = %d, body = %s", status, body)
	}

	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/password",
		map[string]string{"currentPassword": "initial-password", "newPassword": "new-password-123"}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("change password = %d, body = %s", status, body)
	}

	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/status", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("auth status after change = %d, body = %s", status, body)
	}
	authStatus = authStatusResponse{}
	if err := json.Unmarshal(body, &authStatus); err != nil {
		t.Fatalf("decode auth status: %v", err)
	}
	if authStatus.User == nil || authStatus.User.MustChangePassword {
		t.Fatalf("auth status after change = %+v, want flag cleared", authStatus)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/websites after password change = %d, body = %s", status, body)
	}

	// The old password no longer signs in.
	oldClient := &http.Client{Jar: jar}
	status, _, _ = doClientJSON(t, oldClient, http.MethodPost, s.ts.URL+"/api/auth/login",
		map[string]string{"username": "first", "password": "initial-password"}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("login with old password = %d, want 401", status)
	}
}

func TestLogoutWithoutValidCookie(t *testing.T) {
	s := newTestServer(t)

	for name, headers := range map[string]map[string]string{
		"no cookie":       csrf(),
		"malformed token": withCSRF(cookieHeader("not-a-token")),
		"empty cookie":    withCSRF(cookieHeader("")),
	} {
		status, header, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/logout", nil, headers)
		if status != http.StatusNoContent {
			t.Fatalf("%s: logout = %d, body = %s", name, status, body)
		}
		if got := header.Get("Set-Cookie"); !strings.Contains(got, auth.CookieName+"=") {
			t.Fatalf("%s: logout did not clear the cookie: %q", name, got)
		}
	}
}

func TestLogoutAllRevokesEverySession(t *testing.T) {
	s := newTestServer(t)
	first := s.login(t)
	second := s.login(t)
	third := s.login(t)
	clients := []*http.Client{first, second, third}

	cookies := make([]*http.Cookie, len(clients))
	claims := make([]*auth.Claims, len(clients))
	for i, client := range clients {
		cookies[i] = sessionCookie(t, client, s.ts.URL)
		parsed, err := s.auth.Parse(cookies[i].Value)
		if err != nil {
			t.Fatalf("Parse session %d: %v", i, err)
		}
		claims[i] = parsed
	}

	// Signing out everywhere requires a valid session.
	status, _, _ := doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/logout-all", nil, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("logout-all without a session = %d, want 401", status)
	}

	status, header, body := doClientJSON(t, first, http.MethodPost, s.ts.URL+"/api/auth/logout-all", nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("logout-all = %d, body = %s", status, body)
	}
	if got := header.Get("Set-Cookie"); !strings.Contains(got, auth.CookieName+"=") {
		t.Fatalf("logout-all did not clear the cookie: %q", got)
	}

	for i := range clients {
		// The client that asked for logout-all also loses its old cookie, and
		// the other browsers keep sending theirs until they notice the 401.
		for _, path := range []string{"/api/auth/me", "/api/websites"} {
			status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+path, nil, cookieHeader(cookies[i].Value))
			if status != http.StatusUnauthorized {
				t.Errorf("session %d GET %s after logout-all = %d, want 401", i, path, status)
			}
		}
		if i > 0 {
			status, _, _ := doClientJSON(t, clients[i], http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
			if status != http.StatusUnauthorized {
				t.Errorf("client %d still authenticated after logout-all = %d, want 401", i, status)
			}
		}

		session, err := s.st.GetAuthSession(context.Background(), claims[i].SessionID)
		if err != nil {
			t.Fatalf("GetAuthSession %d: %v", i, err)
		}
		if session.RevokedAt == nil {
			t.Errorf("session %d was not revoked", i)
		}
	}

	// Signing in again after a logout-all creates a fresh usable session.
	fresh := s.login(t)
	status, _, _ = doClientJSON(t, fresh, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("fresh login after logout-all = %d, want 200", status)
	}
}

// TestSessionRevocationSurvivesRestart closes and reopens the SQLite file and
// builds a new Manager to prove that authentication checks the database row
// rather than trusting the signed cookie alone, and that a revocation made
// before the restart still applies afterwards.
func TestSessionRevocationSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "restart.db")
	secret := []byte("restart-test-secret")

	st, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	user, err := st.CreateUser(ctx, "admin", hash, "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	mgr := auth.NewManager(secret, auth.DefaultTTL, st)
	srv := &Server{cfg: config.Config{DBPath: dbPath}, st: st, auth: mgr, log: quietLogger()}
	token, _, err := mgr.Issue(ctx, user)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	request := func() *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		return req
	}
	if got, err := srv.currentUser(request()); err != nil || got.ID != user.ID {
		t.Fatalf("currentUser before restart = %v, %v", got, err)
	}

	// Restart #1: a fresh Store and Manager on the same file accept the
	// still-active session.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	mgr2 := auth.NewManager(secret, auth.DefaultTTL, st2)
	srv2 := &Server{cfg: config.Config{DBPath: dbPath}, st: st2, auth: mgr2, log: quietLogger()}
	if got, err := srv2.currentUser(request()); err != nil || got.ID != user.ID {
		t.Fatalf("currentUser after first restart = %v, %v", got, err)
	}

	// Log out through the handler, then build another Manager on the same
	// store: the token is now revoked regardless of the signing secret.
	rec := httptest.NewRecorder()
	srv2.handleLogout(rec, request())
	if rec.Code != http.StatusNoContent {
		t.Fatalf("handleLogout = %d, want 204", rec.Code)
	}
	mgr2b := auth.NewManager(secret, auth.DefaultTTL, st2)
	srv2b := &Server{cfg: config.Config{DBPath: dbPath}, st: st2, auth: mgr2b, log: quietLogger()}
	if _, err := srv2b.currentUser(request()); err == nil {
		t.Fatal("revoked token accepted by a new Manager on the same store")
	}

	// Restart #2: the revoked_at row is still in SQLite, so the new process
	// keeps rejecting the old cookie.
	if err := st2.Close(); err != nil {
		t.Fatalf("Close second: %v", err)
	}
	st3, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("reopen second: %v", err)
	}
	t.Cleanup(func() { _ = st3.Close() })
	mgr3 := auth.NewManager(secret, auth.DefaultTTL, st3)
	srv3 := &Server{cfg: config.Config{DBPath: dbPath}, st: st3, auth: mgr3, log: quietLogger()}
	if _, err := srv3.currentUser(request()); err == nil {
		t.Fatal("revoked token accepted after restart")
	}

	// The account can still sign in again on the restarted process.
	fresh, _, err := mgr3.Issue(ctx, user)
	if err != nil {
		t.Fatalf("Issue after restart: %v", err)
	}
	freshReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	freshReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: fresh})
	if got, err := srv3.currentUser(freshReq); err != nil || got.ID != user.ID {
		t.Fatalf("currentUser with fresh session after restart = %v, %v", got, err)
	}
}

func TestPasswordChangeRevokesStoredSessions(t *testing.T) {
	s := newTestServer(t)
	first := s.login(t)
	second := s.login(t)
	third := s.login(t)

	oldCookies := []*http.Cookie{
		sessionCookie(t, first, s.ts.URL),
		sessionCookie(t, second, s.ts.URL),
		sessionCookie(t, third, s.ts.URL),
	}
	oldClaims := make([]*auth.Claims, len(oldCookies))
	for i, cookie := range oldCookies {
		parsed, err := s.auth.Parse(cookie.Value)
		if err != nil {
			t.Fatalf("Parse old cookie %d: %v", i, err)
		}
		oldClaims[i] = parsed
	}

	status, _, body := doClientJSON(t, first, http.MethodPost, s.ts.URL+"/api/auth/password", map[string]string{
		"currentPassword": testPassword, "newPassword": "another-password",
	}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("change password = %d, body = %s", status, body)
	}

	// Every cookie from before the change is dead, including the caller's.
	for i, cookie := range oldCookies {
		status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/me", nil, cookieHeader(cookie.Value))
		if status != http.StatusUnauthorized {
			t.Errorf("old cookie %d after password change = %d, want 401", i, status)
		}
		session, err := s.st.GetAuthSession(context.Background(), oldClaims[i].SessionID)
		if err != nil {
			t.Fatalf("GetAuthSession old %d: %v", i, err)
		}
		if session.RevokedAt == nil {
			t.Errorf("old session %d was not revoked", i)
		}
	}
	for name, client := range map[string]*http.Client{"second": second, "third": third} {
		status, _, _ := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
		if status != http.StatusUnauthorized {
			t.Errorf("%s browser after password change = %d, want 401", name, status)
		}
	}

	// The browser that changed the password received a fresh cookie backed by
	// a brand-new session row.
	status, _, body = doClientJSON(t, first, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("current browser after password change = %d, body = %s", status, body)
	}
	newCookie := sessionCookie(t, first, s.ts.URL)
	newClaims, err := s.auth.Parse(newCookie.Value)
	if err != nil {
		t.Fatalf("Parse new cookie: %v", err)
	}
	if newClaims.SessionID == oldClaims[0].SessionID {
		t.Fatal("password change reused the old session id")
	}
	newSession, err := s.st.GetAuthSession(context.Background(), newClaims.SessionID)
	if err != nil {
		t.Fatalf("new session was not persisted: %v", err)
	}
	if newSession.RevokedAt != nil || newSession.UserID != oldClaims[0].UserID {
		t.Fatalf("new session = %+v", newSession)
	}
}

func TestUsernameChangeRevokesStoredSessions(t *testing.T) {
	s := newTestServer(t)
	first := s.login(t)
	second := s.login(t)
	oldFirst := sessionCookie(t, first, s.ts.URL)
	oldSecond := sessionCookie(t, second, s.ts.URL)
	firstClaims, err := s.auth.Parse(oldFirst.Value)
	if err != nil {
		t.Fatalf("Parse first: %v", err)
	}
	secondClaims, err := s.auth.Parse(oldSecond.Value)
	if err != nil {
		t.Fatalf("Parse second: %v", err)
	}

	status, _, body := doClientJSON(t, first, http.MethodPatch, s.ts.URL+"/api/auth/me", map[string]string{
		"username": "renamed",
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("rename = %d, body = %s", status, body)
	}

	for i, cookie := range []*http.Cookie{oldFirst, oldSecond} {
		status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/me", nil, cookieHeader(cookie.Value))
		if status != http.StatusUnauthorized {
			t.Errorf("old cookie %d after rename = %d, want 401", i, status)
		}
	}
	for name, claims := range map[string]*auth.Claims{"first": firstClaims, "second": secondClaims} {
		session, err := s.st.GetAuthSession(context.Background(), claims.SessionID)
		if err != nil {
			t.Fatalf("GetAuthSession %s: %v", name, err)
		}
		if session.RevokedAt == nil {
			t.Errorf("%s session was not revoked by rename", name)
		}
	}

	status, _, body = doClientJSON(t, first, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("renaming browser = %d, body = %s", status, body)
	}
	newCookie := sessionCookie(t, first, s.ts.URL)
	newClaims, err := s.auth.Parse(newCookie.Value)
	if err != nil {
		t.Fatalf("Parse new cookie: %v", err)
	}
	if newClaims.SessionID == firstClaims.SessionID {
		t.Fatal("rename reused the old session id")
	}
	newSession, err := s.st.GetAuthSession(context.Background(), newClaims.SessionID)
	if err != nil {
		t.Fatalf("new session after rename was not persisted: %v", err)
	}
	if newSession.RevokedAt != nil {
		t.Fatalf("new session after rename is revoked: %+v", newSession)
	}
}

func TestLoginPrunesExpiredSessions(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	user, err := s.st.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	now := time.Now().Unix()
	if err := s.st.CreateAuthSession(ctx, store.AuthSession{
		ID: "login-cleanup-expired", UserID: user.ID, CreatedAt: now - 7200, ExpiresAt: now - 60,
	}); err != nil {
		t.Fatalf("CreateAuthSession expired: %v", err)
	}
	if err := s.st.CreateAuthSession(ctx, store.AuthSession{
		ID: "login-cleanup-revoked", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600,
	}); err != nil {
		t.Fatalf("CreateAuthSession revoked: %v", err)
	}
	if err := s.st.RevokeAuthSession(ctx, "login-cleanup-revoked", now); err != nil {
		t.Fatalf("RevokeAuthSession: %v", err)
	}

	s.login(t)

	if _, err := s.st.GetAuthSession(ctx, "login-cleanup-expired"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session after login = %v, want ErrNotFound", err)
	}
	// Revoked rows are retained until their original expiry.
	if _, err := s.st.GetAuthSession(ctx, "login-cleanup-revoked"); err != nil {
		t.Fatalf("revoked session was deleted before expiry: %v", err)
	}
}
