package collect

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

// cacheTokenTTL bounds how long a cache token is accepted. The tracker keeps
// it in memory only, so a day is generous; rejecting older tokens protects
// against replay after a long sleep.
const cacheTokenTTL = 24 * time.Hour

const cacheTokenPrefix = "v1."

// cachePayload is what we hand back to the tracker in the "cache" field. The
// tracker treats it as opaque and echoes it in x-umami-cache.
type cachePayload struct {
	Website   string `json:"w"`
	SessionID string `json:"s"`
	VisitID   string `json:"v"`
	IssuedAt  int64  `json:"i"`
}

type signer struct {
	secret []byte
}

func newSigner(secret []byte) *signer {
	return &signer{secret: secret}
}

// sign returns "v1.<payload>.<mac>", both base64url without padding.
func (s *signer) sign(p cachePayload) string {
	body, err := json.Marshal(p)
	if err != nil {
		// cachePayload only contains strings and int64, so this cannot fail.
		panic("collect: marshal cache payload: " + err.Error())
	}
	encoded := base64.RawURLEncoding.EncodeToString(body)
	return cacheTokenPrefix + encoded + "." + base64.RawURLEncoding.EncodeToString(s.mac(encoded))
}

// parse verifies and decodes a token. Any malformed or tampered token is
// reported as invalid and simply ignored by the caller (a fresh visit starts).
func (s *signer) parse(token string) (cachePayload, bool) {
	if token == "" || len(token) > 1024 || !strings.HasPrefix(token, cacheTokenPrefix) {
		return cachePayload{}, false
	}

	rest := strings.TrimPrefix(token, cacheTokenPrefix)
	encoded, macPart, ok := strings.Cut(rest, ".")
	if !ok || encoded == "" || macPart == "" {
		return cachePayload{}, false
	}

	want, err := base64.RawURLEncoding.DecodeString(macPart)
	if err != nil || !hmac.Equal(want, s.mac(encoded)) {
		return cachePayload{}, false
	}

	body, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return cachePayload{}, false
	}

	var p cachePayload
	if err := json.Unmarshal(body, &p); err != nil {
		return cachePayload{}, false
	}
	if p.Website == "" || p.SessionID == "" || p.VisitID == "" || p.IssuedAt == 0 {
		return cachePayload{}, false
	}

	issued := time.Unix(p.IssuedAt, 0)
	if time.Since(issued) > cacheTokenTTL || time.Until(issued) > 5*time.Minute {
		return cachePayload{}, false
	}
	return p, true
}

func (s *signer) mac(encoded string) []byte {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(encoded))
	return mac.Sum(nil)
}
