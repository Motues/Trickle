package store

import (
	"context"
	"errors"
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
