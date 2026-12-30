package collect

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// identity derives stable visitor (session) and visit identifiers without
// cookies.
//
// Session = HMAC(secret, website | ip | user-agent | server salt), plus the
// validated client salt when EnableClientSalt is on. The server salt rotates
// so a visitor cannot be followed indefinitely, matching Umami's default
// monthly rotation. The raw IP and the raw client salt are never stored.
//
// Visit = HMAC(secret, session | UTC hour) when no valid cache token exists.
// While a token is present the visit is kept alive as long as the gap between
// requests stays under visitTTL (30 minutes).
type identity struct {
	secret   []byte
	rotation string
	// enableClientSalt mixes a validated payload.salt into the session HMAC.
	// Off by default so the legacy session input is unchanged.
	enableClientSalt bool
}

const (
	visitTTL = 30 * time.Minute
	// maxClientSaltBytes bounds the client salt after trimming. Longer salts
	// are truncated so the HMAC input stays bounded.
	maxClientSaltBytes = 64
)

func newIdentity(secret []byte, rotation string) *identity {
	return &identity{secret: secret, rotation: rotation}
}

// newIdentityWithClientSalt builds an identity that mixes the tracker's
// client salt when enableClientSalt is set.
func newIdentityWithClientSalt(secret []byte, rotation string, enableClientSalt bool) *identity {
	return &identity{secret: secret, rotation: rotation, enableClientSalt: enableClientSalt}
}

// sanitizeClientSalt trims and validates a client-supplied salt. Only ASCII
// letters, digits and the characters . _ : - are allowed. An empty or invalid
// value returns "" (the caller falls back to the legacy session input); valid
// values are truncated to maxClientSaltBytes bytes. Invalid characters are
// rejected even in the part that would be truncated away, so a salt is either
// used in full (up to the length cap) or ignored.
func sanitizeClientSalt(raw string) string {
	salt := strings.TrimSpace(raw)
	if salt == "" {
		return ""
	}
	for i := 0; i < len(salt); i++ {
		c := salt[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '.', c == '_', c == ':', c == '-':
		default:
			return ""
		}
	}
	return trunc(salt, maxClientSaltBytes)
}

func (id *identity) session(websiteID, ip, userAgent string, now time.Time) string {
	return id.sessionWithSalt(websiteID, ip, userAgent, "", now)
}

// sessionWithSalt derives the session ID. clientSalt is only used when
// enableClientSalt is on and the salt sanitizes to a non-empty value;
// otherwise the input is byte-for-byte the legacy format.
func (id *identity) sessionWithSalt(websiteID, ip, userAgent, clientSalt string, now time.Time) string {
	serverSalt := id.salt(now)
	if id.enableClientSalt {
		clientSalt = sanitizeClientSalt(clientSalt)
	} else {
		clientSalt = ""
	}

	mac := hmac.New(sha256.New, id.secret)
	if clientSalt == "" {
		// Legacy input. It must stay byte-for-byte identical when the feature is
		// off or the supplied salt is empty/invalid, so existing sessions and
		// cache tokens survive an upgrade.
		fmt.Fprintf(mac, "session|%s|%s|%s|%s", websiteID, ip, userAgent, serverSalt)
	} else {
		// Domain-separated input for client-salt sessions: a distinct prefix
		// keeps it disjoint from the legacy format, and a length prefix on every
		// field makes the boundaries unambiguous even if a field contains "|".
		// Enabling the feature therefore never collides with a legacy hash.
		fmt.Fprintf(mac, "session|client-salt-v1|%d|%s|%d|%s|%d|%s|%d|%s|%d|%s",
			len(clientSalt), clientSalt,
			len(websiteID), websiteID,
			len(ip), ip,
			len(userAgent), userAgent,
			len(serverSalt), serverSalt,
		)
	}
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func (id *identity) visit(sessionID string, now time.Time) string {
	// Bucket by the visit timeout instead of the wall-clock hour: a visit that
	// expires at 12:31 must get a different ID from the one that started at
	// 12:00, and an hour bucket would collide inside the same hour.
	bucket := now.UTC().Unix() / int64(visitTTL/time.Second)
	mac := hmac.New(sha256.New, id.secret)
	fmt.Fprintf(mac, "visit|%s|%d", sessionID, bucket)
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

// salt rotates the session identifier. "month" is the default; "none" keeps
// the same session across months (the visitor is counted once).
func (id *identity) salt(now time.Time) string {
	switch id.rotation {
	case "day":
		return now.UTC().Format("2006-01-02")
	case "none":
		return "static"
	default:
		return now.UTC().Format("2006-01")
	}
}
