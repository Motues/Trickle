package analytics

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Motues/trickle/internal/store"
)

func TestTruncateStringKeepsUTF8Boundary(t *testing.T) {
	cases := []string{
		strings.Repeat("中文", 100),
		strings.Repeat("😀", 100),
		"a" + strings.Repeat("é", 200),
		strings.Repeat("中a", 150),
	}
	for _, in := range cases {
		for _, max := range []int{1, 2, 3, 5, 199, 200} {
			got := truncateString(in, max)
			if len(got) > max {
				t.Errorf("truncateString(%q, %d) len = %d", in, max, len(got))
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateString(%q, %d) produced invalid UTF-8: %q", in, max, got)
			}
			if !strings.HasPrefix(in, got) {
				t.Errorf("truncateString(%q, %d) is not a prefix", in, max)
			}
		}
	}
}

func TestMultibyteSearchDoesNotError(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	long := strings.Repeat("中文搜索😀", 100) // well over the 200-byte limit

	// Seed one event with a multi-byte path so a real Chinese search finds it.
	if err := d.st.WriteBatch(ctx, nil, []store.Event{{
		WebsiteID: d.site.ID,
		SessionID: "sA",
		VisitID:   "v1",
		CreatedAt: at(10, 10, 7),
		EventType: 1,
		URLPath:   "/中文😀",
		Hostname:  "example.com",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	q.Search = "中文"
	if _, err := d.svc.Stats(ctx, q, false); err != nil {
		t.Fatalf("Stats Chinese search: %v", err)
	}
	values, err := d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "path", Search: "中文"})
	if err != nil {
		t.Fatalf("Metrics Chinese search: %v", err)
	}
	if len(values) != 1 || values[0].Value != "/中文😀" {
		t.Fatalf("Chinese path metrics = %+v", values)
	}

	qLong := d.dayQuery(10)
	qLong.Search = long
	if _, err := d.svc.Stats(ctx, qLong, false); err != nil {
		t.Fatalf("Stats long search: %v", err)
	}
	if _, err := d.svc.Events(ctx, d.dayQuery(10), EventsQuery{Search: long}); err != nil {
		t.Fatalf("Events long search: %v", err)
	}
	if _, err := d.svc.Sessions(ctx, d.dayQuery(10), SessionsQuery{Search: long}); err != nil {
		t.Fatalf("Sessions long search: %v", err)
	}
	if _, err := d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "path", Search: long}); err != nil {
		t.Fatalf("Metrics long search: %v", err)
	}
}
