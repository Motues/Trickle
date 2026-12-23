package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStorageStats(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	stats, err := st.StorageStats(ctx)
	if err != nil {
		t.Fatalf("StorageStats(empty): %v", err)
	}
	if stats.Events != 0 || stats.Sessions != 0 || stats.OldestEventAt != 0 || stats.NewestEventAt != 0 {
		t.Fatalf("empty stats = %+v, want zero counts and times", stats)
	}
	if stats.DatabaseBytes <= 0 {
		t.Errorf("DatabaseBytes = %d, want > 0", stats.DatabaseBytes)
	}
	if stats.WALBytes < 0 {
		t.Errorf("WALBytes = %d, want >= 0", stats.WALBytes)
	}

	site, err := st.CreateWebsite(ctx, "stats", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	sessions := []Session{
		{ID: "s1", WebsiteID: site.ID, CreatedAt: 1000},
		{ID: "s2", WebsiteID: site.ID, CreatedAt: 2000},
	}
	events := []Event{
		{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1000},
		{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 5000},
		{WebsiteID: site.ID, SessionID: "s2", VisitID: "v2", CreatedAt: 3000},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	stats, err = st.StorageStats(ctx)
	if err != nil {
		t.Fatalf("StorageStats: %v", err)
	}
	if stats.Events != 3 || stats.Sessions != 2 {
		t.Errorf("counts = events %d sessions %d, want 3/2", stats.Events, stats.Sessions)
	}
	if stats.OldestEventAt != 1000 || stats.NewestEventAt != 5000 {
		t.Errorf("event times = %d..%d, want 1000..5000", stats.OldestEventAt, stats.NewestEventAt)
	}
}

func TestDeleteEventsBeforeIsBounded(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "batch", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	events := make([]Event, 0, 5)
	for i := 0; i < 5; i++ {
		events = append(events, Event{
			WebsiteID: site.ID, SessionID: "s", VisitID: "v", CreatedAt: int64(1000 + i), URLPath: "/",
		})
	}
	if err := st.WriteBatch(ctx, []Session{{ID: "s", WebsiteID: site.ID, CreatedAt: 1000}}, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	removed, err := st.DeleteEventsBefore(ctx, 5000, 2)
	if err != nil {
		t.Fatalf("DeleteEventsBefore: %v", err)
	}
	if removed != 2 {
		t.Fatalf("first batch removed = %d, want 2", removed)
	}
	removed, err = st.DeleteEventsBefore(ctx, 5000, 10)
	if err != nil {
		t.Fatalf("DeleteEventsBefore: %v", err)
	}
	if removed != 3 {
		t.Fatalf("second batch removed = %d, want 3", removed)
	}
	if n, err := st.CountEvents(ctx, site.ID); err != nil || n != 0 {
		t.Fatalf("remaining events = %d, %v; want 0", n, err)
	}

	if _, err := st.DeleteEventsBefore(ctx, 5000, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("DeleteEventsBefore(limit 0) error = %v, want ErrInvalid", err)
	}
	if _, err := st.DeleteSessionsBefore(ctx, 5000, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("DeleteSessionsBefore(limit 0) error = %v, want ErrInvalid", err)
	}
}

func TestDeleteSessionsBeforeKeepsSessionsWithNewerEvents(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "sessions", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	const cutoff = 5000
	sessions := []Session{
		{ID: "empty-old", WebsiteID: site.ID, CreatedAt: 1000},
		{ID: "event-old", WebsiteID: site.ID, CreatedAt: 1000},
		{ID: "event-new", WebsiteID: site.ID, CreatedAt: 1000},
		{ID: "recent", WebsiteID: site.ID, CreatedAt: 6000},
	}
	events := []Event{
		{WebsiteID: site.ID, SessionID: "event-old", VisitID: "v1", CreatedAt: 1000},
		{WebsiteID: site.ID, SessionID: "event-new", VisitID: "v2", CreatedAt: 9000},
		{WebsiteID: site.ID, SessionID: "recent", VisitID: "v3", CreatedAt: 6000},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	removed, err := st.DeleteEventsBefore(ctx, cutoff, 100)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteEventsBefore = %d, %v; want 1", removed, err)
	}
	removed, err = st.DeleteSessionsBefore(ctx, cutoff, 100)
	if err != nil {
		t.Fatalf("DeleteSessionsBefore: %v", err)
	}
	if removed != 2 {
		t.Fatalf("DeleteSessionsBefore removed = %d, want 2 (empty-old, event-old)", removed)
	}

	rows, err := st.Reader().QueryContext(ctx, `SELECT id FROM session ORDER BY id`)
	if err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	defer rows.Close()
	var left []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan session: %v", err)
		}
		left = append(left, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if strings.Join(left, ",") != "event-new,recent" {
		t.Fatalf("remaining sessions = %v, want event-new,recent", left)
	}
}

func TestReclaimSpaceShrinksDatabase(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "vacuum", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	const count = 300
	pad := strings.Repeat("x", 8*1024)
	sessions := make([]Session, 0, count)
	events := make([]Event, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("s-%d", i)
		sessions = append(sessions, Session{ID: id, WebsiteID: site.ID, CreatedAt: int64(1000 + i)})
		events = append(events, Event{
			WebsiteID: site.ID, SessionID: id, VisitID: id, CreatedAt: int64(1000 + i),
			Props: `{"pad":"` + pad + `"}`,
		})
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	checkpoint := func() {
		t.Helper()
		if _, err := st.Writer().ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatalf("checkpoint: %v", err)
		}
	}
	checkpoint()
	before, err := os.Stat(st.Path())
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	removed, err := st.DeleteEventsBefore(ctx, time.Now().Unix()+1, 5000)
	if err != nil || removed != count {
		t.Fatalf("DeleteEventsBefore = %d, %v; want %d", removed, err, count)
	}
	if err := st.ReclaimSpace(ctx); err != nil {
		t.Fatalf("ReclaimSpace: %v", err)
	}
	after, err := os.Stat(st.Path())
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if after.Size() >= before.Size() {
		t.Fatalf("database size = %d after VACUUM, want < %d before", after.Size(), before.Size())
	}
	if err := st.IntegrityCheck(ctx); err != nil {
		t.Fatalf("IntegrityCheck after vacuum: %v", err)
	}
}
