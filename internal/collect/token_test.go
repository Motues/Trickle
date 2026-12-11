package collect

import (
	"strings"
	"testing"
	"time"
)

func TestCacheTokenRoundTrip(t *testing.T) {
	s := newSigner(testSecret)
	want := cachePayload{
		Website:   "7b0c8f1e-1111-4222-8333-444455556666",
		SessionID: "abc",
		VisitID:   "def",
		IssuedAt:  time.Now().Unix(),
	}

	got, ok := s.parse(s.sign(want))
	if !ok {
		t.Fatal("parse rejected a token we just signed")
	}
	if got != want {
		t.Fatalf("parsed %+v, want %+v", got, want)
	}
}

func TestCacheTokenTampering(t *testing.T) {
	s := newSigner(testSecret)
	token := s.sign(cachePayload{
		Website:   "w",
		SessionID: "s",
		VisitID:   "v",
		IssuedAt:  time.Now().Unix(),
	})

	// Flip one character of the payload segment.
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments, want 3", len(parts))
	}
	tampered := parts[0] + "." + flipLast(parts[1]) + "." + parts[2]
	if _, ok := s.parse(tampered); ok {
		t.Error("tampered payload was accepted")
	}

	// A token signed with another secret must be rejected.
	other := newSigner([]byte("different-secret"))
	if _, ok := s.parse(other.sign(cachePayload{Website: "w", SessionID: "s", VisitID: "v", IssuedAt: time.Now().Unix()})); ok {
		t.Error("token from another secret was accepted")
	}
}

func flipLast(s string) string {
	if s == "" {
		return "A"
	}
	last := s[len(s)-1]
	replacement := byte('A')
	if last == 'A' {
		replacement = 'B'
	}
	return s[:len(s)-1] + string(replacement)
}

func TestCacheTokenExpiry(t *testing.T) {
	s := newSigner(testSecret)

	stale := s.sign(cachePayload{Website: "w", SessionID: "s", VisitID: "v", IssuedAt: time.Now().Add(-48 * time.Hour).Unix()})
	if _, ok := s.parse(stale); ok {
		t.Error("stale token was accepted")
	}

	future := s.sign(cachePayload{Website: "w", SessionID: "s", VisitID: "v", IssuedAt: time.Now().Add(10 * time.Minute).Unix()})
	if _, ok := s.parse(future); ok {
		t.Error("token from the future was accepted")
	}
}

func TestCacheTokenGarbage(t *testing.T) {
	s := newSigner(testSecret)
	for _, token := range []string{
		"",
		"garbage",
		"v1.",
		"v1.abc",
		"v1..",
		"v2.abc.def",
		strings.Repeat("x", 2000),
	} {
		if _, ok := s.parse(token); ok {
			t.Errorf("accepted garbage token %q", token)
		}
	}
}
