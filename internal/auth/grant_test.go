package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func newGrantTestManager(t *testing.T, secret string) (*Manager, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "grant.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewManager([]byte(secret), time.Hour, st), st
}

func TestShareGrantIssueAndValidate(t *testing.T) {
	mgr, _ := newGrantTestManager(t, "grant-secret")
	base := time.Unix(1_800_000_000, 0)
	mgr.SetClock(func() time.Time { return base })

	grant, expires, err := mgr.IssueShareGrant("share-1")
	if err != nil {
		t.Fatalf("IssueShareGrant: %v", err)
	}
	if !strings.HasPrefix(grant, "sg1.") {
		t.Errorf("grant = %q, want sg1 prefix", grant)
	}
	if !expires.Equal(base.Add(ShareGrantTTL)) {
		t.Errorf("expires = %v, want %v", expires, base.Add(ShareGrantTTL))
	}
	if err := mgr.ValidateShareGrant(grant, "share-1"); err != nil {
		t.Fatalf("ValidateShareGrant: %v", err)
	}

	// A grant is bound to one share id.
	if err := mgr.ValidateShareGrant(grant, "share-2"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("wrong share err = %v, want ErrInvalidToken", err)
	}
	// A tampered payload or signature is rejected.
	parts := strings.Split(grant, ".")
	tampered := parts[0] + "." + parts[1] + "x." + parts[2]
	if err := mgr.ValidateShareGrant(tampered, "share-1"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("tampered err = %v, want ErrInvalidToken", err)
	}
	badSig := parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2]))
	if err := mgr.ValidateShareGrant(badSig, "share-1"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("bad signature err = %v, want ErrInvalidToken", err)
	}
	for _, bad := range []string{"", "garbage", "v1.a.b", "sg1.."} {
		if err := mgr.ValidateShareGrant(bad, "share-1"); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("malformed %q err = %v, want ErrInvalidToken", bad, err)
		}
	}
	if err := mgr.ValidateShareGrant(grant, ""); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("empty share id err = %v, want ErrInvalidToken", err)
	}

	// Session token parsing must not accept a share grant (domain separation).
	if _, err := mgr.Parse(grant); err == nil {
		t.Error("Parse accepted a share grant as a session token")
	}

	// A different server secret cannot validate the grant.
	other, _ := newGrantTestManager(t, "other-secret")
	other.SetClock(func() time.Time { return base })
	if err := other.ValidateShareGrant(grant, "share-1"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("other secret err = %v, want ErrInvalidToken", err)
	}
}

func TestShareGrantExpiresAndRejectsFuture(t *testing.T) {
	mgr, _ := newGrantTestManager(t, "grant-secret")
	base := time.Unix(1_800_000_000, 0)
	now := base
	mgr.SetClock(func() time.Time { return now })

	grant, _, err := mgr.IssueShareGrant("share-1")
	if err != nil {
		t.Fatalf("IssueShareGrant: %v", err)
	}
	now = base.Add(ShareGrantTTL - time.Second)
	if err := mgr.ValidateShareGrant(grant, "share-1"); err != nil {
		t.Fatalf("grant rejected before expiry: %v", err)
	}
	now = base.Add(ShareGrantTTL)
	if err := mgr.ValidateShareGrant(grant, "share-1"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("expired grant err = %v, want ErrInvalidToken", err)
	}

	// Issuing requires a share id.
	if _, _, err := mgr.IssueShareGrant(""); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("empty share id issue err = %v, want ErrInvalidToken", err)
	}
	var nilMgr *Manager
	if _, _, err := nilMgr.IssueShareGrant("x"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("nil manager issue err = %v, want ErrInvalidToken", err)
	}

	// A grant issued at a future timestamp beyond tolerance is rejected.
	future := base.Add(2 * time.Hour)
	mgr.SetClock(func() time.Time { return future })
	futureGrant, _, err := mgr.IssueShareGrant("share-1")
	if err != nil {
		t.Fatalf("IssueShareGrant future: %v", err)
	}
	mgr.SetClock(func() time.Time { return base })
	if err := mgr.ValidateShareGrant(futureGrant, "share-1"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("future grant err = %v, want ErrInvalidToken", err)
	}
	_ = context.Background()
}
