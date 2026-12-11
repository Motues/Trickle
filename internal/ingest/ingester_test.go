package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func newTestStore(t *testing.T) (*store.Store, *store.Website) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ingest.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	w, err := st.CreateWebsite(context.Background(), "Test", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	return st, w
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestIngesterFlushesEvents(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{QueueSize: 64, BatchSize: 8, FlushInterval: 10 * time.Millisecond, Logger: testLogger()})
	ing.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(ctx)
	}()

	ctx := context.Background()
	for i := 0; i < 20; i++ {
		err := ing.Submit(ctx, Item{
			Session: &store.Session{ID: "s1", WebsiteID: site.ID, CreatedAt: 1},
			Event: &store.Event{
				WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
				CreatedAt: int64(1000 + i), URLPath: "/",
			},
		})
		if err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}

	waitFor(t, func() bool {
		n, _ := st.CountEvents(ctx, site.ID)
		return n == 20
	})

	stats := ing.Stats()
	if stats.Enqueued != 20 || stats.Written != 20 {
		t.Errorf("stats = %+v", stats)
	}
	if stats.Batches == 0 {
		t.Error("no batches recorded")
	}
}

func TestStopDrainsQueue(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{QueueSize: 1024, BatchSize: 512, FlushInterval: time.Hour, Logger: testLogger()})
	ing.Start()

	ctx := context.Background()
	for i := 0; i < 50; i++ {
		if err := ing.Submit(ctx, Item{Event: &store.Event{
			WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
			CreatedAt: int64(i), URLPath: "/",
		}}); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}

	// A long flush interval means nothing would be written without draining.
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ing.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	n, err := st.CountEvents(ctx, site.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != 50 {
		t.Fatalf("events after Stop = %d, want 50", n)
	}
}

func TestSubmitAfterStop(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{Logger: testLogger()})
	ing.Start()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ing.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	err := ing.Submit(context.Background(), Item{Event: &store.Event{WebsiteID: site.ID}})
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("Submit after Stop = %v, want ErrClosed", err)
	}
}

func TestIdentifyIsApplied(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{QueueSize: 16, BatchSize: 4, FlushInterval: 5 * time.Millisecond, Logger: testLogger()})
	ing.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(ctx)
	}()

	ctx := context.Background()
	if err := ing.Submit(ctx, Item{
		Session:  &store.Session{ID: "s1", WebsiteID: site.ID},
		Identify: &Identify{WebsiteID: site.ID, SessionID: "s1", DistinctID: "u1", Props: `{"a":1}`},
	}); err != nil {
		t.Fatalf("Submit: %v", err)
	}

	waitFor(t, func() bool {
		var distinct string
		err := st.Writer().QueryRow(`SELECT distinct_id FROM session WHERE id = 's1'`).Scan(&distinct)
		return err == nil && distinct == "u1"
	})
}

func TestConcurrentSubmitters(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{QueueSize: 4096, BatchSize: 128, FlushInterval: 5 * time.Millisecond, Logger: testLogger()})
	ing.Start()

	ctx := context.Background()
	const (
		writers   = 8
		perWriter = 100
	)

	var wg sync.WaitGroup
	errCh := make(chan error, writers)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				if err := ing.Submit(ctx, Item{Event: &store.Event{
					WebsiteID: site.ID,
					SessionID: "s",
					VisitID:   "v",
					CreatedAt: int64(w*perWriter + i),
					URLPath:   "/c",
				}}); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("Submit: %v", err)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ing.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	n, err := st.CountEvents(ctx, site.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if want := int64(writers * perWriter); n != want {
		t.Fatalf("events = %d, want %d", n, want)
	}
}
