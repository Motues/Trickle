package analytics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// benchDataset builds a 10 000 event / 30 day database once per benchmark run.
func benchDataset(b *testing.B) (*Service, *store.Website) {
	b.Helper()

	dir, err := os.MkdirTemp("", "trickle-bench")
	if err != nil {
		b.Fatalf("temp dir: %v", err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(dir) })

	st, err := store.Open(filepath.Join(dir, "bench.db"), store.DefaultOptions())
	if err != nil {
		b.Fatalf("store.Open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Bench", "", "Asia/Shanghai")
	if err != nil {
		b.Fatalf("CreateWebsite: %v", err)
	}

	const (
		events   = 10_000
		sessions = 100
		visits   = 200
		days     = 30
	)
	end := time.Now().Truncate(time.Hour)
	start := end.AddDate(0, 0, -days)

	rows := make([]store.Session, 0, sessions)
	for i := 0; i < sessions; i++ {
		rows = append(rows, store.Session{
			ID:        fmt.Sprintf("bench-s%03d", i),
			WebsiteID: site.ID,
			Browser:   []string{"Chrome", "Firefox", "Safari"}[i%3],
			OS:        []string{"Windows", "macOS", "Linux"}[i%3],
			Device:    "desktop",
			Screen:    "1920x1080",
			Language:  "zh-CN",
			Country:   []string{"CN", "US", "JP"}[i%3],
			City:      "City",
			CreatedAt: start.Unix(),
		})
	}

	batch := make([]store.Event, 0, 500)
	for i := 0; i < events; i++ {
		at := start.Add(time.Duration(i) * (end.Sub(start) / time.Duration(events)))
		event := store.Event{
			WebsiteID: site.ID,
			SessionID: fmt.Sprintf("bench-s%03d", i%sessions),
			VisitID:   fmt.Sprintf("bench-v%03d", i%visits),
			CreatedAt: at.Unix(),
			EventType: store.EventTypePageView,
			URLPath:   fmt.Sprintf("/page/%d", i%50),
			PageTitle: "Bench",
			Hostname:  "example.com",
			Props:     "{}",
		}
		if i%10 == 0 {
			event.EventType = store.EventTypeCustom
			event.EventName = "action"
		}
		batch = append(batch, event)
		if len(batch) == cap(batch) {
			if err := st.WriteBatch(ctx, rows, batch); err != nil {
				b.Fatalf("WriteBatch: %v", err)
			}
			rows = nil
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		if err := st.WriteBatch(ctx, rows, batch); err != nil {
			b.Fatalf("WriteBatch: %v", err)
		}
	}

	svc := New(st, Options{Now: time.Now, Logger: newTestLogger()})
	return svc, site
}

func benchQuery(b *testing.B, svc *Service, site *store.Website) Query {
	b.Helper()
	end := time.Now().Truncate(time.Hour)
	return Query{
		WebsiteID: site.ID,
		Start:     end.AddDate(0, 0, -30).Unix(),
		End:       end.Unix(),
		Unit:      UnitDay,
		Loc:       time.UTC,
	}
}

func BenchmarkStats10k30d(b *testing.B) {
	svc, site := benchDataset(b)
	q := benchQuery(b, svc, site)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Stats(context.Background(), q, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPageviews10k30d(b *testing.B) {
	svc, site := benchDataset(b)
	q := benchQuery(b, svc, site)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Pageviews(context.Background(), q); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMetricsPath10k30d(b *testing.B) {
	svc, site := benchDataset(b)
	q := benchQuery(b, svc, site)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Metrics(context.Background(), q, MetricsQuery{Type: "path", Limit: 20}); err != nil {
			b.Fatal(err)
		}
	}
}
