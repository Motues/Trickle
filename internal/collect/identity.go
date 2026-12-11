package collect

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// identity derives stable visitor (session) and visit identifiers without
// cookies.
//
// Session = HMAC(secret, website | ip | user-agent | salt). The salt rotates so
// a visitor cannot be followed indefinitely, matching Umami's default monthly
// rotation. The raw IP is never stored.
//
// Visit = HMAC(secret, session | UTC hour) when no valid cache token exists.
// While a token is present the visit is kept alive as long as the gap between
// requests stays under visitTTL (30 minutes).
type identity struct {
	secret   []byte
	rotation string
}

const visitTTL = 30 * time.Minute

func newIdentity(secret []byte, rotation string) *identity {
	return &identity{secret: secret, rotation: rotation}
}

func (id *identity) session(websiteID, ip, userAgent string, now time.Time) string {
	mac := hmac.New(sha256.New, id.secret)
	fmt.Fprintf(mac, "session|%s|%s|%s|%s", websiteID, ip, userAgent, id.salt(now))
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
