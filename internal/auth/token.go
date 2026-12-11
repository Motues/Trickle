package auth

import (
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

// DefaultTTL is how long a login lasts.
const DefaultTTL = 30 * 24 * time.Hour

// maxTokenLifetime bounds a token even if a caller passes a longer TTL.
const maxTokenLifetime = 90 * 24 * time.Hour

const tokenPrefix = "v1"

// Claims is the signed cookie payload.
type Claims struct {
	UserID    string `json:"sub"`
	Username  string `json:"usr"`
	Role      string `json:"role"`
	Version   int64  `json:"ver"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// Manager signs and verifies session cookies and hashes passwords.
type Manager struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewManager builds a Manager. A zero or negative ttl falls back to DefaultTTL.
func NewManager(secret []byte, ttl time.Duration) *Manager {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > maxTokenLifetime {
		ttl = maxTokenLifetime
	}
	if len(secret) == 0 {
		panic("auth: empty secret")
	}
	return &Manager{secret: secret, ttl: ttl, now: time.Now}
}

// TTL returns the cookie lifetime.
func (m *Manager) TTL() time.Duration { return m.ttl }

// SetClock is for tests.
func (m *Manager) SetClock(now func() time.Time) {
	if now != nil {
		m.now = now
	}
}

// Issue creates a signed session token for user. The returned time is the
// cookie expiry.
func (m *Manager) Issue(user *store.User) (string, time.Time, error) {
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
		IssuedAt:  now.Unix(),
		ExpiresAt: expires.Unix(),
	}

	payload, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: encode claims: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signature := m.sign(encoded)

	return tokenPrefix + "." + encoded + "." + signature, expires, nil
}

// Parse validates a token and returns its claims.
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
	if claims.UserID == "" || claims.ExpiresAt == 0 {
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
	if claims.ExpiresAt-claims.IssuedAt > int64(maxTokenLifetime/time.Second) {
		return nil, ErrInvalidToken
	}

	return &claims, nil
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
