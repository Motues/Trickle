package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
)

// Read-only API tokens look like trickle_ro_<43 base64url chars> (32 random
// bytes). The fixed prefix makes leaked tokens recognisable in logs and secret
// scanners; the display prefix shown in the dashboard adds the first six random
// characters so an operator can tell tokens apart. Only the SHA-256 digest is
// stored, so the stored row can never be turned back into the plaintext token.
const (
	readTokenPrefix       = "trickle_ro_"
	readTokenRandomBytes  = 32
	readTokenDisplayChars = 6
)

// errInvalidAPIToken collapses malformed, unknown, revoked and expired tokens
// into one sentinel so callers answer 401 without revealing which check failed.
var errInvalidAPIToken = errors.New("httpapi: invalid api token")

// generateReadToken mints a new read-only token and its storage material. The
// caller returns plaintext once and hands hash/prefix to the store.
func generateReadToken() (plaintext, prefix, hash string, err error) {
	var raw [readTokenRandomBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", "", fmt.Errorf("httpapi: generate api token: %w", err)
	}
	plaintext = readTokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:])
	prefix = plaintext[:len(readTokenPrefix)+readTokenDisplayChars]
	return plaintext, prefix, hashReadToken(plaintext), nil
}

// hashReadToken returns the SHA-256 hex digest persisted for a token.
func hashReadToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// validReadTokenFormat rejects obviously malformed bearer values before any
// database lookup. It accepts only tokens this server could have generated.
func validReadTokenFormat(token string) bool {
	if !strings.HasPrefix(token, readTokenPrefix) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, readTokenPrefix))
	return err == nil && len(raw) == readTokenRandomBytes
}

// bearerToken extracts the credential from an Authorization: Bearer header.
// Other schemes and malformed headers return the empty string.
func bearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return ""
	}
	fields := strings.Fields(header)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return ""
	}
	return fields[1]
}

// tokenFromBadgeRequest accepts the token either as Authorization: Bearer or,
// for status badges embedded in README files, as the token query parameter.
// The header wins when both are present so an explicit credential is never
// silently ignored.
func tokenFromBadgeRequest(r *http.Request) string {
	if raw := bearerToken(r); raw != "" {
		return raw
	}
	return r.URL.Query().Get("token")
}

// authenticateAPIToken resolves a plaintext token to an active stored row.
// The digest comparison is constant time, and revoked or expired tokens are
// rejected exactly like unknown ones. Unexpected store failures are returned
// separately so callers can log them without exposing details to the client.
func (s *Server) authenticateAPIToken(ctx context.Context, raw string) (*store.APIToken, error) {
	if raw == "" || !validReadTokenFormat(raw) {
		return nil, errInvalidAPIToken
	}
	computed := hashReadToken(raw)
	record, err := s.st.GetAPITokenByHash(ctx, computed)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errInvalidAPIToken
		}
		return nil, fmt.Errorf("auth api token: %w", err)
	}
	// Belt and braces: the lookup keyed on the digest already matched, but
	// comparing explicitly in constant time keeps the verification property
	// true even if the lookup query changes later.
	if subtle.ConstantTimeCompare([]byte(record.TokenHash), []byte(computed)) != 1 {
		return nil, errInvalidAPIToken
	}
	if record.RevokedAt != nil {
		return nil, errInvalidAPIToken
	}
	now := s.now().Unix()
	if record.ExpiresAt != nil && *record.ExpiresAt <= now {
		return nil, errInvalidAPIToken
	}
	return record, nil
}

// writeTokenAuthError maps authenticateAPIToken failures to HTTP responses.
func (s *Server) writeTokenAuthError(w http.ResponseWriter, err error) {
	if errors.Is(err, errInvalidAPIToken) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.log.Error("api token authentication failed", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// now uses the analytics service clock so token expiry, badge periods and the
// overview all agree on "now" (and tests can inject a fixed clock).
func (s *Server) now() time.Time {
	if s.analytics != nil {
		return s.analytics.Now()
	}
	return time.Now()
}

type readTokenContextKey struct{}

func readTokenFrom(ctx context.Context) *store.APIToken {
	token, _ := ctx.Value(readTokenContextKey{}).(*store.APIToken)
	return token
}

// tokenAllowsWebsite reports whether a token may read websiteID. The empty
// scope covers every live website.
func tokenAllowsWebsite(token *store.APIToken, websiteID string) bool {
	if token == nil {
		return false
	}
	return token.WebsiteID == "" || token.WebsiteID == websiteID
}

// apiTokenUsageInterval bounds how often last_used_at is written for a busy
// token. Every read authenticates against SQLite (so revocation and expiry are
// immediate), but turning each request into an UPDATE would put the read-only
// token path behind the single writer; one write per token per minute is
// accurate enough for the dashboard and keeps that path read-dominated.
const apiTokenUsageInterval = time.Minute

const apiTokenUsageMaxEntries = 4096

// usageTracker throttles last_used_at writes in memory. It is intentionally
// per-process: Trickle supports one instance per database, and losing at most a
// minute of usage timestamps on restart is harmless.
type usageTracker struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func newUsageTracker() *usageTracker {
	return &usageTracker{last: make(map[string]time.Time)}
}

// allow reports whether a write for id is due now and records it.
func (u *usageTracker) allow(id string, now time.Time) bool {
	if u == nil {
		return true
	}
	u.mu.Lock()
	defer u.mu.Unlock()

	if last, ok := u.last[id]; ok && now.Sub(last) < apiTokenUsageInterval {
		return false
	}
	if len(u.last) >= apiTokenUsageMaxEntries {
		cutoff := now.Add(-10 * apiTokenUsageInterval)
		for key, at := range u.last {
			if at.Before(cutoff) {
				delete(u.last, key)
			}
		}
		// Still full: drop arbitrary entries. Missing a usage update is
		// preferable to growing unboundedly; unknown IDs are not retained.
		for key := range u.last {
			if len(u.last) < apiTokenUsageMaxEntries {
				break
			}
			if key == id {
				continue
			}
			delete(u.last, key)
		}
	}
	u.last[id] = now
	return true
}

// noteAPITokenUsage records successful use, throttled to one write per minute.
// Failures are logged and never fail the request that authenticated.
func (s *Server) noteAPITokenUsage(ctx context.Context, token *store.APIToken) {
	if token == nil {
		return
	}
	now := s.now()
	if s.tokenUsage != nil && !s.tokenUsage.allow(token.ID, now) {
		return
	}
	if err := s.st.TouchAPITokenLastUsed(ctx, token.ID, now.Unix()); err != nil {
		if s.log != nil {
			s.log.Warn("api token last_used update failed", "tokenId", token.ID, "err", err)
		}
	}
}

// requireReadAuth protects the read-only dashboard endpoints. A valid admin
// session cookie keeps working exactly as before; otherwise a read-only bearer
// token is accepted. Tokens are limited to GET/HEAD, to the endpoints this
// middleware is mounted on, and to their configured website scope. Everything
// else (auth, settings, token management and all writes) stays behind
// requireAuth and therefore rejects bearer-only requests with 401.
func (s *Server) requireReadAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		if user, err := s.currentUser(r); err == nil {
			if user.MustChangePassword {
				writeErrorCode(w, http.StatusForbidden, "password_change_required", "password change required")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userContextKey{}, user)))
			return
		}

		raw := bearerToken(r)
		if raw == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		token, err := s.authenticateAPIToken(r.Context(), raw)
		if err != nil {
			s.writeTokenAuthError(w, err)
			return
		}

		// Out-of-scope websites answer exactly like missing ones so a scoped
		// token cannot probe which other website IDs exist.
		if token.WebsiteID != "" {
			if websiteID := chi.URLParam(r, "websiteID"); websiteID != "" && websiteID != token.WebsiteID {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
		}

		s.noteAPITokenUsage(r.Context(), token)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), readTokenContextKey{}, token)))
	})
}
