package collect

import "testing"

func TestNormalizeHost(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "  ", want: ""},
		{name: "bare", raw: "Example.COM", want: "example.com"},
		{name: "trailing dot", raw: "example.com.", want: "example.com"},
		{name: "www", raw: "www.example.com", want: "example.com"},
		{name: "subdomain", raw: "blog.example.com", want: "blog.example.com"},
		{name: "url", raw: "https://www.Example.com:8443/path?q=1#x", want: "example.com"},
		{name: "bare path", raw: "example.com/pricing", want: "example.com"},
		{name: "bare query", raw: "example.com?utm=1", want: "example.com"},
		{name: "host port", raw: "localhost:3000", want: "localhost"},
		{name: "ipv6 url", raw: "http://[::1]:3000/", want: "::1"},
		{name: "ipv6 brackets", raw: "[::1]", want: "::1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeHost(tt.raw); got != tt.want {
				t.Fatalf("NormalizeHost(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestParseDomainPatterns(t *testing.T) {
	patterns := parseDomainPatterns(
		"example.com, www.shop.example.net; *.blog.example.com .example.org https://*.Example.COM/path",
	)

	want := []domainPattern{
		{host: "example.com"},
		{host: "shop.example.net"},
		{host: "blog.example.com", wildcard: true},
		{host: "example.org", wildcard: true},
		{host: "example.com", wildcard: true},
	}
	if len(patterns) != len(want) {
		t.Fatalf("parseDomainPatterns returned %d patterns, want %d: %#v", len(patterns), len(want), patterns)
	}
	for i := range want {
		if patterns[i] != want[i] {
			t.Errorf("pattern %d = %#v, want %#v", i, patterns[i], want[i])
		}
	}
}

func TestDomainPatternMatches(t *testing.T) {
	exact := domainPattern{host: "example.com"}
	for _, host := range []string{"example.com", "www.example.com", "blog.example.com"} {
		// www.example.com is normalised before matching; blog.example.com is
		// not part of an exact pattern.
		normalized := NormalizeHost(host)
		want := normalized == "example.com"
		if got := exact.matches(normalized); got != want {
			t.Errorf("exact pattern match(%q) = %v, want %v", host, got, want)
		}
	}

	wildcard := domainPattern{host: "example.com", wildcard: true}
	for _, host := range []string{"example.com", "blog.example.com", "a.b.example.com"} {
		if !wildcard.matches(host) {
			t.Errorf("wildcard pattern should match %q", host)
		}
	}
	for _, host := range []string{"notexample.com", "example.com.evil.test"} {
		if wildcard.matches(host) {
			t.Errorf("wildcard pattern should not match %q", host)
		}
	}
}
