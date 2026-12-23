package store

import (
	"context"
	"errors"
	"testing"
)

func TestAuthSessionCRUD(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := int64(1_700_000_000)
	session := AuthSession{ID: "auth-1", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600}
	if err := st.CreateAuthSession(ctx, session); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}

	got, err := st.GetAuthSession(ctx, session.ID)
	if err != nil {
		t.Fatalf("GetAuthSession: %v", err)
	}
	if got.ID != session.ID || got.UserID != user.ID || got.CreatedAt != now || got.ExpiresAt != now+3600 {
		t.Fatalf("session = %+v", got)
	}
	if got.RevokedAt != nil {
		t.Fatalf("fresh session revoked_at = %v", *got.RevokedAt)
	}

	if _, err := st.GetAuthSession(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAuthSession missing = %v, want ErrNotFound", err)
	}
	if err := st.CreateAuthSession(ctx, session); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate CreateAuthSession = %v, want ErrConflict", err)
	}

	invalid := []AuthSession{
		{ID: "", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 1},
		{ID: "x", UserID: "", CreatedAt: now, ExpiresAt: now + 1},
		{ID: "x", UserID: user.ID, CreatedAt: 0, ExpiresAt: now + 1},
		{ID: "x", UserID: user.ID, CreatedAt: now, ExpiresAt: now},
	}
	for _, s := range invalid {
		if err := st.CreateAuthSession(ctx, s); !errors.Is(err, ErrInvalid) {
			t.Errorf("CreateAuthSession(%+v) = %v, want ErrInvalid", s, err)
		}
	}

	// The foreign key keeps sessions from outliving their account.
	orphan := AuthSession{ID: "auth-orphan", UserID: "nobody", CreatedAt: now, ExpiresAt: now + 1}
	if err := st.CreateAuthSession(ctx, orphan); err == nil {
		t.Fatal("CreateAuthSession for a missing user succeeded")
	}
}

func TestAuthSessionRevoke(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	other, err := st.CreateUser(ctx, "other", "hash-2", "admin")
	if err != nil {
		t.Fatalf("CreateUser other: %v", err)
	}
	now := int64(1_700_000_000)
	for _, s := range []AuthSession{
		{ID: "a", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600},
		{ID: "b", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600},
		{ID: "c", UserID: other.ID, CreatedAt: now, ExpiresAt: now + 3600},
	} {
		if err := st.CreateAuthSession(ctx, s); err != nil {
			t.Fatalf("CreateAuthSession(%s): %v", s.ID, err)
		}
	}

	// Revoking one session is idempotent and keeps the first timestamp.
	if err := st.RevokeAuthSession(ctx, "a", now+10); err != nil {
		t.Fatalf("RevokeAuthSession: %v", err)
	}
	if err := st.RevokeAuthSession(ctx, "a", now+20); err != nil {
		t.Fatalf("second RevokeAuthSession: %v", err)
	}
	if err := st.RevokeAuthSession(ctx, "missing", now+20); err != nil {
		t.Fatalf("RevokeAuthSession missing: %v", err)
	}
	a, err := st.GetAuthSession(ctx, "a")
	if err != nil {
		t.Fatalf("GetAuthSession a: %v", err)
	}
	if a.RevokedAt == nil || *a.RevokedAt != now+10 {
		t.Fatalf("a.revoked_at = %v, want %d", a.RevokedAt, now+10)
	}

	// Revoke-all only touches active rows of the requested account.
	n, err := st.RevokeUserAuthSessions(ctx, user.ID, now+30)
	if err != nil {
		t.Fatalf("RevokeUserAuthSessions: %v", err)
	}
	if n != 1 {
		t.Fatalf("RevokeUserAuthSessions affected %d, want 1", n)
	}
	b, err := st.GetAuthSession(ctx, "b")
	if err != nil {
		t.Fatalf("GetAuthSession b: %v", err)
	}
	if b.RevokedAt == nil || *b.RevokedAt != now+30 {
		t.Fatalf("b.revoked_at = %v, want %d", b.RevokedAt, now+30)
	}
	c, err := st.GetAuthSession(ctx, "c")
	if err != nil {
		t.Fatalf("GetAuthSession c: %v", err)
	}
	if c.RevokedAt != nil {
		t.Fatalf("other account's session was revoked: %+v", c)
	}
	if n, err := st.RevokeUserAuthSessions(ctx, user.ID, now+40); err != nil || n != 0 {
		t.Fatalf("second RevokeUserAuthSessions = %d, %v; want 0, nil", n, err)
	}
	if _, err := st.RevokeUserAuthSessions(ctx, "", now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("RevokeUserAuthSessions empty user = %v, want ErrInvalid", err)
	}
}

func TestAuthSessionExpiryCleanup(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := int64(1_700_000_000)
	for _, s := range []AuthSession{
		{ID: "active", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600},
		{ID: "expired", UserID: user.ID, CreatedAt: now - 7200, ExpiresAt: now - 1},
		{ID: "revoked", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600},
	} {
		if err := st.CreateAuthSession(ctx, s); err != nil {
			t.Fatalf("CreateAuthSession(%s): %v", s.ID, err)
		}
	}
	if err := st.RevokeAuthSession(ctx, "revoked", now-5); err != nil {
		t.Fatalf("RevokeAuthSession: %v", err)
	}

	// Only the expired row goes away. A revoked row is retained until the
	// lifetime of its token ends so the revocation survives a restart.
	n, err := st.DeleteExpiredAuthSessions(ctx, now)
	if err != nil {
		t.Fatalf("DeleteExpiredAuthSessions: %v", err)
	}
	if n != 1 {
		t.Fatalf("DeleteExpiredAuthSessions = %d, want 1", n)
	}
	if _, err := st.GetAuthSession(ctx, "expired"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session still present: %v", err)
	}
	if _, err := st.GetAuthSession(ctx, "active"); err != nil {
		t.Fatalf("active session deleted: %v", err)
	}
	revoked, err := st.GetAuthSession(ctx, "revoked")
	if err != nil {
		t.Fatalf("revoked session deleted early: %v", err)
	}
	if revoked.RevokedAt == nil {
		t.Fatal("revoked session lost revoked_at")
	}

	// Once the original expiry passes, revoked rows are pruned too.
	n, err = st.DeleteExpiredAuthSessions(ctx, now+4000)
	if err != nil {
		t.Fatalf("DeleteExpiredAuthSessions later: %v", err)
	}
	if n != 2 {
		t.Fatalf("later DeleteExpiredAuthSessions = %d, want 2", n)
	}
	if _, err := st.GetAuthSession(ctx, "revoked"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked expired session still present: %v", err)
	}
}

func TestAuthSessionPersistsAcrossReopen(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := int64(1_700_000_000)
	if err := st.CreateAuthSession(ctx, AuthSession{
		ID: "persisted", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600,
	}); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
	if err := st.RevokeAuthSession(ctx, "persisted", now+10); err != nil {
		t.Fatalf("RevokeAuthSession: %v", err)
	}

	path := st.Path()
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })

	got, err := reopened.GetAuthSession(ctx, "persisted")
	if err != nil {
		t.Fatalf("GetAuthSession after reopen: %v", err)
	}
	if got.UserID != user.ID || got.RevokedAt == nil || *got.RevokedAt != now+10 {
		t.Fatalf("session after reopen = %+v", got)
	}
}
