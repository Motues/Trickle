package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// CookieName is the dashboard session cookie.
const CookieName = "trickle_session"

// DefaultTTL is how long a login lasts when no TTL is configured.
const DefaultTTL = 30 * 24 * time.Hour

// MaxTTL is the longest accepted token lifetime. A caller passing a longer
// TTL is clamped to it; config validation rejects such values outright.
const MaxTTL = 90 * 24 * time.Hour

const tokenPrefix = "v1"

// Claims is the signed cookie payload. SessionID names the server-side
// auth_session row that makes the token revocable.
type Claims struct {
	UserID    string `json:"sub"`
	Username  string `json:"usr"`
	Role      string `json:"role"`
	Version   int64  `json:"ver"`
	SessionID string `json:"jti"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// SessionStore is the persistence boundary the Manager needs to mint and
// revoke server-side sessions. *store.Store implements it.
type SessionStore interface {
	CreateAuthSession(ctx context.Context, session store.AuthSession) error
	GetAuthSession(ctx context.Context, id string) (*store.AuthSession, error)
	RevokeAuthSession(ctx context.Context, id string, at int64) error
	RevokeUserAuthSessions(ctx context.Context, userID string, at int64) (int64, error)
	DeleteExpiredAuthSessions(ctx context.Context, now int64) (int64, error)
}

// Manager signs and verifies session cookies, persists their server-side
// state and hashes passwords.
type Manager struct {
	secret   []byte
	totpKey  []byte
	ttl      time.Duration
	sessions SessionStore
	now      func() time.Time
}

// NewManager builds a Manager. A zero or negative ttl falls back to
// DefaultTTL and a ttl longer than MaxTTL is clamped. The session store is
// required: a token whose auth_session row is not persisted can never
// authenticate, so refusing to build the manager is clearer than issuing
// cookies that always fail.
func NewManager(secret []byte, ttl time.Duration, sessions SessionStore) *Manager {
	if len(secret) == 0 {
		panic("auth: empty secret")
	}
	if sessions == nil {
		panic("auth: nil session store")
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > MaxTTL {
		ttl = MaxTTL
	}
	return &Manager{
		secret:   secret,
		totpKey:  deriveTOTPKey(secret),
		ttl:      ttl,
		sessions: sessions,
		now:      time.Now,
	}
}

// TTL returns the cookie lifetime.
func (m *Manager) TTL() time.Duration { return m.ttl }

// Now returns the manager's clock. Handlers evaluate persisted session
// expiry with it so token and row checks share one time source.
func (m *Manager) Now() time.Time { return m.now() }

// SetClock is for tests.
func (m *Manager) SetClock(now func() time.Time) {
	if now != nil {
		m.now = now
	}
}

// Issue creates a signed session token for user and persists the matching
// server-side session record. The returned time is the cookie expiry.
func (m *Manager) Issue(ctx context.Context, user *store.User) (string, time.Time, error) {
	if user == nil || user.ID == "" {
		return "", time.Time{}, fmt.Errorf("%w: missing user", ErrInvalidToken)
	}

	now := m.now()
	expires := now.Add(m.ttl)
	claims := Claims{
		UserID:    user.ID,
		Username:  user.Username,
		Role:      user.Role,
		Version:   PasswordVersion(user),
		SessionID: store.NewID(),
		IssuedAt:  now.Unix(),
		ExpiresAt: expires.Unix(),
	}

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: encode claims: %w", err)
	}

	// Persist before returning the token: if SQLite rejects the row the
	// caller must not hand out a cookie that can never authenticate. The row
	// and the token share IssuedAt/ExpiresAt so the cookie lifetime and the
	// server-side check cannot disagree.
	if err := m.sessions.CreateAuthSession(ctx, store.AuthSession{
		ID:        claims.SessionID,
		UserID:    user.ID,
		CreatedAt: claims.IssuedAt,
		ExpiresAt: claims.ExpiresAt,
	}); err != nil {
		return "", time.Time{}, fmt.Errorf("auth: create session: %w", err)
	}

	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signature := m.sign(encoded)

	return tokenPrefix + "." + encoded + "." + signature, expires, nil
}

// Parse validates a token and returns its claims. It checks the signature,
// shape and time bounds; server-side existence and revocation are checked by
// ValidateSession.
func (m *Manager) Parse(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != tokenPrefix {
		return nil, ErrInvalidToken
	}

	want := m.sign(parts[1])
	if !hmac.Equal([]byte(want), []byte(parts[2])) {
		return nil, ErrInvalidToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, ErrInvalidToken
	}
	if claims.UserID == "" || claims.SessionID == "" || claims.ExpiresAt == 0 {
		return nil, ErrInvalidToken
	}

	now := m.now().Unix()
	if claims.ExpiresAt <= now {
		return nil, ErrInvalidToken
	}
	if claims.IssuedAt > now+300 {
		return nil, ErrInvalidToken
	}
	if claims.ExpiresAt <= claims.IssuedAt {
		return nil, ErrInvalidToken
	}
	if claims.ExpiresAt-claims.IssuedAt > int64(MaxTTL/time.Second) {
		return nil, ErrInvalidToken
	}

	return &claims, nil
}

// ValidateSession verifies that the server-side session named by claims
// still exists, belongs to the same user, is not revoked and has not
// expired. Every failure returns ErrInvalidToken so callers cannot tell a
// missing row from a revoked one.
func (m *Manager) ValidateSession(ctx context.Context, claims *Claims) error {
	if claims == nil || claims.SessionID == "" || claims.UserID == "" {
		return ErrInvalidToken
	}
	session, err := m.sessions.GetAuthSession(ctx, claims.SessionID)
	if err != nil {
		return ErrInvalidToken
	}
	if session.UserID != claims.UserID {
		return ErrInvalidToken
	}
	if session.RevokedAt != nil {
		return ErrInvalidToken
	}
	if session.ExpiresAt <= m.now().Unix() {
		return ErrInvalidToken
	}
	return nil
}

// RevokeSession revokes the session named by sessionID. An empty id is a
// no-op so callers can pass an unparsed cookie.
func (m *Manager) RevokeSession(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	return m.sessions.RevokeAuthSession(ctx, sessionID, m.now().Unix())
}

// RevokeAllSessions revokes every active session of userID and returns how
// many sessions were revoked. The caller's own session is included.
func (m *Manager) RevokeAllSessions(ctx context.Context, userID string) (int64, error) {
	return m.sessions.RevokeUserAuthSessions(ctx, userID, m.now().Unix())
}

// PruneSessions deletes rows whose expiry has passed. It is called
// opportunistically on login and logout; there is no background job.
func (m *Manager) PruneSessions(ctx context.Context) (int64, error) {
	return m.sessions.DeleteExpiredAuthSessions(ctx, m.now().Unix())
}

func (m *Manager) sign(encodedPayload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("auth." + encodedPayload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// PasswordVersion derives a stable token version from the password hash. Any
// password change alters the hash, so cookies issued before the change stop
// validating immediately - without depending on one-second timestamp
// resolution.
func PasswordVersion(user *store.User) int64 {
	sum := sha256.Sum256([]byte(user.PasswordHash))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}
