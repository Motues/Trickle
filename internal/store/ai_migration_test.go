package store

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestAITrafficMigrationBackfillAndRollback(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, false)
	if err := initGoose(); err != nil {
		t.Fatalf("initGoose: %v", err)
	}
	if err := goose.UpToContext(ctx, st.Writer(), ".", 16); err != nil {
		t.Fatalf("migrate to 16: %v", err)
	}
	w := mustWebsite(t, st)

	insert := func(visitID, path string, createdAt int64, ref, utmSource, utmMedium, urlQuery string) {
		t.Helper()
		if _, err := st.Writer().ExecContext(ctx,
			`INSERT INTO event (website_id, session_id, visit_id, created_at, event_type, url_path,
			 referrer_domain, referrer_path, utm_source, utm_medium, url_query)
			 VALUES (?, 's1', ?, ?, 1, ?, ?, '', ?, ?, ?)`,
			w.ID, visitID, createdAt, path, ref, utmSource, utmMedium, urlQuery); err != nil {
			t.Fatalf("insert old event: %v", err)
		}
	}
	insert("v1", "/chatgpt", 100, "chatgpt.com", "chatgpt.com", "", "utm_source=chatgpt.com&oppref=ad")
	insert("v1", "/chatgpt-next", 101, "", "", "", "")
	insert("v2", "/google-ai", 200, "google.com", "", "", "googsrc=ai-uk&token=secret")
	insert("v3", "/direct", 300, "", "", "", "token=secret")
	insert("v4", "/perplexity", 400, "", "perplexity.ai", "", "")

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate to latest: %v", err)
	}

	rows, err := st.Reader().QueryContext(ctx,
		`SELECT visit_id, url_path, entry_utm_source, ai_provider, ai_channel, ai_detection
		 FROM event WHERE website_id = ? ORDER BY created_at, id`, w.ID)
	if err != nil {
		t.Fatalf("query migrated events: %v", err)
	}
	type row struct{ visit, path, utm, provider, channel, detection string }
	want := []row{
		{"v1", "/chatgpt", "chatgpt.com", "ChatGPT", "AI assistant", "referrer_utm"},
		{"v1", "/chatgpt-next", "chatgpt.com", "ChatGPT", "AI assistant", "referrer_utm"},
		{"v2", "/google-ai", "", "Google", "AI search", "google_tag"},
		{"v3", "/direct", "", "", "", ""},
		{"v4", "/perplexity", "perplexity.ai", "Perplexity", "AI assistant", "utm_source"},
	}
	i := 0
	for rows.Next() {
		var got row
		if err := rows.Scan(&got.visit, &got.path, &got.utm, &got.provider, &got.channel, &got.detection); err != nil {
			rows.Close()
			t.Fatalf("scan migrated event: %v", err)
		}
		if i >= len(want) || got != want[i] {
			rows.Close()
			t.Fatalf("row %d = %+v, want %+v", i, got, want[i])
		}
		i++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("migrated rows: %v", err)
	}
	rows.Close()
	if i != len(want) {
		t.Fatalf("migrated events = %d, want %d", i, len(want))
	}

	var visitSources int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM visit_source WHERE website_id = ?`, w.ID).Scan(&visitSources); err != nil {
		t.Fatalf("count visit_source: %v", err)
	}
	if visitSources != 4 {
		t.Fatalf("visit_source rows = %d, want 4", visitSources)
	}
	var markers int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM attribution_backfill WHERE id = 1`).Scan(&markers); err != nil {
		t.Fatalf("backfill marker: %v", err)
	}
	if markers != 1 {
		t.Fatalf("backfill markers = %d, want 1", markers)
	}

	// Rolling back removes the added columns, table and index cleanly.
	if err := goose.DownToContext(ctx, st.Writer(), ".", 16); err != nil {
		t.Fatalf("migrate down to 16: %v", err)
	}
	var aiColumns int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('event') WHERE name IN ('ai_provider','ai_channel','ai_detection')`).Scan(&aiColumns); err != nil {
		t.Fatalf("pragma table_info: %v", err)
	}
	if aiColumns != 0 {
		t.Fatalf("AI event columns still exist after rollback: %d", aiColumns)
	}
	if tableExists(t, st, "attribution_backfill") {
		t.Fatal("attribution_backfill table still exists after rollback")
	}
}
