package collect

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestClickIDsDerivedFromOriginalURLUnderQueryPolicies(t *testing.T) {
	url := "https://example.com/landing?token=secret&gclid=G1&fbclid=F1&msclkid=M1&ttclid=T1&li_fat_id=L1&twclid=W1&utm_source=news"

	cases := []struct {
		name      string
		mode      string
		allowlist []string
		url       string
		wantQuery string
	}{
		{
			name:      "strip hides the whole query but keeps click ids",
			mode:      QueryParamsStrip,
			url:       url,
			wantQuery: "",
		},
		{
			name:      "redact with allowlist keeps click ids out of url_query",
			mode:      QueryParamsRedact,
			allowlist: []string{"utm_source"},
			url:       url,
			wantQuery: "utm_source=news",
		},
		{
			name:      "all with allowlist keeps click ids out of url_query",
			mode:      QueryParamsAll,
			allowlist: []string{"page"},
			url:       "https://example.com/landing?page=2&token=secret&gclid=G1&fbclid=F1&msclkid=M1&ttclid=T1&li_fat_id=L1&twclid=W1",
			wantQuery: "page=2",
		},
		{
			name:      "redact without allowlist keeps the existing query policy",
			mode:      QueryParamsRedact,
			url:       url,
			wantQuery: "token=redacted&gclid=G1&fbclid=F1&msclkid=M1&ttclid=T1&li_fat_id=L1&twclid=W1&utm_source=news",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newQueryPolicyTestEnv(t, tc.mode, tc.allowlist)
			ctx := context.Background()

			if _, err := env.col.Handle(ctx, env.pageview(tc.url, ""), testClient()); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			waitEvents(t, env.st, env.site.ID, 1)

			var (
				urlQuery string
				raw      [6]string
				entry    [6]string
				vs       [6]string
			)
			if err := env.st.Reader().QueryRowContext(ctx,
				`SELECT e.url_query,
				        e.gclid, e.fbclid, e.msclkid, e.ttclid, e.li_fat_id, e.twclid,
				        e.entry_gclid, e.entry_fbclid, e.entry_msclkid, e.entry_ttclid, e.entry_li_fat_id, e.entry_twclid,
				        vs.gclid, vs.fbclid, vs.msclkid, vs.ttclid, vs.li_fat_id, vs.twclid
				 FROM event e
				 LEFT JOIN visit_source vs
				   ON vs.website_id = e.website_id AND vs.visit_id = e.visit_id
				 WHERE e.website_id = ? ORDER BY e.id LIMIT 1`, env.site.ID,
			).Scan(
				&urlQuery,
				&raw[0], &raw[1], &raw[2], &raw[3], &raw[4], &raw[5],
				&entry[0], &entry[1], &entry[2], &entry[3], &entry[4], &entry[5],
				&vs[0], &vs[1], &vs[2], &vs[3], &vs[4], &vs[5],
			); err != nil {
				t.Fatalf("query event: %v", err)
			}
			if urlQuery != tc.wantQuery {
				t.Errorf("url_query = %q, want %q", urlQuery, tc.wantQuery)
			}
			want := [6]string{"G1", "F1", "M1", "T1", "L1", "W1"}
			if raw != want {
				t.Errorf("raw click ids = %v, want %v", raw, want)
			}
			if entry != want {
				t.Errorf("entry click ids = %v, want %v", entry, want)
			}
			if vs != want {
				t.Errorf("visit_source click ids = %v, want %v", vs, want)
			}

			var leaked int
			if err := env.st.Reader().QueryRowContext(ctx,
				`SELECT COUNT(*) FROM event WHERE url_query LIKE '%secret%'`).Scan(&leaked); err != nil {
				t.Fatalf("leak check: %v", err)
			}
			if leaked != 0 {
				t.Fatalf("secret leaked into %d url_query values", leaked)
			}
		})
	}
}

func TestClickIDEntryAttributionReachesNextVisitPageview(t *testing.T) {
	env := newQueryPolicyTestEnv(t, QueryParamsStrip, nil)
	ctx := context.Background()

	client := testClient()
	first, err := env.col.Handle(ctx,
		env.pageview("https://example.com/landing?gclid=G1&fbclid=F1&msclkid=M1&ttclid=T1&li_fat_id=L1&twclid=W1", ""),
		client)
	if err != nil {
		t.Fatalf("Handle first: %v", err)
	}
	env.now = env.now.Add(time.Second)
	client.CacheToken = first.Cache
	if _, err := env.col.Handle(ctx, env.pageview("https://example.com/pricing", ""), client); err != nil {
		t.Fatalf("Handle second: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 2)

	rows, err := env.st.Reader().QueryContext(ctx,
		`SELECT url_path, url_query,
		        gclid, fbclid, msclkid, ttclid, li_fat_id, twclid,
		        entry_gclid, entry_fbclid, entry_msclkid, entry_ttclid, entry_li_fat_id, entry_twclid
		 FROM event WHERE website_id = ? ORDER BY created_at, id`, env.site.ID)
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	defer rows.Close()

	wantEntry := [6]string{"G1", "F1", "M1", "T1", "L1", "W1"}
	index := 0
	for rows.Next() {
		var path, query string
		var raw, entry [6]string
		if err := rows.Scan(&path, &query,
			&raw[0], &raw[1], &raw[2], &raw[3], &raw[4], &raw[5],
			&entry[0], &entry[1], &entry[2], &entry[3], &entry[4], &entry[5]); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if query != "" {
			t.Errorf("event %d url_query = %q, want empty under strip", index, query)
		}
		if entry != wantEntry {
			t.Errorf("event %d entry click ids = %v, want %v", index, entry, wantEntry)
		}
		if index == 0 && raw != wantEntry {
			t.Errorf("landing raw click ids = %v, want %v", raw, wantEntry)
		}
		if index == 1 && raw != ([6]string{}) {
			t.Errorf("pricing raw click ids = %v, want empty", raw)
		}
		index++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if index != 2 {
		t.Fatalf("events = %d, want 2", index)
	}
}

func TestClickIDValuesTruncatedTo255(t *testing.T) {
	env := newQueryPolicyTestEnv(t, QueryParamsStrip, nil)
	ctx := context.Background()

	longG := strings.Repeat("g", 300)
	longF := strings.Repeat("f", 255)
	// 254 ASCII bytes followed by a 2-byte UTF-8 rune: truncation must stop
	// at the rune boundary instead of storing invalid UTF-8.
	boundary := strings.Repeat("m", 254) + "é"
	url := "https://example.com/landing?gclid=" + longG +
		"&fbclid=" + longF +
		"&msclkid=" + boundary +
		"&ttclid=tt" +
		"&li_fat_id=li" +
		"&twclid=tw"

	if _, err := env.col.Handle(ctx, env.pageview(url, ""), testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	events, err := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	e := events[0]
	if e.Gclid != strings.Repeat("g", 255) {
		t.Errorf("gclid length = %d, want 255", len(e.Gclid))
	}
	if e.Fbclid != strings.Repeat("f", 255) {
		t.Errorf("fbclid length = %d, want 255", len(e.Fbclid))
	}
	if e.Msclkid != strings.Repeat("m", 254) {
		t.Errorf("msclkid = %q (len %d), want 254 ascii bytes at rune boundary", e.Msclkid, len(e.Msclkid))
	}
	if e.Ttclid != "tt" || e.LiFatID != "li" || e.Twclid != "tw" {
		t.Errorf("short click ids = %q/%q/%q", e.Ttclid, e.LiFatID, e.Twclid)
	}

	var vsMsclkid, vsGclid string
	if err := env.st.Reader().QueryRowContext(ctx,
		`SELECT gclid, msclkid FROM visit_source WHERE website_id = ?`, env.site.ID,
	).Scan(&vsGclid, &vsMsclkid); err != nil {
		t.Fatalf("query visit_source: %v", err)
	}
	if len(vsGclid) != 255 || vsMsclkid != strings.Repeat("m", 254) {
		t.Errorf("visit_source click ids = %q (%d) / %q (%d)", vsGclid, len(vsGclid), vsMsclkid, len(vsMsclkid))
	}
}
