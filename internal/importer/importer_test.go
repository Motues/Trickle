package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func newImportStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "import.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func writeExportFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	return path
}

func TestUmamiExportDryRunImportAutoCreateAndDedup(t *testing.T) {
	st := newImportStore(t)
	ctx := context.Background()
	existing, err := st.CreateWebsite(ctx, "Example", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	export := map[string]any{
		"websites": []any{
			map[string]any{"id": "u1", "name": "Example", "domain": "example.com", "timezone": "UTC"},
			map[string]any{"id": "u2", "name": "New Site", "domain": "new.example", "timezone": "Asia/Shanghai"},
		},
		"sessions": []any{
			map[string]any{
				"session_id": "s1", "website_id": "u1", "browser": "Chrome", "os": "Linux",
				"device": "desktop", "country": "CN", "created_at": 1700000000,
			},
		},
		"events": []any{
			map[string]any{
				"event_id": 101, "website_id": "u1", "session_id": "s1", "visit_id": "v1",
				"created_at": 1700000000, "url_path": "/pricing?plan=pro", "page_title": "Pricing",
				"hostname": "example.com", "referrer_domain": "google.com", "utm_source": "news",
				"event_type": 1, "revenue": 10,
			},
			map[string]any{
				"event_id": 102, "website_id": "u1", "session_id": "s1", "visit_id": "v1",
				"created_at": 1700000060, "url_path": "/signup", "event_name": "signup",
				"event_type": 2, "props": map[string]any{"plan": "pro"},
			},
			map[string]any{
				"event_id": 103, "website_id": "u2", "session_id": "s2", "visit_id": "v2",
				"created_at": 1700000120, "url_path": "/", "event_name": "", "event_type": 1,
			},
			map[string]any{
				"event_id": 104, "website_id": "u1", "session_id": "s1", "url_path": "/no-time",
			},
		},
		"event_data": []any{
			map[string]any{"event_id": 102, "data_key": "source", "data_value": "hero"},
		},
	}
	raw, err := json.Marshal(export)
	if err != nil {
		t.Fatalf("marshal export: %v", err)
	}
	path := writeExportFile(t, t.TempDir(), "umami.json", string(raw))

	dry, err := Run(ctx, st, path, Options{Format: "auto", DryRun: true})
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if !dry.DryRun || dry.Events != 3 || dry.EventsInserted != 3 || dry.EventsDuplicate != 0 || dry.EventsSkipped != 1 {
		t.Fatalf("dry-run result = %+v", dry)
	}
	if dry.WebsitesMatched != 1 || len(dry.WebsitesCreated) != 1 || dry.WebsitesCreated[0] != "New Site" {
		t.Fatalf("dry-run websites = matched %d created %v", dry.WebsitesMatched, dry.WebsitesCreated)
	}
	hasMissingTime, hasUnmappedField := false, false
	for _, warning := range dry.Warnings {
		if warning.Code == "missing_timestamp" {
			hasMissingTime = true
		}
		if warning.Code == "unmapped_field" && strings.Contains(warning.Message, "revenue") {
			hasUnmappedField = true
		}
	}
	if !hasMissingTime || !hasUnmappedField {
		t.Fatalf("dry-run warnings = %+v", dry.Warnings)
	}
	if count, _ := st.CountEvents(ctx, existing.ID); count != 0 {
		t.Fatalf("dry-run wrote %d events", count)
	}
	sites, _ := st.ListWebsites(ctx)
	if len(sites) != 1 {
		t.Fatalf("dry-run created websites: %d", len(sites))
	}

	real, err := Run(ctx, st, path, Options{Format: "auto"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if real.EventsInserted != 3 || real.EventsDuplicate != 0 || real.EventsSkipped != 1 {
		t.Fatalf("import result = %+v", real)
	}
	if len(real.WebsitesCreated) != 1 || real.WebsitesCreated[0] != "New Site" {
		t.Fatalf("created websites = %v", real.WebsitesCreated)
	}
	if count, _ := st.CountEvents(ctx, existing.ID); count != 2 {
		t.Fatalf("example.com events = %d, want 2", count)
	}
	sites, _ = st.ListWebsites(ctx)
	if len(sites) != 2 {
		t.Fatalf("websites after import = %d, want 2", len(sites))
	}
	var created *store.Website
	for i := range sites {
		if sites[i].Domain == "new.example" {
			created = &sites[i]
		}
	}
	if created == nil || created.Timezone != "Asia/Shanghai" || created.Name != "New Site" {
		t.Fatalf("created website = %+v", created)
	}
	if count, _ := st.CountEvents(ctx, created.ID); count != 1 {
		t.Fatalf("new site events = %d, want 1", count)
	}

	events, err := st.ListEvents(ctx, existing.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("listed events = %d", len(events))
	}
	var pricing, signup *store.Event
	for i := range events {
		switch events[i].URLPath {
		case "/pricing":
			pricing = &events[i]
		case "/signup":
			signup = &events[i]
		}
	}
	if pricing == nil || pricing.URLQuery != "plan=pro" || pricing.UTMSource != "news" || pricing.ReferrerDomain != "google.com" {
		t.Fatalf("pricing event = %+v", pricing)
	}
	if signup == nil || signup.EventName != "signup" || signup.EventType != store.EventTypeCustom {
		t.Fatalf("signup event = %+v", signup)
	}
	var props map[string]any
	if err := json.Unmarshal([]byte(signup.Props), &props); err != nil {
		t.Fatalf("decode props: %v", err)
	}
	if props["plan"] != "pro" || props["source"] != "hero" {
		t.Fatalf("signup props = %#v", props)
	}
	var browser string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT browser FROM session WHERE id = ?`, signup.SessionID).Scan(&browser); err != nil {
		t.Fatalf("query session: %v", err)
	}
	if browser != "Chrome" {
		t.Fatalf("session browser = %q", browser)
	}

	// Rerunning the same file is idempotent. Without -import-restart the
	// checkpoint skips every record; with it the dedup key skips every event.
	resumed, err := Run(ctx, st, path, Options{Format: "auto"})
	if err != nil {
		t.Fatalf("resume run: %v", err)
	}
	if resumed.ResumedFrom != 4 || resumed.EventsInserted != 0 {
		t.Fatalf("resume result = %+v", resumed)
	}
	if count, _ := st.CountEvents(ctx, existing.ID); count != 2 {
		t.Fatalf("events after resume = %d, want 2", count)
	}

	restarted, err := Run(ctx, st, path, Options{Format: "auto", Restart: true})
	if err != nil {
		t.Fatalf("restart run: %v", err)
	}
	if restarted.EventsInserted != 0 || restarted.EventsDuplicate != 3 {
		t.Fatalf("restart result = %+v", restarted)
	}
	if count, _ := st.CountEvents(ctx, existing.ID); count != 2 {
		t.Fatalf("events after restart = %d, want 2", count)
	}
}

func TestPlausibleCSVImportAndPartialResume(t *testing.T) {
	st := newImportStore(t)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Example", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	csv := "timestamp,site_id,event_name,path,referrer,utm_source,browser,os,device,country_code,session_id,visitor_id,event_props\n" +
		"2024-01-15T12:00:00Z,example.com,pageview,/home,https://google.com/search,news,Chrome,Linux,Desktop,CN,psess1,visitor1,\n" +
		"2024-01-15T12:05:00Z,example.com,signup,/signup,,,Chrome,Linux,Desktop,CN,psess1,visitor1,\"{\"\"plan\"\":\"\"pro\"\"}\"\n" +
		"2024-01-15T12:10:00Z,example.com,pageview,/docs,,,Firefox,macOS,Desktop,US,psess2,visitor2,\n"
	path := writeExportFile(t, t.TempDir(), "plausible.csv", csv)

	dry, err := Run(ctx, st, path, Options{Format: "plausible", DryRun: true})
	if err != nil {
		t.Fatalf("dry-run CSV: %v", err)
	}
	if dry.Events != 3 || dry.EventsInserted != 3 || dry.Sessions != 2 {
		t.Fatalf("dry-run CSV result = %+v", dry)
	}

	// Simulate an interrupted import that committed the first record: save a
	// checkpoint with index 1 and the same source hash the importer computes.
	abs, _ := filepath.Abs(path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", abs, info.Size(), info.ModTime().UnixNano())))
	sourceHash := hex.EncodeToString(sum[:])
	pathSum := sha256.Sum256([]byte(abs))
	checkpointKey := "import:" + hex.EncodeToString(pathSum[:])[:16]
	if err := st.SaveImportCheckpoint(ctx, checkpointKey, sourceHash, 1); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	// First event exists already (as if committed before interruption).
	if _, err := st.ImportBatch(ctx, nil, []store.Event{{
		WebsiteID: site.ID, SessionID: "already", VisitID: "v", CreatedAt: time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC).Unix(),
		EventType: store.EventTypePageView, URLPath: "/home",
		SourceKey: "import:evt:example.com:row:0",
	}}); err != nil {
		t.Fatalf("seed first event: %v", err)
	}

	result, err := Run(ctx, st, path, Options{Format: "auto"})
	if err != nil {
		t.Fatalf("resume CSV: %v", err)
	}
	if result.ResumedFrom != 1 || result.EventsInserted != 2 || result.EventsDuplicate != 0 {
		t.Fatalf("resume CSV result = %+v", result)
	}
	if count, _ := st.CountEvents(ctx, site.ID); count != 3 {
		t.Fatalf("events after resume = %d, want 3", count)
	}
	var signup struct {
		EventName string
		Props     string
		UTMSource string
	}
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT event_name, props, utm_source FROM event WHERE url_path = '/signup'`).
		Scan(&signup.EventName, &signup.Props, &signup.UTMSource); err != nil {
		t.Fatalf("query signup: %v", err)
	}
	if signup.EventName != "signup" || signup.UTMSource != "" || !strings.Contains(signup.Props, "\"plan\":\"pro\"") {
		t.Fatalf("signup event = %+v", signup)
	}
	var session struct {
		Browser string
		Country string
	}
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT browser, country FROM session WHERE id != 'already' AND browser = 'Chrome'`).
		Scan(&session.Browser, &session.Country); err != nil {
		t.Fatalf("query session: %v", err)
	}
	if session.Browser != "Chrome" || session.Country != "CN" {
		t.Fatalf("session = %+v", session)
	}
}
