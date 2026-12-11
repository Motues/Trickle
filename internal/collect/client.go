package collect

import (
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"github.com/mssola/useragent"
)

// Client is the request metadata the collector needs.
type Client struct {
	// IP is the resolved client address (never stored).
	IP string
	// UserAgent is the raw header value.
	UserAgent string
	// CacheToken is the x-umami-cache header, empty on the first hit.
	CacheToken string
}

// IsLocal reports whether the client is on loopback or a private network.
func (c Client) IsLocal() bool {
	addr, err := netip.ParseAddr(c.IP)
	if err != nil {
		return false
	}
	return addr.IsLoopback() || addr.IsPrivate()
}

// ClientIP resolves the client address, honouring the configured header only
// when the direct peer is a trusted proxy.
//
// Reverse proxies append the address they connected to, so the rightmost
// entries of X-Forwarded-For are the ones our own infrastructure produced.
// Earlier entries are supplied by the client and are untrusted: reading the
// leftmost value (the obvious implementation) lets any visitor forge their
// address, which would defeat the login throttle and the visitor identity.
// Walk from right to left instead and return the first address that is not
// itself a trusted proxy.
func ClientIP(r *http.Request, header string, trusted []netip.Prefix) string {
	peer := peerAddr(r.RemoteAddr)
	if !peer.IsValid() {
		return r.RemoteAddr
	}
	if !isTrustedProxy(peer, trusted) {
		return peer.String()
	}

	if header != "" {
		values := r.Header.Values(header)
		for i := len(values) - 1; i >= 0; i-- {
			parts := strings.Split(values[i], ",")
			for j := len(parts) - 1; j >= 0; j-- {
				addr, ok := forwardedAddr(parts[j])
				if !ok {
					continue
				}
				if !isTrustedProxy(addr, trusted) {
					return addr.String()
				}
			}
		}
	}
	return peer.String()
}

// peerAddr parses the direct peer from a host:port string.
func peerAddr(remote string) netip.Addr {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

// forwardedAddr parses one element of an X-Forwarded-For list. Proxies emit
// bare addresses, but tolerate surrounding quotes, an IPv6 bracket form and an
// optional port instead of rejecting an otherwise usable value.
func forwardedAddr(raw string) (netip.Addr, bool) {
	value := strings.TrimSpace(raw)
	value = strings.Trim(value, `"`)
	if value == "" || strings.EqualFold(value, "unknown") || value == "_hidden" {
		return netip.Addr{}, false
	}

	if addr, err := netip.ParseAddr(value); err == nil {
		return addr.Unmap(), true
	}
	if addr, err := netip.ParseAddr(strings.Trim(value, "[]")); err == nil {
		return addr.Unmap(), true
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

func isTrustedProxy(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// UAInfo is the subset of user-agent information we store.
type UAInfo struct {
	Browser string
	OS      string
	Device  string
	Bot     bool
}

var botPattern = regexp.MustCompile(`(?i)(bot|crawler|spider|slurp|headless|phantom|puppeteer|playwright|selenium|curl/|wget/|python-requests|python-urllib|go-http-client|scrapy|httpclient|libwww|java/|okhttp|facebookexternalhit|whatsapp|telegrambot|discordbot|bingpreview|yandex|baiduspider|semrush|ahrefs|mj12bot|dotbot|petalbot)`)

// IsBotUA applies a conservative user-agent check.
func IsBotUA(raw string) bool {
	if raw == "" {
		return true
	}
	return botPattern.MatchString(raw)
}

var tabletPattern = regexp.MustCompile(`(?i)(ipad|tablet|playbook|silk|kindle|nexus 7|nexus 9|nexus 10)`)

// ParseUserAgent extracts browser, OS and device class.
func ParseUserAgent(raw string) UAInfo {
	ua := useragent.New(raw)
	browser, _ := ua.Browser()

	device := "desktop"
	if ua.Mobile() {
		device = "mobile"
	}
	if tabletPattern.MatchString(raw) {
		device = "tablet"
	}

	return UAInfo{
		Browser: trunc(browser, 20),
		OS:      trunc(ua.OS(), 20),
		Device:  device,
		Bot:     ua.Bot() || IsBotUA(raw),
	}
}
