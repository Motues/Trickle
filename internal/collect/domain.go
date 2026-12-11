package collect

import (
	"net"
	"net/url"
	"strings"
)

// NormalizeHost turns a user-entered hostname into the canonical form used for
// matching. Website domains are free text, so a value may arrive as
// "https://www.example.com/path", "example.com:8080" or "Example.COM." while
// the tracker reports the bare location hostname.
//
// A leading "www." is dropped so example.com and www.example.com match the
// same site. Subdomains are otherwise kept: blog.example.com only matches a
// pattern that names it (exactly, or through a wildcard).
func NormalizeHost(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return ""
	}

	switch {
	case strings.Contains(host, "://"):
		if parsed, err := url.Parse(host); err == nil && parsed.Hostname() != "" {
			host = parsed.Hostname()
		}
	case strings.ContainsAny(host, "/?#"):
		// A bare "example.com/path" is not a URL, but parsing it as a
		// protocol-relative reference extracts the hostname cleanly.
		if parsed, err := url.Parse("//" + host); err == nil && parsed.Hostname() != "" {
			host = parsed.Hostname()
		}
	default:
		if withoutPort, _, err := net.SplitHostPort(host); err == nil {
			host = withoutPort
		}
	}

	host = strings.TrimSuffix(host, ".")
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	host = strings.TrimPrefix(host, "www.")
	return host
}

// domainPattern is one entry of a website's domain field. A wildcard pattern
// matches its own host and every subdomain, e.g. "*.example.com" matches
// "example.com" and "blog.example.com".
type domainPattern struct {
	host     string
	wildcard bool
}

func (p domainPattern) matches(host string) bool {
	if !p.wildcard {
		return host == p.host
	}
	return wildcardHostMatches(host, p.host)
}

// wildcardHostMatches reports whether host is the wildcard root itself or a
// subdomain of it. Both arguments must already be normalised.
func wildcardHostMatches(host, pattern string) bool {
	return host == pattern || strings.HasSuffix(host, "."+pattern)
}

// parseDomainPatterns splits the free-text website domain field into patterns.
// Commas, semicolons and whitespace all work as separators, so a site can list
// several hosts: "example.com, shop.example.net". A leading "*." or "." marks
// a wildcard.
func parseDomainPatterns(raw string) []domainPattern {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', ';', ' ', '\t', '\n', '\r':
			return true
		default:
			return false
		}
	})

	patterns := make([]domainPattern, 0, len(fields))
	for _, field := range fields {
		token := strings.TrimSpace(field)
		if token == "" {
			continue
		}

		// Accept a full URL with a wildcard host, e.g.
		// "https://*.example.com"; extract the host before looking for "*.".
		if strings.Contains(token, "://") {
			if parsed, err := url.Parse(token); err == nil && parsed.Hostname() != "" {
				token = parsed.Hostname()
			}
		}

		wildcard := false
		switch {
		case strings.HasPrefix(token, "*."):
			wildcard = true
			token = token[2:]
		case strings.HasPrefix(token, "."):
			wildcard = true
			token = token[1:]
		}

		host := NormalizeHost(token)
		if host == "" {
			continue
		}
		patterns = append(patterns, domainPattern{host: host, wildcard: wildcard})
	}
	return patterns
}
