package store

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestSourceAttributionMigrationBackfill(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, false)
	if err := initGoose(); err != nil {
		t.Fatalf("initGoose: %v", err)
	}
	if err := goose.UpToContext(ctx, st.Writer(), ".", 12); err != nil {
		t.Fatalf("migrate to 12: %v", err)
	}

	w := mustWebsite(t, st)
	events := []struct {
		visit, path, refDomain, refPath string
		createdAt                       int64
	}{
		{"v1", "/landing", "google.com", "/search", 100},
		{"v1", "/pricing", "", "", 101},
		{"v1", "/docs", "", "", 102},
		{"v2", "/direct", "", "", 200},
	}
	for _, e := range events {
		if _, err := st.Writer().ExecContext(ctx,
			`INSERT INTO event (website_id, session_id, visit_id, created_at, event_type, url_path, referrer_domain, referrer_path)
			 VALUES (?, 's1', ?, ?, 1, ?, ?, ?)`,
			w.ID, e.visit, e.createdAt, e.path, e.refDomain, e.refPath,
		); err != nil {
			t.Fatalf("insert old event: %v", err)
		}
	}

	if err := goose.UpContext(ctx, st.Writer(), "."); err != nil {
		t.Fatalf("migrate to latest: %v", err)
	}

	rows, err := st.Writer().QueryContext(ctx,
		`SELECT visit_id, url_path, entry_referrer_domain, entry_referrer_path
		 FROM event WHERE website_id = ? ORDER BY created_at`, w.ID)
	if err != nil {
		t.Fatalf("query migrated events: %v", err)
	}
	defer rows.Close()
	type wantRow struct{ visit, path, domain, refPath string }
	want := []wantRow{
		{"v1", "/landing", "google.com", "/search"},
		{"v1", "/pricing", "google.com", "/search"},
		{"v1", "/docs", "google.com", "/search"},
		{"v2", "/direct", "", ""},
	}
	i := 0
	for rows.Next() {
		var visit, path, domain, refPath string
		if err := rows.Scan(&visit, &path, &domain, &refPath); err != nil {
			t.Fatalf("scan migrated event: %v", err)
		}
		if i >= len(want) {
			t.Fatalf("unexpected extra event %s %s", visit, path)
		}
		if (wantRow{visit, path, domain, refPath}) != want[i] {
			t.Fatalf("row %d = %s/%s %s %s, want %+v", i, visit, path, domain, refPath, want[i])
		}
		i++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("migrated event rows: %v", err)
	}
	if i != len(want) {
		t.Fatalf("migrated events = %d, want %d", i, len(want))
	}

	// Rolling the migration back must remove the attribution schema cleanly.
	if err := goose.DownToContext(ctx, st.Writer(), ".", 12); err != nil {
		t.Fatalf("migrate down to 12: %v", err)
	}
	var tableCount int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'visit_source'`,
	).Scan(&tableCount); err != nil {
		t.Fatalf("check visit_source: %v", err)
	}
	if tableCount != 0 {
		t.Fatal("visit_source table still exists after rollback")
	}
}
