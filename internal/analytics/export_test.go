package analytics

import (
	"bytes"
	"context"
	"encoding/csv"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// TestExportNeutralizesFormulaCells covers spreadsheet formula injection: page
// titles, query strings, referrer domains, event names, tags and languages are
// all attacker-controlled, and a cell starting with =, +, - or @ is evaluated
// as a formula by Excel and Google Sheets.
func TestExportNeutralizesFormulaCells(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "export.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Export", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	created := now.Unix()
	sessions := []store.Session{{ID: "s1", WebsiteID: site.ID, Language: "=1+1", CreatedAt: created}}
	events := []store.Event{{
		WebsiteID:      site.ID,
		SessionID:      "s1",
		VisitID:        "v1",
		CreatedAt:      created,
		EventType:      store.EventTypePageView,
		URLPath:        "/=/cmd|calc",
		URLQuery:       "=cmd",
		PageTitle:      `=HYPERLINK("http://evil.example","click")`,
		ReferrerDomain: "=evil.example",
		EventName:      "=cmd",
		Tag:            "@sum",
		Props:          `{"x":"=1+1"}`,
	}}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	svc := New(st, Options{Now: func() time.Time { return now }, Logger: newTestLogger()})
	var buf bytes.Buffer
	q := Query{
		WebsiteID: site.ID,
		Start:     created - 60,
		End:       created + 60,
		Unit:      UnitDay,
		Loc:       time.UTC,
	}
	if err := svc.Export(ctx, q, ExportQuery{}, &buf); err != nil {
		t.Fatalf("Export: %v", err)
	}

	body := strings.TrimPrefix(buf.String(), "\uFEFF")
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("rows = %d, want 2 (header + one event)", len(records))
	}

	row := records[1]
	// url_query, page_title, referrer_domain, language, event_name, tag.
	for _, idx := range []int{3, 4, 5, 13, 15, 16} {
		if !strings.HasPrefix(row[idx], "'") {
			t.Errorf("column %d = %q, want a leading apostrophe", idx, row[idx])
		}
	}
	// Normal paths must not be mangled.
	if row[2] != "/=/cmd|calc" {
		t.Errorf("url_path = %q, want it unchanged", row[2])
	}
}

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"/page":       "/page",
		"=cmd":        "'=cmd",
		"+1":          "'+1",
		"-1":          "'-1",
		"@SUM(A1)":    "'@SUM(A1)",
		"\ttab":       "'\ttab",
		"\rcr":        "'\rcr",
		"plain value": "plain value",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
