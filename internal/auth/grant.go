package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ShareGrantTTL is how long a password unlock of a public share lasts. A
// grant is bound to one share link and signed with the same server secret as
// dashboard sessions, under a separate HMAC domain.
const ShareGrantTTL = time.Hour

// maxShareGrantTTL bounds the lifetime carried by any accepted grant. Issued
// grants use ShareGrantTTL; this only rejects forged or future-format tokens.
const maxShareGrantTTL = 24 * time.Hour

const shareGrantPrefix = "sg1"

// shareGrantClaims is the signed payload of a share unlock grant.
type shareGrantClaims struct {
	ShareID   string `json:"sid"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// IssueShareGrant signs a short-lived grant allowing access to one
// password-protected share link. The grant name is included so a grant for
// one link cannot be replayed against another.
func (m *Manager) IssueShareGrant(shareID string) (string, time.Time, error) {
	if m == nil {
		return "", time.Time{}, fmt.Errorf("%w: nil auth manager", ErrInvalidToken)
	}
	if shareID == "" {
		return "", time.Time{}, fmt.Errorf("%w: missing share id", ErrInvalidToken)
	}

	now := m.now()
	expires := now.Add(ShareGrantTTL)
	claims := shareGrantClaims{
		ShareID:   shareID,
		IssuedAt:  now.Unix(),
		ExpiresAt: expires.Unix(),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: encode share grant: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return shareGrantPrefix + "." + encoded + "." + m.signShareGrant(encoded), expires, nil
}

// ValidateShareGrant verifies that token is a valid, unexpired grant issued for
// shareID. Every failure returns ErrInvalidToken so callers cannot distinguish
// a wrong share, a bad signature and an expired grant.
func (m *Manager) ValidateShareGrant(token, shareID string) error {
	if m == nil || token == "" || shareID == "" {
		return ErrInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != shareGrantPrefix {
		return ErrInvalidToken
	}
	if !hmac.Equal([]byte(m.signShareGrant(parts[1])), []byte(parts[2])) {
		return ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ErrInvalidToken
	}
	var claims shareGrantClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ErrInvalidToken
	}
	if claims.ShareID == "" || claims.ShareID != shareID || claims.ExpiresAt == 0 {
		return ErrInvalidToken
	}

	now := m.now().Unix()
	if claims.ExpiresAt <= now {
		return ErrInvalidToken
	}
	if claims.IssuedAt > now+300 {
		return ErrInvalidToken
	}
	if claims.ExpiresAt <= claims.IssuedAt {
		return ErrInvalidToken
	}
	if claims.ExpiresAt-claims.IssuedAt > int64(maxShareGrantTTL/time.Second) {
		return ErrInvalidToken
	}
	return nil
}

func (m *Manager) signShareGrant(encodedPayload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("share-grant." + encodedPayload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
