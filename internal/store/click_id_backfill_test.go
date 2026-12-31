package store

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWriteClickIDsEntryAttribution(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	sessions := []Session{{ID: "s1", WebsiteID: w.ID}}
	events := []Event{
		{
			WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 100, URLPath: "/landing",
			Gclid: "G1", Fbclid: "F1", Msclkid: "M1", Ttclid: "T1", LiFatID: "L1", Twclid: "W1",
		},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 101, URLPath: "/pricing"},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v2", CreatedAt: 200, URLPath: "/direct"},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := st.InsertEvent(ctx, Event{
		WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 102, URLPath: "/later",
	}); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}

	type eventRow struct {
		visit, path                        string
		gclid, fbclid, msclkid, ttclid     string
		liFatID, twclid                    string
		egclid, efbclid, emsclkid, ettclid string
		eliFatID, etwclid                  string
	}
	rows, err := st.Reader().QueryContext(ctx,
		`SELECT visit_id, url_path,
		        gclid, fbclid, msclkid, ttclid, li_fat_id, twclid,
		        entry_gclid, entry_fbclid, entry_msclkid, entry_ttclid, entry_li_fat_id, entry_twclid
		 FROM event WHERE website_id = ? ORDER BY created_at, id`, w.ID)
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	defer rows.Close()

	var got []eventRow
	for rows.Next() {
		var r eventRow
		if err := rows.Scan(&r.visit, &r.path,
			&r.gclid, &r.fbclid, &r.msclkid, &r.ttclid, &r.liFatID, &r.twclid,
			&r.egclid, &r.efbclid, &r.emsclkid, &r.ettclid, &r.eliFatID, &r.etwclid); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	want := []eventRow{
		{"v1", "/landing", "G1", "F1", "M1", "T1", "L1", "W1", "G1", "F1", "M1", "T1", "L1", "W1"},
		{"v1", "/pricing", "", "", "", "", "", "", "G1", "F1", "M1", "T1", "L1", "W1"},
		{"v1", "/later", "", "", "", "", "", "", "G1", "F1", "M1", "T1", "L1", "W1"},
		{"v2", "/direct", "", "", "", "", "", "", "", "", "", "", "", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("events = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	var vsGclid, vsFbclid, vsMsclkid, vsTtclid, vsLiFatID, vsTwclid string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT gclid, fbclid, msclkid, ttclid, li_fat_id, twclid
		 FROM visit_source WHERE website_id = ? AND visit_id = 'v1'`, w.ID,
	).Scan(&vsGclid, &vsFbclid, &vsMsclkid, &vsTtclid, &vsLiFatID, &vsTwclid); err != nil {
		t.Fatalf("query visit_source: %v", err)
	}
	if vsGclid != "G1" || vsFbclid != "F1" || vsMsclkid != "M1" ||
		vsTtclid != "T1" || vsLiFatID != "L1" || vsTwclid != "W1" {
		t.Fatalf("visit_source click ids = %q/%q/%q/%q/%q/%q", vsGclid, vsFbclid, vsMsclkid, vsTtclid, vsLiFatID, vsTwclid)
	}

	listed, err := st.ListEvents(ctx, w.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	var landing *Event
	for i := range listed {
		if listed[i].URLPath == "/landing" {
			landing = &listed[i]
			break
		}
	}
	if landing == nil {
		t.Fatal("landing event not listed")
	}
	if landing.Gclid != "G1" || landing.Fbclid != "F1" || landing.Msclkid != "M1" ||
		landing.Ttclid != "T1" || landing.LiFatID != "L1" || landing.Twclid != "W1" {
		t.Fatalf("listed click ids = %+v", landing)
	}
}

func TestClickIDMigrationBackfillAndRollback(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, false)
	if err := initGoose(); err != nil {
		t.Fatalf("initGoose: %v", err)
	}
	if err := goose.UpToContext(ctx, st.Writer(), ".", 18); err != nil {
		t.Fatalf("migrate to 18: %v", err)
	}
	w := mustWebsite(t, st)

	insert := func(visitID, path string, createdAt int64, urlQuery string) {
		t.Helper()
		if _, err := st.Writer().ExecContext(ctx,
			`INSERT INTO event (website_id, session_id, visit_id, created_at, event_type, url_path, url_query)
			 VALUES (?, 's1', ?, ?, 1, ?, ?)`,
			w.ID, visitID, createdAt, path, urlQuery); err != nil {
			t.Fatalf("insert old event: %v", err)
		}
	}
	insert("v1", "/landing", 100, "gclid=G1&fbclid=F1&msclkid=M1&ttclid=T1&li_fat_id=L1&twclid=W1&utm_source=x")
	insert("v1", "/pricing", 101, "")
	insert("v2", "/stripped", 200, "")
	insert("v2", "/stripped-next", 201, "")
	insert("v3", "/redacted", 300, "token=redacted&fbclid=F2")
	insert("v4", "/existing", 350, "gclid=G4&twclid=W4")
	insert("v4", "/existing-next", 351, "")
	// A visit_source row already exists for v4 (created by migration 13/17)
	// and must be preserved and extended with entry click IDs.
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO visit_source (website_id, visit_id, referrer_domain, referrer_path, created_at)
		 VALUES (?, 'v4', 'news.example', '/item', 350)`, w.ID); err != nil {
		t.Fatalf("insert existing visit_source: %v", err)
	}

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	type eventRow struct {
		visit, path                        string
		gclid, fbclid, msclkid, ttclid     string
		liFatID, twclid                    string
		egclid, efbclid, emsclkid, ettclid string
		eliFatID, etwclid                  string
	}
	rows, err := st.Reader().QueryContext(ctx,
		`SELECT visit_id, url_path,
		        gclid, fbclid, msclkid, ttclid, li_fat_id, twclid,
		        entry_gclid, entry_fbclid, entry_msclkid, entry_ttclid, entry_li_fat_id, entry_twclid
		 FROM event WHERE website_id = ? ORDER BY created_at, id`, w.ID)
	if err != nil {
		t.Fatalf("query migrated events: %v", err)
	}
	var got []eventRow
	for rows.Next() {
		var r eventRow
		if err := rows.Scan(&r.visit, &r.path,
			&r.gclid, &r.fbclid, &r.msclkid, &r.ttclid, &r.liFatID, &r.twclid,
			&r.egclid, &r.efbclid, &r.emsclkid, &r.ettclid, &r.eliFatID, &r.etwclid); err != nil {
			rows.Close()
			t.Fatalf("scan migrated event: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("migrated rows: %v", err)
	}
	rows.Close()
	want := []eventRow{
		{"v1", "/landing", "G1", "F1", "M1", "T1", "L1", "W1", "G1", "F1", "M1", "T1", "L1", "W1"},
		{"v1", "/pricing", "", "", "", "", "", "", "G1", "F1", "M1", "T1", "L1", "W1"},
		{"v2", "/stripped", "", "", "", "", "", "", "", "", "", "", "", ""},
		{"v2", "/stripped-next", "", "", "", "", "", "", "", "", "", "", "", ""},
		{"v3", "/redacted", "", "F2", "", "", "", "", "", "F2", "", "", "", ""},
		{"v4", "/existing", "G4", "", "", "", "", "W4", "G4", "", "", "", "", "W4"},
		{"v4", "/existing-next", "", "", "", "", "", "", "G4", "", "", "", "", "W4"},
	}
	if len(got) != len(want) {
		t.Fatalf("migrated events = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	checkVS := func(visitID, domain, gclid, fbclid, msclkid, ttclid, liFatID, twclid string) {
		t.Helper()
		var d, g, f, m, tt, li, ww string
		if err := st.Reader().QueryRowContext(ctx,
			`SELECT referrer_domain, gclid, fbclid, msclkid, ttclid, li_fat_id, twclid
			 FROM visit_source WHERE website_id = ? AND visit_id = ?`, w.ID, visitID,
		).Scan(&d, &g, &f, &m, &tt, &li, &ww); err != nil {
			t.Fatalf("visit_source %s: %v", visitID, err)
		}
		if d != domain || g != gclid || f != fbclid || m != msclkid || tt != ttclid || li != liFatID || ww != twclid {
			t.Fatalf("visit_source %s = %q %q/%q/%q/%q/%q/%q, want %q %q/%q/%q/%q/%q/%q",
				visitID, d, g, f, m, tt, li, ww,
				domain, gclid, fbclid, msclkid, ttclid, liFatID, twclid)
		}
	}
	checkVS("v1", "", "G1", "F1", "M1", "T1", "L1", "W1")
	checkVS("v2", "", "", "", "", "", "", "")
	checkVS("v3", "", "", "F2", "", "", "", "")
	checkVS("v4", "news.example", "G4", "", "", "", "", "W4")

	var markers int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM click_id_backfill WHERE id = 1`).Scan(&markers); err != nil {
		t.Fatalf("click id marker: %v", err)
	}
	if markers != 1 {
		t.Fatalf("click id markers = %d, want 1", markers)
	}

	// Rolling back removes the added columns and marker table cleanly.
	if err := goose.DownToContext(ctx, st.Writer(), ".", 18); err != nil {
		t.Fatalf("migrate down to 18: %v", err)
	}
	var eventClickCols, visitClickCols int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('event')
		 WHERE name IN ('gclid','fbclid','msclkid','ttclid','li_fat_id','twclid',
		                'entry_gclid','entry_fbclid','entry_msclkid','entry_ttclid','entry_li_fat_id','entry_twclid')`,
	).Scan(&eventClickCols); err != nil {
		t.Fatalf("pragma event: %v", err)
	}
	if eventClickCols != 0 {
		t.Fatalf("event click columns still exist after rollback: %d", eventClickCols)
	}
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('visit_source')
		 WHERE name IN ('gclid','fbclid','msclkid','ttclid','li_fat_id','twclid')`,
	).Scan(&visitClickCols); err != nil {
		t.Fatalf("pragma visit_source: %v", err)
	}
	if visitClickCols != 0 {
		t.Fatalf("visit_source click columns still exist after rollback: %d", visitClickCols)
	}
	if tableExists(t, st, "click_id_backfill") {
		t.Fatal("click_id_backfill table still exists after rollback")
	}
}

func TestClickIDBackfillPreservesExistingValuesAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, false)
	if err := initGoose(); err != nil {
		t.Fatalf("initGoose: %v", err)
	}
	if err := goose.UpToContext(ctx, st.Writer(), ".", 19); err != nil {
		t.Fatalf("migrate to 19: %v", err)
	}
	w := mustWebsite(t, st)

	// Raw gclid already set to EXISTING while url_query contains NEW; the
	// backfill must keep EXISTING. fbclid is empty and filled from url_query.
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO event (website_id, session_id, visit_id, created_at, event_type, url_path, url_query, gclid)
		 VALUES (?, 's1', 'v1', 100, 1, '/a', 'gclid=NEW&fbclid=NEWF', 'EXISTING')`, w.ID); err != nil {
		t.Fatalf("insert event 1: %v", err)
	}
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO event (website_id, session_id, visit_id, created_at, event_type, url_path, url_query)
		 VALUES (?, 's1', 'v1', 101, 1, '/b', 'gclid=IGNORED')`, w.ID); err != nil {
		t.Fatalf("insert event 2: %v", err)
	}
	// The existing visit_source row already has its gclid; backfill must keep
	// it while filling the still-empty fbclid.
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO visit_source (website_id, visit_id, created_at, gclid)
		 VALUES (?, 'v1', 100, 'VS_EXISTING')`, w.ID); err != nil {
		t.Fatalf("insert visit_source: %v", err)
	}

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	readEvent := func(path string) (rawG, rawF, entryG, entryF string) {
		t.Helper()
		if err := st.Reader().QueryRowContext(ctx,
			`SELECT gclid, fbclid, entry_gclid, entry_fbclid
			 FROM event WHERE website_id = ? AND url_path = ?`, w.ID, path,
		).Scan(&rawG, &rawF, &entryG, &entryF); err != nil {
			t.Fatalf("read event %s: %v", path, err)
		}
		return
	}
	if rawG, rawF, entryG, entryF := readEvent("/a"); rawG != "EXISTING" || rawF != "NEWF" || entryG != "VS_EXISTING" || entryF != "NEWF" {
		t.Fatalf("event /a = raw %q/%q entry %q/%q, want EXISTING/NEWF VS_EXISTING/NEWF", rawG, rawF, entryG, entryF)
	}
	if rawG, rawF, entryG, entryF := readEvent("/b"); rawG != "IGNORED" || rawF != "" || entryG != "VS_EXISTING" || entryF != "NEWF" {
		t.Fatalf("event /b = raw %q/%q entry %q/%q, want IGNORED/'' VS_EXISTING/NEWF", rawG, rawF, entryG, entryF)
	}

	// While the marker exists the backfill is a no-op even for rows with
	// unparsed url_query.
	if _, err := st.Writer().ExecContext(ctx,
		`INSERT INTO event (website_id, session_id, visit_id, created_at, event_type, url_path, url_query)
		 VALUES (?, 's1', 'v2', 200, 1, '/late', 'gclid=LATE')`, w.ID); err != nil {
		t.Fatalf("insert late event: %v", err)
	}
	if err := st.backfillClickIDs(ctx); err != nil {
		t.Fatalf("backfillClickIDs with marker: %v", err)
	}
	if rawG, _, _, _ := readEvent("/late"); rawG != "" {
		t.Fatalf("late event gclid = %q, want empty while marker is set", rawG)
	}

	// Clearing the marker lets a rerun fill only empty values; existing
	// values stay untouched.
	if _, err := st.Writer().ExecContext(ctx, `DELETE FROM click_id_backfill`); err != nil {
		t.Fatalf("clear marker: %v", err)
	}
	if err := st.backfillClickIDs(ctx); err != nil {
		t.Fatalf("backfillClickIDs rerun: %v", err)
	}
	if rawG, _, entryG, _ := readEvent("/late"); rawG != "LATE" || entryG != "LATE" {
		t.Fatalf("late event = raw %q entry %q, want LATE/LATE", rawG, entryG)
	}
	if rawG, rawF, entryG, entryF := readEvent("/a"); rawG != "EXISTING" || rawF != "NEWF" || entryG != "VS_EXISTING" || entryF != "NEWF" {
		t.Fatalf("event /a after rerun = raw %q/%q entry %q/%q", rawG, rawF, entryG, entryF)
	}
	var vsGclid string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT gclid FROM visit_source WHERE website_id = ? AND visit_id = 'v1'`, w.ID).Scan(&vsGclid); err != nil {
		t.Fatalf("read visit_source: %v", err)
	}
	if vsGclid != "VS_EXISTING" {
		t.Fatalf("visit_source v1 gclid = %q, want VS_EXISTING", vsGclid)
	}
}
