package collect

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("10.0.0.0/8"),
	}

	cases := []struct {
		name   string
		remote string
		header []string
		want   string
	}{
		{
			name:   "direct client ignores header",
			remote: "203.0.113.10:5555",
			header: []string{"198.51.100.1"},
			want:   "203.0.113.10",
		},
		{
			name:   "trusted proxy without header reports proxy",
			remote: "127.0.0.1:5555",
			want:   "127.0.0.1",
		},
		{
			name:   "single forwarded address",
			remote: "127.0.0.1:5555",
			header: []string{"203.0.113.7"},
			want:   "203.0.113.7",
		},
		{
			name:   "spoofed prefix is ignored, appended client wins",
			remote: "127.0.0.1:5555",
			header: []string{"198.51.100.99, 203.0.113.7"},
			want:   "203.0.113.7",
		},
		{
			name:   "proxy appending its own address is skipped",
			remote: "127.0.0.1:5555",
			header: []string{"198.51.100.99, 203.0.113.7, 127.0.0.1"},
			want:   "203.0.113.7",
		},
		{
			name:   "only trusted hops falls back to peer",
			remote: "127.0.0.1:5555",
			header: []string{"10.0.0.5, 127.0.0.1"},
			want:   "127.0.0.1",
		},
		{
			name:   "unknown token is ignored",
			remote: "127.0.0.1:5555",
			header: []string{"unknown"},
			want:   "127.0.0.1",
		},
		{
			name:   "empty header value is ignored",
			remote: "127.0.0.1:5555",
			header: []string{"   "},
			want:   "127.0.0.1",
		},
		{
			name:   "quoted ipv6 with brackets and port",
			remote: "127.0.0.1:5555",
			header: []string{`"[2001:db8::1]:443"`},
			want:   "2001:db8::1",
		},
		{
			name:   "ipv4 with port",
			remote: "127.0.0.1:5555",
			header: []string{"203.0.113.7:8080"},
			want:   "203.0.113.7",
		},
		{
			name:   "multiple header lines are ordered",
			remote: "127.0.0.1:5555",
			header: []string{"198.51.100.99", "203.0.113.7"},
			want:   "203.0.113.7",
		},
		{
			name:   "ipv6 peer without port",
			remote: "::1",
			header: []string{"203.0.113.7"},
			want:   "203.0.113.7",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/send", nil)
			r.RemoteAddr = tc.remote
			for _, value := range tc.header {
				r.Header.Add("X-Forwarded-For", value)
			}

			if got := ClientIP(r, "X-Forwarded-For", trusted); got != tc.want {
				t.Fatalf("ClientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClientIPIgnoresUntrustedPeer(t *testing.T) {
	// A client that can reach the server directly must never be able to set
	// its own address through the forwarding header.
	r := httptest.NewRequest("POST", "/api/send", nil)
	r.RemoteAddr = "198.51.100.20:4242"
	r.Header.Set("X-Forwarded-For", "10.0.0.1")

	got := ClientIP(r, "X-Forwarded-For", []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	if got != "198.51.100.20" {
		t.Fatalf("ClientIP() = %q, want the direct peer", got)
	}
}
