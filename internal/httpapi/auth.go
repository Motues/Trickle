package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/store"
)

type userContextKey struct{}

// dummyPasswordHash normalizes login timing when the username does not exist,
// so the response time does not reveal valid usernames.
var dummyPasswordHash, _ = auth.HashPassword("trickle-dummy-account-password")

func userFrom(ctx context.Context) *store.User {
	user, _ := ctx.Value(userContextKey{}).(*store.User)
	return user
}

// currentUser resolves the session cookie and revalidates it against both the
// server-side session row and the user row. The session row makes logout and
// sign-out-everywhere effective immediately and across restarts; the user row
// version and username checks make password and username changes invalidate
// cookies that were issued before the change.
func (s *Server) currentUser(r *http.Request) (*store.User, error) {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil || cookie.Value == "" {
		return nil, auth.ErrInvalidToken
	}

	claims, err := s.auth.Parse(cookie.Value)
	if err != nil {
		return nil, err
	}
	if err := s.auth.ValidateSession(r.Context(), claims); err != nil {
		return nil, err
	}

	user, err := s.st.GetUserByID(r.Context(), claims.UserID)
	if err != nil {
		return nil, auth.ErrInvalidToken
	}
	if auth.PasswordVersion(user) != claims.Version || user.Username != claims.Username {
		return nil, auth.ErrInvalidToken
	}
	return user, nil
}

// pruneAuthSessions deletes expired session rows. Login and logout call it so
// auth_session stays bounded without a background job; a cleanup failure must
// not break the authentication operation itself, so it is only logged.
func (s *Server) pruneAuthSessions(ctx context.Context) {
	if _, err := s.auth.PruneSessions(ctx); err != nil {
		s.log.Warn("prune auth sessions", "err", err)
	}
	if _, err := s.st.DeleteExpiredAuthChallenges(ctx, s.auth.Now().Unix()); err != nil {
		s.log.Warn("prune auth challenges", "err", err)
	}
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := s.currentUser(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if user.MustChangePassword && !passwordChangeRequestAllowed(r) {
			writeErrorCode(w, http.StatusForbidden, "password_change_required", "password change required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userContextKey{}, user)))
	})
}

// passwordChangeRequestAllowed lists the only authenticated endpoints a user
// flagged for a forced password change may call (besides the public logout
// route): read their own identity, change the password, or sign out everywhere.
func passwordChangeRequestAllowed(r *http.Request) bool {
	switch r.URL.Path {
	case "/api/auth/password":
		return r.Method == http.MethodPost
	case "/api/auth/logout-all":
		return r.Method == http.MethodPost
	case "/api/auth/me":
		return r.Method == http.MethodGet
	default:
		return false
	}
}

// csrfProtection requires the dashboard client header on every state-changing
// API call and checks Origin when the browser sends one. Collection endpoints
// are exempt: they are intentionally cross-origin and public.
func (s *Server) csrfProtection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requiresCSRF(r) {
			next.ServeHTTP(w, r)
			return
		}

		if r.Header.Get("X-Trickle-Client") != "dashboard" {
			writeError(w, http.StatusForbidden, "missing client header")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(parsed.Host, r.Host) {
				writeError(w, http.StatusForbidden, "origin mismatch")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func requiresCSRF(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	switch r.URL.Path {
	case "/api/send", "/api/batch":
		return false
	}
	// Unlocking a share link is a public POST with no dashboard session to
	// forge. Only the exact unlock path is exempt; every other non-GET /api
	// route (including other public share paths) still needs the client header.
	if r.Method == http.MethodPost && isShareUnlockPath(r.URL.Path) {
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/")
}

type authStatusResponse struct {
	Authenticated bool        `json:"authenticated"`
	HasUsers      bool        `json:"hasUsers"`
	User          *store.User `json:"user,omitempty"`
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	hasUsers := true
	if n, err := s.st.CountUsers(r.Context()); err == nil {
		hasUsers = n > 0
	}

	resp := authStatusResponse{HasUsers: hasUsers}
	if user, err := s.currentUser(r); err == nil {
		resp.Authenticated = true
		resp.User = user
	}
	writeJSON(w, http.StatusOK, resp)
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	TwoFactorRequired bool   `json:"twoFactorRequired"`
	Challenge         string `json:"challenge,omitempty"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password are required")
		return
	}

	key := collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies)
	if ok, retry := s.limiter.allow(key, time.Now()); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		writeError(w, http.StatusTooManyRequests, "too many failed login attempts")
		return
	}

	user, err := s.st.GetUserByUsername(r.Context(), req.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("login: lookup user", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	valid := false
	if user != nil {
		valid = auth.VerifyPassword(user.PasswordHash, req.Password)
	} else {
		// Spend the same PBKDF2 time to avoid a username timing oracle.
		auth.VerifyPassword(dummyPasswordHash, req.Password)
	}
	if !valid {
		s.limiter.fail(key, time.Now())
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	// A verified password only proves the first factor. Accounts with TOTP
	// enabled receive a short-lived single-use challenge instead of a session;
	// the cookie is issued only after the second-factor endpoint succeeds.
	totp, err := s.st.GetUserTOTP(r.Context(), user.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("login: read two-factor state", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if totp.Enabled() {
		s.limiter.reset(key)
		token, hash, err := newChallengeToken()
		if err != nil {
			s.log.Error("login: create challenge token", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		now := time.Now()
		if err := s.st.DeleteAuthChallengesForUser(r.Context(), user.ID); err != nil {
			s.log.Error("login: clear old challenges", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if err := s.st.CreateAuthChallenge(r.Context(), store.AuthChallenge{
			ID:        hash,
			UserID:    user.ID,
			CreatedAt: now.Unix(),
			ExpiresAt: now.Add(challengeTTL).Unix(),
		}); err != nil {
			s.log.Error("login: create challenge", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		s.pruneAuthSessions(r.Context())
		writeJSON(w, http.StatusOK, loginResponse{TwoFactorRequired: true, Challenge: token})
		return
	}

	token, expires, err := s.auth.Issue(r.Context(), user)
	if err != nil {
		s.log.Error("login: issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.limiter.reset(key)
	s.pruneAuthSessions(r.Context())
	s.setSessionCookie(w, token, expires)
	w.WriteHeader(http.StatusNoContent)
}

// handleLogout revokes the session named by the cookie, when there is one and
// its token still parses, and clears the cookie. Missing, expired or tampered
// cookies are not an error: logout stays idempotent and always ends with a
// cleared cookie and 204.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.CookieName); err == nil && cookie.Value != "" {
		if claims, err := s.auth.Parse(cookie.Value); err == nil {
			if err := s.auth.RevokeSession(r.Context(), claims.SessionID); err != nil {
				s.log.Error("logout: revoke session", "err", err)
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
		}
	}
	s.pruneAuthSessions(r.Context())
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// handleLogoutAll revokes every active session of the signed-in account,
// including the one that made this request, and clears the cookie. It runs
// behind requireAuth, so a missing or already revoked session gets 401 before
// reaching the handler.
func (s *Server) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if _, err := s.auth.RevokeAllSessions(r.Context(), user.ID); err != nil {
		s.log.Error("logout all: revoke sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.pruneAuthSessions(r.Context())
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !auth.VerifyPassword(user.PasswordHash, req.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}

	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, "new password must be at least 8 characters")
		return
	}
	if err := s.st.UpdateUserPassword(r.Context(), user.ID, hash); err != nil {
		s.log.Error("change password", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// The new hash makes every old cookie stale through the token version, and
	// revoking the rows as well keeps the server-side state in sync: every other
	// browser is signed out immediately, including sessions whose token is
	// replayed from a copy. Issue a fresh session for this browser only.
	if _, err := s.auth.RevokeAllSessions(r.Context(), user.ID); err != nil {
		s.log.Error("change password: revoke sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	updated, err := s.st.GetUserByID(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	token, expires, err := s.auth.Issue(r.Context(), updated)
	if err != nil {
		s.log.Error("change password: issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.setSessionCookie(w, token, expires)
	w.WriteHeader(http.StatusNoContent)
}

type updateUsernameRequest struct {
	Username string `json:"username"`
}

// maxUsernameBytes mirrors the limit enforced by store.CreateUser.
const maxUsernameBytes = 255

// handleUpdateUsername renames the signed-in account. A rename changes the
// session token, because the token embeds the username: every old session is
// revoked and the response carries a fresh cookie so this browser stays signed
// in while every other session is invalidated.
func (s *Server) handleUpdateUsername(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req updateUsernameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	username := strings.TrimSpace(req.Username)
	if username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}
	if len(username) > maxUsernameBytes {
		writeError(w, http.StatusBadRequest, "username is too long")
		return
	}
	if username == user.Username {
		writeJSON(w, http.StatusOK, user)
		return
	}

	if err := s.st.UpdateUsername(r.Context(), user.ID, username); err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeError(w, http.StatusConflict, "username already taken")
		case errors.Is(err, store.ErrInvalid):
			writeError(w, http.StatusBadRequest, "invalid username")
		default:
			s.log.Error("update username", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
		}
		return
	}

	// The username claim already invalidates old tokens; revoke the rows too so
	// the server-side state matches. The fresh session below is the only one
	// left for this account.
	if _, err := s.auth.RevokeAllSessions(r.Context(), user.ID); err != nil {
		s.log.Error("update username: revoke sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	updated, err := s.st.GetUserByID(r.Context(), user.ID)
	if err != nil {
		s.log.Error("update username: reload user", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	token, expires, err := s.auth.Issue(r.Context(), updated)
	if err != nil {
		s.log.Error("update username: issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.setSessionCookie(w, token, expires)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	})
}
