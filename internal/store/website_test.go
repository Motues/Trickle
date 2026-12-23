package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWebsiteCRUD(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	created, err := st.CreateWebsite(ctx, "My Blog", "blog.example.com", "Asia/Shanghai")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if created.ID == "" {
		t.Fatal("created website has no ID")
	}
	if created.Timezone != "Asia/Shanghai" {
		t.Errorf("timezone = %q", created.Timezone)
	}

	got, err := st.GetWebsite(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetWebsite: %v", err)
	}
	if got.Name != "My Blog" || got.Domain != "blog.example.com" {
		t.Errorf("got %+v", got)
	}

	list, err := st.ListWebsites(ctx)
	if err != nil {
		t.Fatalf("ListWebsites: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("ListWebsites returned %d, want 1", len(list))
	}

	newName := "Renamed"
	tz := "UTC"
	updated, err := st.UpdateWebsite(ctx, created.ID, WebsiteUpdate{Name: &newName, Timezone: &tz})
	if err != nil {
		t.Fatalf("UpdateWebsite: %v", err)
	}
	if updated.Name != "Renamed" || updated.Timezone != "UTC" {
		t.Errorf("updated = %+v", updated)
	}
	if updated.UpdatedAt < created.UpdatedAt {
		t.Errorf("updated_at went backwards")
	}

	if err := st.SoftDeleteWebsite(ctx, created.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	if _, err := st.GetWebsite(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetWebsite after delete = %v, want ErrNotFound", err)
	}
	list, err = st.ListWebsites(ctx)
	if err != nil {
		t.Fatalf("ListWebsites after delete: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("deleted website still listed: %+v", list)
	}
	if err := st.SoftDeleteWebsite(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second SoftDeleteWebsite = %v, want ErrNotFound", err)
	}
}

func TestWebsiteValidation(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	if _, err := st.CreateWebsite(ctx, "   ", "", "UTC"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty name error = %v, want ErrInvalid", err)
	}
	if _, err := st.CreateWebsite(ctx, "x", "", "Mars/Olympus"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad timezone error = %v, want ErrInvalid", err)
	}

	w, err := st.CreateWebsite(ctx, "x", "", "")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if w.Timezone != "UTC" {
		t.Errorf("default timezone = %q, want UTC", w.Timezone)
	}

	bad := "Not/AZone"
	if _, err := st.UpdateWebsite(ctx, w.ID, WebsiteUpdate{Timezone: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("UpdateWebsite bad timezone = %v, want ErrInvalid", err)
	}
	if _, err := st.UpdateWebsite(ctx, "missing", WebsiteUpdate{Timezone: &bad}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateWebsite missing = %v, want ErrNotFound", err)
	}
}

func TestResetWebsiteData(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	w, err := st.CreateWebsite(ctx, "reset", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	sessions := []Session{{ID: "s1", WebsiteID: w.ID, CreatedAt: 100}}
	events := []Event{
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", URLPath: "/", CreatedAt: 100},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", URLPath: "/pricing", CreatedAt: 110},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	if err := st.ResetWebsiteData(ctx, w.ID); err != nil {
		t.Fatalf("ResetWebsiteData: %v", err)
	}
	n, err := st.CountEvents(ctx, w.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != 0 {
		t.Errorf("events after reset = %d, want 0", n)
	}

	var sessionsLeft int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM session WHERE website_id = ?`, w.ID).Scan(&sessionsLeft); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessionsLeft != 0 {
		t.Errorf("sessions after reset = %d, want 0", sessionsLeft)
	}

	// The website itself must survive.
	if _, err := st.GetWebsite(ctx, w.ID); err != nil {
		t.Errorf("GetWebsite after reset: %v", err)
	}
}

func TestWebsiteRecycleBinAndPurge(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	w, err := st.CreateWebsite(ctx, "Recycled", "recycled.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	sessions := []Session{{ID: "s1", WebsiteID: w.ID, CreatedAt: 100}}
	events := []Event{
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", URLPath: "/", CreatedAt: 100},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", URLPath: "/pricing", CreatedAt: 110},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := st.CreateAPIToken(ctx, APIToken{
		ID: "tok-1", Name: "scoped", TokenHash: strings.Repeat("a", 64),
		TokenPrefix: "trickle_ro_aaa", WebsiteID: w.ID, CreatedAt: 100,
	}); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if _, err := st.CreateShareLink(ctx, ShareLinkInput{
		WebsiteID: w.ID, Name: "share", TokenHash: strings.Repeat("b", 64),
		TokenPrefix: "trickle_sh_bbb",
	}); err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}

	if _, err := st.RestoreWebsite(ctx, w.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RestoreWebsite live = %v, want ErrNotFound", err)
	}
	if _, err := st.PurgeWebsite(ctx, w.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PurgeWebsite live = %v, want ErrNotFound", err)
	}

	if err := st.SoftDeleteWebsite(ctx, w.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	deleted, err := st.ListDeletedWebsites(ctx)
	if err != nil {
		t.Fatalf("ListDeletedWebsites: %v", err)
	}
	if len(deleted) != 1 || deleted[0].ID != w.ID || deleted[0].DeletedAt == nil {
		t.Fatalf("deleted websites = %+v, want the soft-deleted site", deleted)
	}
	if n, err := st.CountEvents(ctx, w.ID); err != nil || n != 2 {
		t.Fatalf("events while soft-deleted = %d, %v; want 2", n, err)
	}

	restored, err := st.RestoreWebsite(ctx, w.ID)
	if err != nil {
		t.Fatalf("RestoreWebsite: %v", err)
	}
	if restored.ID != w.ID || restored.DeletedAt != nil {
		t.Fatalf("restored website = %+v", restored)
	}
	if deleted, err := st.ListDeletedWebsites(ctx); err != nil || len(deleted) != 0 {
		t.Fatalf("deleted websites after restore = %+v, %v", deleted, err)
	}
	if n, err := st.CountEvents(ctx, w.ID); err != nil || n != 2 {
		t.Fatalf("events after restore = %d, %v; want 2", n, err)
	}

	if err := st.SoftDeleteWebsite(ctx, w.ID); err != nil {
		t.Fatalf("second SoftDeleteWebsite: %v", err)
	}
	result, err := st.PurgeWebsite(ctx, w.ID)
	if err != nil {
		t.Fatalf("PurgeWebsite: %v", err)
	}
	if result.EventsDeleted != 2 || result.SessionsDeleted != 1 || result.TokensDeleted != 1 {
		t.Fatalf("purge result = %+v, want 2 events, 1 session, 1 token", result)
	}
	if _, err := st.GetWebsite(ctx, w.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetWebsite after purge = %v, want ErrNotFound", err)
	}
	if n, err := st.CountEvents(ctx, w.ID); err != nil || n != 0 {
		t.Fatalf("events after purge = %d, %v; want 0", n, err)
	}
	var leftover int
	for _, table := range []string{"session", "share_link", "api_token", "website"} {
		var n int
		if err := st.Writer().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE website_id = ?", w.ID).Scan(&n); err == nil {
			leftover += n
		}
	}
	if leftover != 0 {
		t.Fatalf("leftover related rows after purge = %d", leftover)
	}
	if err := st.ReclaimSpace(ctx); err != nil {
		t.Fatalf("ReclaimSpace: %v", err)
	}
}
