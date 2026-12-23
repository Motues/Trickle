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

// largeBenchDataset builds a 1,000,000-event / 365-day fixture. Seeding takes
// a while, so it only runs when TRICKLE_BENCH_LARGE=1 (make bench-large).
func largeBenchDataset(b *testing.B) (*Service, *store.Website, time.Time) {
	b.Helper()
	if os.Getenv("TRICKLE_BENCH_LARGE") == "" {
		b.Skip("set TRICKLE_BENCH_LARGE=1 to run the 1M-event/365-day benchmark")
	}
	dir, err := os.MkdirTemp("", "trickle-bench-large")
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
		events   = 1_000_000
		sessions = 20_000
		visits   = 50_000
		days     = 365
	)
	end := time.Now().Truncate(time.Hour)
	start := end.AddDate(0, 0, -days)
	for base := 0; base < sessions; base += 500 {
		rows := make([]store.Session, 0, 500)
		for i := base; i < base+500 && i < sessions; i++ {
			rows = append(rows, store.Session{
				ID:        fmt.Sprintf("large-s%06d", i),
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
		if err := st.WriteBatch(ctx, rows, nil); err != nil {
			b.Fatalf("seed sessions: %v", err)
		}
	}
	span := end.Sub(start)
	for base := 0; base < events; base += 500 {
		batch := make([]store.Event, 0, 500)
		for i := base; i < base+500 && i < events; i++ {
			at := start.Add(time.Duration(i) * (span / events))
			event := store.Event{
				WebsiteID: site.ID,
				SessionID: fmt.Sprintf("large-s%06d", i%sessions),
				VisitID:   fmt.Sprintf("large-v%06d", i%visits),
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
		}
		if err := st.WriteBatch(ctx, nil, batch); err != nil {
			b.Fatalf("seed events: %v", err)
		}
	}
	svc := New(st, Options{Now: time.Now, Logger: newTestLogger()})
	return svc, site, start
}

func largeBenchQuery(site *store.Website, start time.Time) Query {
	return Query{
		WebsiteID: site.ID,
		Start:     start.Unix(),
		End:       start.AddDate(0, 0, 365).Unix(),
		Unit:      UnitDay,
		Loc:       time.UTC,
	}
}

func BenchmarkLargeEvents365d(b *testing.B) {
	svc, site, start := largeBenchDataset(b)
	q := largeBenchQuery(site, start)
	const pageSize = 200
	deepCursor := encodeEventCursor(start.Add(24*time.Hour).Unix(), 1<<62)
	deepOffsetPage := 4999 // 998,000 rows skipped with offset
	ctx := context.Background()

	b.Run("events/first-page", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := svc.Events(ctx, q, EventsQuery{PageSize: pageSize}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("events/keyset-deep", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := svc.Events(ctx, q, EventsQuery{PageSize: pageSize, Cursor: deepCursor}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("events/offset-deep", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := svc.Events(ctx, q, EventsQuery{Page: deepOffsetPage, PageSize: pageSize}); err != nil {
				b.Fatal(err)
			}
		}
	})

	deepSessionCursor := encodeSessionCursor(start.Add(30*24*time.Hour).Unix(), "large-s999999")
	b.Run("sessions/keyset-deep", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := svc.Sessions(ctx, q, SessionsQuery{PageSize: 100, Cursor: deepSessionCursor}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("sessions/offset-deep", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := svc.Sessions(ctx, q, SessionsQuery{Page: 150, PageSize: 100}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
