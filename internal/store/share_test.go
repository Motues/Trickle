package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func mustCreateShareSite(t *testing.T, st *Store) *Website {
	t.Helper()
	site, err := st.CreateWebsite(context.Background(), "Share site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	return site
}

func TestShareLinkCreateReadList(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustCreateShareSite(t, st)
	expires := int64(4_102_444_800)

	link, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:    site.ID,
		Name:         "  Weekly report  ",
		TokenHash:    "hash-one",
		TokenPrefix:  "trickle_sh_abcdefgh",
		Filters:      []string{"path:eq:/pricing", "country:in:CN,US"},
		PasswordHash: "pbkdf2-sha256$1$salt$key",
		ExpiresAt:    &expires,
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if link.ID == "" || link.WebsiteID != site.ID {
		t.Fatalf("unexpected link identity: %+v", link)
	}
	if link.Name != "Weekly report" {
		t.Errorf("name = %q, want trimmed", link.Name)
	}
	if link.CreatedAt <= 0 || link.LastUsedAt != nil || link.RevokedAt != nil {
		t.Errorf("timestamps = %+v", link)
	}
	if !link.HasPassword() || link.ExpiresAt == nil || *link.ExpiresAt != expires {
		t.Errorf("protected fields = %+v", link)
	}
	if got := strings.Join(link.Filters, "|"); got != "path:eq:/pricing|country:in:CN,US" {
		t.Errorf("filters = %q", got)
	}

	// The raw row keeps the token hash and the JSON filter array, never a
	// plaintext token column.
	var rawFilters, rawHash string
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT filters, token_hash FROM share_link WHERE id = ?`, link.ID,
	).Scan(&rawFilters, &rawHash); err != nil {
		t.Fatalf("read raw share row: %v", err)
	}
	if rawHash != "hash-one" {
		t.Errorf("token_hash = %q", rawHash)
	}
	if rawFilters != `["path:eq:/pricing","country:in:CN,US"]` {
		t.Errorf("raw filters = %q", rawFilters)
	}

	got, err := st.GetShareLink(ctx, link.ID)
	if err != nil {
		t.Fatalf("GetShareLink: %v", err)
	}
	if got.Name != link.Name || !got.HasPassword() || got.TokenPrefix != link.TokenPrefix {
		t.Errorf("GetShareLink = %+v", got)
	}
	if len(got.Filters) != 2 || got.Filters[1] != "country:in:CN,US" {
		t.Errorf("GetShareLink filters = %v", got.Filters)
	}

	byHash, err := st.GetShareLinkByTokenHash(ctx, "hash-one")
	if err != nil {
		t.Fatalf("GetShareLinkByTokenHash: %v", err)
	}
	if byHash.ID != link.ID {
		t.Errorf("by token hash id = %q, want %q", byHash.ID, link.ID)
	}
	if _, err := st.GetShareLinkByTokenHash(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing token hash err = %v, want ErrNotFound", err)
	}
	if _, err := st.GetShareLink(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing id err = %v, want ErrNotFound", err)
	}

	// A second share with a nil filter list round-trips as an empty array.
	second, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "Second",
		TokenHash:   "hash-two",
		TokenPrefix: "trickle_sh_second",
	})
	if err != nil {
		t.Fatalf("CreateShareLink second: %v", err)
	}
	if second.Filters == nil || len(second.Filters) != 0 {
		t.Errorf("nil filters = %#v, want empty slice", second.Filters)
	}

	list, err := st.ListShareLinks(ctx, site.ID)
	if err != nil {
		t.Fatalf("ListShareLinks: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListShareLinks len = %d, want 2", len(list))
	}
	foundFirst := false
	for _, item := range list {
		if item.ID == link.ID {
			foundFirst = true
		}
	}
	if !foundFirst {
		t.Errorf("created share missing from list: %+v", list)
	}
	otherSite := mustCreateShareSite(t, st)
	empty, err := st.ListShareLinks(ctx, otherSite.ID)
	if err != nil {
		t.Fatalf("ListShareLinks other: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("other site shares = %d, want 0", len(empty))
	}
}

func TestShareLinkValidation(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustCreateShareSite(t, st)
	if _, err := st.CreateWebsite(ctx, "Deleted", "", "UTC"); err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	deleted, err := st.ListWebsites(ctx)
	if err != nil {
		t.Fatalf("ListWebsites: %v", err)
	}
	// Soft-delete one site to verify shares cannot be attached to it.
	var deletedID string
	for _, item := range deleted {
		if item.Name == "Deleted" {
			deletedID = item.ID
		}
	}
	if err := st.SoftDeleteWebsite(ctx, deletedID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}

	manyFilters := make([]string, 11)
	for i := range manyFilters {
		manyFilters[i] = "path:eq:/x"
	}
	valid := ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "ok",
		TokenHash:   "unique-hash",
		TokenPrefix: "trickle_sh_abcd",
	}
	cases := []struct {
		name string
		in   ShareLinkInput
		want error
	}{
		{"missing website", func() ShareLinkInput { v := valid; v.WebsiteID = ""; return v }(), ErrInvalid},
		{"unknown website", func() ShareLinkInput { v := valid; v.WebsiteID = "missing"; return v }(), ErrNotFound},
		{"soft-deleted website", func() ShareLinkInput { v := valid; v.WebsiteID = deletedID; return v }(), ErrNotFound},
		{"empty name", func() ShareLinkInput { v := valid; v.Name = "   "; return v }(), ErrInvalid},
		{"long name", func() ShareLinkInput { v := valid; v.Name = strings.Repeat("a", 101); return v }(), ErrInvalid},
		{"empty hash", func() ShareLinkInput { v := valid; v.TokenHash = ""; return v }(), ErrInvalid},
		{"long hash", func() ShareLinkInput { v := valid; v.TokenHash = strings.Repeat("a", 129); return v }(), ErrInvalid},
		{"empty prefix", func() ShareLinkInput { v := valid; v.TokenPrefix = ""; return v }(), ErrInvalid},
		{"long prefix", func() ShareLinkInput { v := valid; v.TokenPrefix = strings.Repeat("a", 65); return v }(), ErrInvalid},
		{"too many filters", func() ShareLinkInput { v := valid; v.Filters = manyFilters; return v }(), ErrInvalid},
		{"empty filter", func() ShareLinkInput { v := valid; v.Filters = []string{" "}; return v }(), ErrInvalid},
	}
	for _, tc := range cases {
		if _, err := st.CreateShareLink(ctx, tc.in); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}

	// A duplicate token hash is a conflict, not a silent overwrite.
	if _, err := st.CreateShareLink(ctx, valid); err != nil {
		t.Fatalf("create valid share: %v", err)
	}
	if _, err := st.CreateShareLink(ctx, valid); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate token hash err = %v, want ErrConflict", err)
	}
}

func TestShareLinkRotateRevokeAndExpiry(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustCreateShareSite(t, st)
	otherSite := mustCreateShareSite(t, st)
	now := nowUnix()
	nowMs := now * 1000
	future := nowMs + 3_600_000
	past := nowMs - 10_000

	link, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "rotating",
		TokenHash:   "old-hash",
		TokenPrefix: "trickle_sh_old",
		ExpiresAt:   &future,
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if link.Expired(nowMs) {
		t.Fatal("future expiry reported as expired")
	}

	// Rotation replaces the hash so the old token stops resolving immediately.
	rotated, err := st.RotateShareLink(ctx, site.ID, link.ID, "new-hash", "trickle_sh_new", nowMs)
	if err != nil {
		t.Fatalf("RotateShareLink: %v", err)
	}
	if rotated.ID != link.ID || rotated.TokenHash != "new-hash" || rotated.TokenPrefix != "trickle_sh_new" {
		t.Errorf("rotated = %+v", rotated)
	}
	if _, err := st.GetShareLinkByTokenHash(ctx, "old-hash"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old hash after rotate err = %v, want ErrNotFound", err)
	}
	if got, err := st.GetShareLinkByTokenHash(ctx, "new-hash"); err != nil || got.ID != link.ID {
		t.Errorf("new hash after rotate = %+v, %v", got, err)
	}
	// Foreign website cannot rotate or revoke.
	if _, err := st.RotateShareLink(ctx, otherSite.ID, link.ID, "x-hash", "trickle_sh_x", nowMs); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign rotate err = %v, want ErrNotFound", err)
	}
	if err := st.RevokeShareLink(ctx, otherSite.ID, link.ID, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign revoke err = %v, want ErrNotFound", err)
	}
	if _, err := st.RotateShareLink(ctx, site.ID, "missing", "x-hash", "trickle_sh_x", nowMs); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing rotate err = %v, want ErrNotFound", err)
	}
	if err := st.RevokeShareLink(ctx, site.ID, "missing", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing revoke err = %v, want ErrNotFound", err)
	}

	// Revocation is idempotent and blocks rotation.
	if err := st.RevokeShareLink(ctx, site.ID, link.ID, now); err != nil {
		t.Fatalf("RevokeShareLink: %v", err)
	}
	revoked, err := st.GetShareLink(ctx, link.ID)
	if err != nil {
		t.Fatalf("GetShareLink after revoke: %v", err)
	}
	if revoked.RevokedAt == nil || *revoked.RevokedAt != now {
		t.Errorf("revokedAt = %v, want %d", revoked.RevokedAt, now)
	}
	if err := st.RevokeShareLink(ctx, site.ID, link.ID, now+5); err != nil {
		t.Errorf("second revoke = %v, want nil", err)
	}
	if _, err := st.RotateShareLink(ctx, site.ID, link.ID, "after-revoke", "trickle_sh_rev", nowMs); !errors.Is(err, ErrConflict) {
		t.Errorf("rotate revoked err = %v, want ErrConflict", err)
	}

	// An expired share reports expired and cannot be rotated.
	expired, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "expired",
		TokenHash:   "expired-hash",
		TokenPrefix: "trickle_sh_exp",
		ExpiresAt:   &past,
	})
	if err != nil {
		t.Fatalf("create expired share: %v", err)
	}
	if !expired.Expired(nowMs) {
		t.Fatal("past expiry not reported as expired")
	}
	if _, err := st.RotateShareLink(ctx, site.ID, expired.ID, "new-expired", "trickle_sh_exp2", nowMs); !errors.Is(err, ErrConflict) {
		t.Errorf("rotate expired err = %v, want ErrConflict", err)
	}

	// Listing includes revoked and expired rows for management.
	list, err := st.ListShareLinks(ctx, site.ID)
	if err != nil {
		t.Fatalf("ListShareLinks: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list len = %d, want 2", len(list))
	}
}

func TestShareLinkTouchThrottling(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustCreateShareSite(t, st)
	link, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "touch",
		TokenHash:   "touch-hash",
		TokenPrefix: "trickle_sh_touch",
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	base := nowUnix()

	// First successful use is always recorded.
	if err := st.TouchShareLink(ctx, link.ID, base); err != nil {
		t.Fatalf("TouchShareLink first: %v", err)
	}
	got, err := st.GetShareLink(ctx, link.ID)
	if err != nil {
		t.Fatalf("GetShareLink: %v", err)
	}
	if got.LastUsedAt == nil || *got.LastUsedAt != base {
		t.Fatalf("lastUsedAt after first touch = %v, want %d", got.LastUsedAt, base)
	}

	// A touch inside the throttle window does not rewrite the timestamp.
	if err := st.TouchShareLink(ctx, link.ID, base+30); err != nil {
		t.Fatalf("TouchShareLink within window: %v", err)
	}
	got, _ = st.GetShareLink(ctx, link.ID)
	if got.LastUsedAt == nil || *got.LastUsedAt != base {
		t.Errorf("lastUsedAt within window = %v, want %d", got.LastUsedAt, base)
	}

	// Once the window has passed the timestamp advances.
	if err := st.TouchShareLink(ctx, link.ID, base+shareLinkTouchInterval); err != nil {
		t.Fatalf("TouchShareLink after window: %v", err)
	}
	got, _ = st.GetShareLink(ctx, link.ID)
	if got.LastUsedAt == nil || *got.LastUsedAt != base+shareLinkTouchInterval {
		t.Errorf("lastUsedAt after window = %v, want %d", got.LastUsedAt, base+shareLinkTouchInterval)
	}

	// Revoked links are never touched again.
	if err := st.RevokeShareLink(ctx, site.ID, link.ID, base+100); err != nil {
		t.Fatalf("RevokeShareLink: %v", err)
	}
	if err := st.TouchShareLink(ctx, link.ID, base+1000); err != nil {
		t.Fatalf("TouchShareLink revoked: %v", err)
	}
	got, _ = st.GetShareLink(ctx, link.ID)
	if got.LastUsedAt == nil || *got.LastUsedAt != base+shareLinkTouchInterval {
		t.Errorf("revoked link lastUsedAt changed to %v", got.LastUsedAt)
	}
}

func TestShareLinkCascadeOnWebsiteDelete(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustCreateShareSite(t, st)
	link, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID:   site.ID,
		Name:        "cascade",
		TokenHash:   "cascade-hash",
		TokenPrefix: "trickle_sh_cascade",
	})
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if _, err := st.Writer().ExecContext(ctx, `DELETE FROM website WHERE id = ?`, site.ID); err != nil {
		t.Fatalf("delete website row: %v", err)
	}
	if _, err := st.GetShareLink(ctx, link.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("share after website delete err = %v, want ErrNotFound", err)
	}
	if _, err := st.GetShareLinkByTokenHash(ctx, "cascade-hash"); !errors.Is(err, ErrNotFound) {
		t.Errorf("share token after website delete err = %v, want ErrNotFound", err)
	}
}
