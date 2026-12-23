package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func tokenHash(ch string) string { return strings.Repeat(ch, 64) }

func newAPIToken(id, name, ch, websiteID string, createdAt int64, expiresAt *int64) APIToken {
	return APIToken{
		ID:          id,
		Name:        name,
		TokenHash:   tokenHash(ch),
		TokenPrefix: "trickle_ro_abc123",
		WebsiteID:   websiteID,
		CreatedAt:   createdAt,
		ExpiresAt:   expiresAt,
	}
}

func TestAPITokenCreateListAndLookup(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	site, err := st.CreateWebsite(ctx, "Blog", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	now := int64(1_700_000_000)
	expires := now + 3600
	first := newAPIToken("tok-1", "README badge", "a", site.ID, now, &expires)
	first.Name = "  README badge  "
	if err := st.CreateAPIToken(ctx, first); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	second := newAPIToken("tok-2", "All sites", "b", "", now+1, nil)
	if err := st.CreateAPIToken(ctx, second); err != nil {
		t.Fatalf("CreateAPIToken second: %v", err)
	}

	got, err := st.GetAPIToken(ctx, first.ID)
	if err != nil {
		t.Fatalf("GetAPIToken: %v", err)
	}
	if got.Name != "README badge" || got.TokenHash != first.TokenHash || got.TokenPrefix != first.TokenPrefix {
		t.Fatalf("token = %+v", got)
	}
	if got.WebsiteID != site.ID || got.CreatedAt != now || got.ExpiresAt == nil || *got.ExpiresAt != expires {
		t.Fatalf("token fields = %+v", got)
	}
	if got.LastUsedAt != nil || got.RevokedAt != nil {
		t.Fatalf("fresh token has usage/revocation set: %+v", got)
	}

	byHash, err := st.GetAPITokenByHash(ctx, first.TokenHash)
	if err != nil {
		t.Fatalf("GetAPITokenByHash: %v", err)
	}
	if byHash.ID != first.ID {
		t.Fatalf("GetAPITokenByHash id = %q, want %q", byHash.ID, first.ID)
	}
	if _, err := st.GetAPITokenByHash(ctx, tokenHash("c")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAPITokenByHash missing = %v, want ErrNotFound", err)
	}
	if _, err := st.GetAPIToken(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAPIToken missing = %v, want ErrNotFound", err)
	}

	list, err := st.ListAPITokens(ctx)
	if err != nil {
		t.Fatalf("ListAPITokens: %v", err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list order = %+v", list)
	}

	// The plaintext never enters the database: only the digest and display
	// prefix are stored, and the digest column holds exactly the supplied hash.
	var storedHash, storedPrefix, storedName string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT token_hash, token_prefix, name FROM api_token WHERE id = ?`, first.ID,
	).Scan(&storedHash, &storedPrefix, &storedName); err != nil {
		t.Fatalf("query stored token: %v", err)
	}
	if storedHash != first.TokenHash || storedPrefix != first.TokenPrefix || storedName != "README badge" {
		t.Fatalf("stored (%q, %q, %q)", storedHash, storedPrefix, storedName)
	}
}

func TestAPITokenValidation(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	site, err := st.CreateWebsite(ctx, "Blog", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	now := int64(1_700_000_000)
	past := now - 1
	bad := []APIToken{
		{ID: "", Name: "x", TokenHash: tokenHash("a"), TokenPrefix: "trickle_ro_", CreatedAt: now},
		{ID: "x", Name: "  ", TokenHash: tokenHash("a"), TokenPrefix: "trickle_ro_", CreatedAt: now},
		{ID: "x", Name: strings.Repeat("n", 101), TokenHash: tokenHash("a"), TokenPrefix: "trickle_ro_", CreatedAt: now},
		{ID: "x", Name: "x", TokenHash: "short", TokenPrefix: "trickle_ro_", CreatedAt: now},
		{ID: "x", Name: "x", TokenHash: strings.Repeat("G", 64), TokenPrefix: "trickle_ro_", CreatedAt: now},
		{ID: "x", Name: "x", TokenHash: strings.ToUpper(tokenHash("a")), TokenPrefix: "trickle_ro_", CreatedAt: now},
		{ID: "x", Name: "x", TokenHash: tokenHash("a"), TokenPrefix: "", CreatedAt: now},
		{ID: "x", Name: "x", TokenHash: tokenHash("a"), TokenPrefix: "trickle_ro_", CreatedAt: 0},
		{ID: "x", Name: "x", TokenHash: tokenHash("a"), TokenPrefix: "trickle_ro_", CreatedAt: now, ExpiresAt: &past},
	}
	for i, token := range bad {
		if err := st.CreateAPIToken(ctx, token); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d CreateAPIToken = %v, want ErrInvalid", i, err)
		}
	}

	// A scoped token requires a live website; soft-deleted sites are rejected.
	missing := newAPIToken("missing-site", "x", "a", "does-not-exist", now, nil)
	if err := st.CreateAPIToken(ctx, missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CreateAPIToken missing website = %v, want ErrNotFound", err)
	}
	if err := st.SoftDeleteWebsite(ctx, site.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	deletedSite := newAPIToken("deleted-site", "x", "a", site.ID, now, nil)
	if err := st.CreateAPIToken(ctx, deletedSite); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CreateAPIToken deleted website = %v, want ErrNotFound", err)
	}

	// The hash is unique across tokens.
	first := newAPIToken("dup-1", "first", "b", "", now, nil)
	if err := st.CreateAPIToken(ctx, first); err != nil {
		t.Fatalf("CreateAPIToken first: %v", err)
	}
	dup := newAPIToken("dup-2", "second", "b", "", now, nil)
	if err := st.CreateAPIToken(ctx, dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate hash = %v, want ErrConflict", err)
	}
}

func TestAPITokenRotate(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Blog", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	now := int64(1_700_000_000)
	expires := now + 3600
	created := newAPIToken("tok-rotate", "README", "a", site.ID, now, &expires)
	if err := st.CreateAPIToken(ctx, created); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}

	updated, err := st.RotateAPIToken(ctx, created.ID, tokenHash("b"), "trickle_ro_ZZZZZZ")
	if err != nil {
		t.Fatalf("RotateAPIToken: %v", err)
	}
	if updated.ID != created.ID || updated.TokenHash != tokenHash("b") || updated.TokenPrefix != "trickle_ro_ZZZZZZ" {
		t.Fatalf("rotated = %+v", updated)
	}
	if updated.Name != created.Name || updated.WebsiteID != site.ID || updated.ExpiresAt == nil || *updated.ExpiresAt != expires {
		t.Fatalf("rotation changed identity fields: %+v", updated)
	}

	// The old hash is gone immediately; the new one resolves to the same row.
	if _, err := st.GetAPITokenByHash(ctx, created.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old hash after rotate = %v, want ErrNotFound", err)
	}
	byHash, err := st.GetAPITokenByHash(ctx, tokenHash("b"))
	if err != nil || byHash.ID != created.ID {
		t.Fatalf("new hash after rotate = %+v, %v", byHash, err)
	}

	if _, err := st.RotateAPIToken(ctx, "missing", tokenHash("c"), "trickle_ro_CCCCCC"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rotate missing = %v, want ErrNotFound", err)
	}
	if _, err := st.RotateAPIToken(ctx, created.ID, "bad", "trickle_ro_CCCCCC"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rotate bad hash = %v, want ErrInvalid", err)
	}
	if _, err := st.RotateAPIToken(ctx, created.ID, tokenHash("c"), ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rotate empty prefix = %v, want ErrInvalid", err)
	}

	if err := st.RevokeAPIToken(ctx, created.ID, now+10); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}
	if _, err := st.RotateAPIToken(ctx, created.ID, tokenHash("c"), "trickle_ro_CCCCCC"); !errors.Is(err, ErrConflict) {
		t.Fatalf("rotate revoked = %v, want ErrConflict", err)
	}
	unchanged, err := st.GetAPITokenByHash(ctx, tokenHash("b"))
	if err != nil || unchanged.TokenHash != tokenHash("b") {
		t.Fatalf("hash changed while rotating a revoked token: %+v, %v", unchanged, err)
	}
}

func TestAPITokenRevokeAndUsage(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	now := int64(1_700_000_000)
	token := newAPIToken("tok-revoke", "README", "a", "", now, nil)
	if err := st.CreateAPIToken(ctx, token); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}

	if err := st.RevokeAPIToken(ctx, token.ID, now+10); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}
	// Revoking again is idempotent and keeps the first timestamp.
	if err := st.RevokeAPIToken(ctx, token.ID, now+20); err != nil {
		t.Fatalf("second RevokeAPIToken: %v", err)
	}
	revoked, err := st.GetAPIToken(ctx, token.ID)
	if err != nil {
		t.Fatalf("GetAPIToken: %v", err)
	}
	if revoked.RevokedAt == nil || *revoked.RevokedAt != now+10 {
		t.Fatalf("revoked_at = %v, want %d", revoked.RevokedAt, now+10)
	}
	if _, err := st.GetAPITokenByHash(ctx, token.TokenHash); err != nil {
		t.Fatalf("revoked token should remain queryable by hash for auth checks: %v", err)
	}
	if err := st.RevokeAPIToken(ctx, "missing", now+20); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke missing = %v, want ErrNotFound", err)
	}
	if err := st.RevokeAPIToken(ctx, "", now+20); !errors.Is(err, ErrInvalid) {
		t.Fatalf("revoke empty id = %v, want ErrInvalid", err)
	}
	if err := st.RevokeAPIToken(ctx, token.ID, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("revoke zero time = %v, want ErrInvalid", err)
	}

	active := newAPIToken("tok-used", "API", "b", "", now+1, nil)
	if err := st.CreateAPIToken(ctx, active); err != nil {
		t.Fatalf("CreateAPIToken active: %v", err)
	}
	if err := st.TouchAPITokenLastUsed(ctx, active.ID, now+30); err != nil {
		t.Fatalf("TouchAPITokenLastUsed: %v", err)
	}
	used, err := st.GetAPIToken(ctx, active.ID)
	if err != nil {
		t.Fatalf("GetAPIToken used: %v", err)
	}
	if used.LastUsedAt == nil || *used.LastUsedAt != now+30 {
		t.Fatalf("last_used_at = %v, want %d", used.LastUsedAt, now+30)
	}
	if err := st.TouchAPITokenLastUsed(ctx, active.ID, now+90); err != nil {
		t.Fatalf("second TouchAPITokenLastUsed: %v", err)
	}
	used, err = st.GetAPIToken(ctx, active.ID)
	if err != nil {
		t.Fatalf("GetAPIToken used again: %v", err)
	}
	if used.LastUsedAt == nil || *used.LastUsedAt != now+90 {
		t.Fatalf("last_used_at after second touch = %v, want %d", used.LastUsedAt, now+90)
	}
	// Revoked rows are not touched; unknown rows are ignored.
	if err := st.TouchAPITokenLastUsed(ctx, token.ID, now+120); err != nil {
		t.Fatalf("TouchAPITokenLastUsed revoked: %v", err)
	}
	revoked, _ = st.GetAPIToken(ctx, token.ID)
	if revoked.LastUsedAt != nil {
		t.Fatalf("revoked token last_used_at = %v, want nil", revoked.LastUsedAt)
	}
	if err := st.TouchAPITokenLastUsed(ctx, "missing", now+120); err != nil {
		t.Fatalf("TouchAPITokenLastUsed missing: %v", err)
	}
	if err := st.TouchAPITokenLastUsed(ctx, "", now+120); !errors.Is(err, ErrInvalid) {
		t.Fatalf("TouchAPITokenLastUsed empty id = %v, want ErrInvalid", err)
	}
}

func TestAPITokenPersistsAcrossReopen(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	now := int64(1_700_000_000)
	expires := now + 3600
	token := newAPIToken("persisted", "Persisted", "a", "", now, &expires)
	if err := st.CreateAPIToken(ctx, token); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if err := st.TouchAPITokenLastUsed(ctx, token.ID, now+5); err != nil {
		t.Fatalf("TouchAPITokenLastUsed: %v", err)
	}
	if err := st.RevokeAPIToken(ctx, token.ID, now+10); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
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

	got, err := reopened.GetAPIToken(ctx, token.ID)
	if err != nil {
		t.Fatalf("GetAPIToken after reopen: %v", err)
	}
	if got.TokenHash != token.TokenHash || got.RevokedAt == nil || *got.RevokedAt != now+10 {
		t.Fatalf("token after reopen = %+v", got)
	}
	if got.ExpiresAt == nil || *got.ExpiresAt != expires || got.LastUsedAt == nil || *got.LastUsedAt != now+5 {
		t.Fatalf("token timestamps after reopen = %+v", got)
	}
	if _, err := reopened.GetAPITokenByHash(ctx, token.TokenHash); err != nil {
		t.Fatalf("GetAPITokenByHash after reopen: %v", err)
	}
}

func TestAPITokenTableRollback(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	if err := st.MigrateDown(ctx); err != nil {
		t.Fatalf("MigrateDown: %v", err)
	}
	var count int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'api_token'`,
	).Scan(&count); err != nil {
		t.Fatalf("inspect sqlite_master: %v", err)
	}
	if count != 0 {
		t.Fatal("api_token table still exists after MigrateDown")
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate after down: %v", err)
	}
	if !tableExists(t, st, "api_token") {
		t.Fatal("api_token table missing after re-applying migrations")
	}
	// A fresh table accepts a token after the round trip.
	if err := st.CreateAPIToken(ctx, newAPIToken("after-down", "x", "a", "", 1_700_000_000, nil)); err != nil {
		t.Fatalf("CreateAPIToken after round trip: %v", err)
	}
}
