package collect

import (
	"net/url"
	"strings"
)

// Query string retention modes, configured by TRICKLE_QUERY_PARAMS.
const (
	// QueryParamsAll stores the original query string unchanged.
	QueryParamsAll = "all"
	// QueryParamsRedact replaces the values of common sensitive parameters
	// with redactedValue while keeping keys, UTM parameters and order.
	QueryParamsRedact = "redact"
	// QueryParamsStrip drops the query string entirely.
	QueryParamsStrip = "strip"
)

// redactedValue replaces sensitive query parameter values in redact mode.
const redactedValue = "redacted"

// queryPolicy is the normalised form of Options.QueryParams and
// Options.QueryParamAllowlist.
type queryPolicy struct {
	mode      string
	allowlist map[string]struct{}
}

func newQueryPolicy(mode string, allowlist []string) queryPolicy {
	p := queryPolicy{mode: QueryParamsAll}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case QueryParamsRedact:
		p.mode = QueryParamsRedact
	case QueryParamsStrip:
		p.mode = QueryParamsStrip
	}
	for _, name := range allowlist {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if p.allowlist == nil {
			p.allowlist = make(map[string]struct{}, len(allowlist))
		}
		p.allowlist[name] = struct{}{}
	}
	return p
}

// apply returns the query string that may be persisted for an event.
//
// all without an allowlist returns the input verbatim so upgrades keep the
// historical format, including malformed escapes. redact and allowlist modes
// parse each &-separated pair tolerantly: malformed percent-escapes are
// treated as literal text, empty segments are ignored, duplicate keys keep
// their order, and kept pairs are re-encoded canonically.
func (p queryPolicy) apply(raw string) string {
	if raw == "" || p.mode == QueryParamsStrip {
		return ""
	}
	if p.mode == QueryParamsAll && len(p.allowlist) == 0 {
		return raw
	}

	var b strings.Builder
	for _, segment := range strings.Split(raw, "&") {
		if segment == "" {
			continue
		}
		rawKey, rawValue, hasValue := strings.Cut(segment, "=")
		key, ok := queryUnescape(rawKey)
		if !ok {
			key = rawKey
		}
		if len(p.allowlist) > 0 {
			if _, allowed := p.allowlist[strings.ToLower(key)]; !allowed {
				continue
			}
		}
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		if p.mode == QueryParamsRedact && isSensitiveQueryParam(key) {
			b.WriteString(url.QueryEscape(key))
			b.WriteByte('=')
			b.WriteString(redactedValue)
			continue
		}
		b.WriteString(url.QueryEscape(key))
		if hasValue {
			value, ok := queryUnescape(rawValue)
			if !ok {
				value = rawValue
			}
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(value))
		}
	}
	return b.String()
}

func queryUnescape(raw string) (string, bool) {
	value, err := url.QueryUnescape(raw)
	if err != nil {
		return raw, false
	}
	return value, true
}

var queryParamNameReplacer = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")

// isSensitiveQueryParam matches common credential, token, session and
// signature parameter names case-insensitively. Separators are ignored so
// access_token, access-token and accessToken compare alike, and PHP-style
// array suffixes such as token[] are matched by their base name.
//
// utm_* parameters are always exempt: they are the attribution fields the
// dashboard relies on and are not credentials.
func isSensitiveQueryParam(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" || strings.HasPrefix(lower, "utm_") {
		return false
	}
	name := normalizeQueryParamName(lower)
	if name == "" {
		return false
	}

	switch name {
	case "code", "authcode", "oauthcode", "authorizationcode",
		"verificationcode", "verifycode", "resetcode", "recoverycode",
		"confirmcode", "confirmationcode", "activationcode",
		"securitycode", "mfacode", "twofactorcode", "onetimecode",
		"accesscode", "invitecode", "invitationcode", "devicecode",
		"pass", "pwd",
		"auth", "authorization", "authenticate", "authentication",
		"authn", "authz",
		"session", "sid", "connectsid",
		"csrf", "xsrf", "jwt", "bearer", "assertion",
		"otp", "totp", "hotp", "mfa", "pin",
		"credential", "credentials", "hmac", "digest", "sign",
		"nonce", "codeverifier":
		return true
	}
	for _, suffix := range []string{
		"token", "tokens",
		"password", "passwd", "passphrase", "passcode",
		"secret",
		"signature", "sig",
		"key",
		"sessionid", "sessid",
		"nonce",
	} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func normalizeQueryParamName(key string) string {
	if i := strings.IndexByte(key, '['); i >= 0 {
		key = key[:i]
	}
	return queryParamNameReplacer.Replace(key)
}
