package collect

import (
	"context"
	"testing"
	"time"
)

func TestAIMarkersDerivedFromOriginalURLUnderStrip(t *testing.T) {
	env := newTestEnv(t)
	env.col = New(env.st, env.ing, nil, Options{
		Secret:       []byte("test-secret"),
		SaltRotation: "month",
		Now:          func() time.Time { return env.now },
		QueryParams:  QueryParamsStrip,
	})
	ctx := context.Background()

	cases := []struct {
		url      string
		referrer string
		ip       string
		provider string
		channel  string
		detect   string
		entryUTM string
	}{
		{"https://example.com/pricing?utm_source=chatgpt.com&token=secret", "https://chatgpt.com/c/1", "203.0.113.1", "ChatGPT", "AI assistant", "referrer_utm", "chatgpt.com"},
		{"https://example.com/goog?googsrc=ai-uk&token=secret", "https://google.com/", "203.0.113.2", "Google", "AI search", "google_tag", ""},
		{"https://example.com/ad?oppref=abc&token=secret", "", "203.0.113.3", "ChatGPT", "Paid AI", "ad_reference", ""},
		{"https://example.com/utm?utm_source=perplexity.ai&token=secret", "", "203.0.113.4", "Perplexity", "AI assistant", "utm_source", "perplexity.ai"},
	}
	for _, tc := range cases {
		client := testClient()
		client.IP = tc.ip
		if _, err := env.col.Handle(ctx, env.pageview(tc.url, tc.referrer), client); err != nil {
			t.Fatalf("Handle(%s): %v", tc.url, err)
		}
	}
	waitEvents(t, env.st, env.site.ID, int64(len(cases)))

	rows, err := env.st.Reader().QueryContext(ctx,
		`SELECT url_query, ai_provider, ai_channel, ai_detection, entry_utm_source
		 FROM event WHERE website_id = ? ORDER BY id`, env.site.ID)
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	defer rows.Close()
	index := 0
	for rows.Next() {
		var query, provider, channel, detection, entryUTM string
		if err := rows.Scan(&query, &provider, &channel, &detection, &entryUTM); err != nil {
			t.Fatalf("scan: %v", err)
		}
		caseData := cases[index]
		index++
		if query != "" {
			t.Errorf("case %d url_query = %q, want empty under strip", index, query)
		}
		if provider != caseData.provider || channel != caseData.channel || detection != caseData.detect {
			t.Errorf("case %d AI = %q/%q/%q, want %q/%q/%q", index, provider, channel, detection, caseData.provider, caseData.channel, caseData.detect)
		}
		if entryUTM != caseData.entryUTM {
			t.Errorf("case %d entry_utm_source = %q, want %q", index, entryUTM, caseData.entryUTM)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if index != len(cases) {
		t.Fatalf("events = %d, want %d", index, len(cases))
	}

	var leaked int
	if err := env.st.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM event WHERE url_query LIKE '%secret%'`).Scan(&leaked); err != nil {
		t.Fatalf("leak check: %v", err)
	}
	if leaked != 0 {
		t.Fatalf("stripped secret leaked into %d events", leaked)
	}
}
