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
		Gclid:          "=cmd",
		Fbclid:         "+1",
		Msclkid:        "@SUM(A1)",
		Ttclid:         "-2+2",
		LiFatID:        "  =cmd",
		Twclid:         "plain-id",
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
	// The appended raw click ID columns are neutralised the same way.
	for _, idx := range []int{20, 21, 22, 23, 24} {
		if !strings.HasPrefix(row[idx], "'") {
			t.Errorf("click id column %d = %q, want a leading apostrophe", idx, row[idx])
		}
	}
	if row[25] != "plain-id" {
		t.Errorf("twclid = %q, want plain-id", row[25])
	}
}

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"/page":        "/page",
		"=cmd":         "'=cmd",
		"+1":           "'+1",
		"-1":           "-1",
		"-3.14":        "-3.14",
		"-1e-3":        "-1e-3",
		"-1+1":         "'-1+1",
		"-\tcmd":       "'-\tcmd",
		"@SUM(A1)":     "'@SUM(A1)",
		"  =cmd":       "'  =cmd",
		" \t+1":        "' \t+1",
		"\n=cmd":       "'\n=cmd",
		"\u00a0@SUM":   "'\u00a0@SUM",
		"\u3000=cmd":   "'\u3000=cmd",
		"\ufeff=cmd":   "'\ufeff=cmd",
		"\u200b=cmd":   "'\u200b=cmd",
		"\ttab":        "'\ttab",
		"\rcr":         "'\rcr",
		" -1":          " -1",
		"2026-01-02":   "2026-01-02",
		"plain value":  "plain value",
		"多行\n文本":       "多行\n文本",
		"emoji 😀 text": "emoji 😀 text",
		"中文 = 测试":      "中文 = 测试",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
