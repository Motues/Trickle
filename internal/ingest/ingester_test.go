package ingest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

func TestFlushCommitsPendingItems(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{QueueSize: 64, BatchSize: 512, FlushInterval: time.Hour, Logger: testLogger()})
	ing.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(ctx)
	}()

	ctx := context.Background()
	if err := ing.Submit(ctx, Item{Event: &store.Event{
		WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1, URLPath: "/",
	}}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ing.Flush(flushCtx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	n, err := st.CountEvents(ctx, site.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != 1 {
		t.Fatalf("events after Flush = %d, want 1", n)
	}
}

func TestFlushAfterStop(t *testing.T) {
	st, _ := newTestStore(t)
	ing := New(st, Options{Logger: testLogger()})
	ing.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ing.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := ing.Flush(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Flush after Stop = %v, want ErrClosed", err)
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

// TestSubmitRacingStopNeverLosesAcceptedEvents repeatedly starts submits at
// the same time as Stop. Every Submit that reported success must have been
// drained to the database; Submit must either be accepted or return ErrClosed.
func TestSubmitRacingStopNeverLosesAcceptedEvents(t *testing.T) {
	const (
		iterations = 30
		writers    = 8
		perWriter  = 20
	)

	for iter := 0; iter < iterations; iter++ {
		st, site := newTestStore(t)
		ing := New(st, Options{
			QueueSize:      64,
			BatchSize:      8,
			FlushInterval:  time.Millisecond,
			MaxAttempts:    3,
			RetryBaseDelay: time.Millisecond,
			Logger:         testLogger(),
		})
		ing.Start()

		start := make(chan struct{})
		var (
			wg       sync.WaitGroup
			accepted atomic.Int64
			errCh    = make(chan error, writers*perWriter)
		)
		for w := 0; w < writers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				<-start
				for i := 0; i < perWriter; i++ {
					err := ing.Submit(context.Background(), Item{Event: &store.Event{
						WebsiteID: site.ID,
						SessionID: "s",
						VisitID:   "v",
						CreatedAt: int64(w*perWriter + i + 1),
						URLPath:   "/race",
					}})
					switch {
					case err == nil:
						accepted.Add(1)
					case errors.Is(err, ErrClosed):
					default:
						errCh <- err
					}
				}
			}(w)
		}

		close(start)
		stopDone := make(chan error, 1)
		go func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			stopDone <- ing.Stop(stopCtx)
		}()
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("iter %d: unexpected Submit error: %v", iter, err)
		}
		if err := <-stopDone; err != nil {
			t.Fatalf("iter %d: Stop: %v", iter, err)
		}

		n, err := st.CountEvents(context.Background(), site.ID)
		if err != nil {
			t.Fatalf("iter %d: CountEvents: %v", iter, err)
		}
		if n != accepted.Load() {
			t.Fatalf("iter %d: accepted %d events but %d were written", iter, accepted.Load(), n)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("iter %d: close store: %v", iter, err)
		}
	}
}

// TestTransientBusyRetriesWithoutDuplicates holds a real SQLite write lock to
// make the first flush fail with SQLITE_BUSY, then releases it. The batch must
// be retried and every event written exactly once.
func TestTransientBusyRetriesWithoutDuplicates(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "busy.db")
	st, err := store.Open(dbPath, store.Options{
		ReadConns:    2,
		BusyTimeout:  25 * time.Millisecond,
		CacheSizeKiB: 1024,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	site, err := st.CreateWebsite(context.Background(), "Busy", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	lockDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?_pragma=busy_timeout(50)")
	if err != nil {
		t.Fatalf("open lock connection: %v", err)
	}
	defer lockDB.Close()
	lockConn, err := lockDB.Conn(context.Background())
	if err != nil {
		t.Fatalf("lock DB conn: %v", err)
	}
	if _, err := lockConn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("acquire write lock: %v", err)
	}

	ing := New(st, Options{
		QueueSize:      64,
		BatchSize:      16,
		FlushInterval:  5 * time.Millisecond,
		MaxAttempts:    10,
		RetryBaseDelay: 10 * time.Millisecond,
		RetryMaxDelay:  50 * time.Millisecond,
		Logger:         testLogger(),
	})
	ing.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(ctx)
	}()

	const total = 10
	for i := 0; i < total; i++ {
		if err := ing.Submit(context.Background(), Item{Event: &store.Event{
			WebsiteID: site.ID, SessionID: "s", VisitID: "v",
			CreatedAt: int64(i + 1), URLPath: "/busy",
		}}); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	waitFor(t, func() bool { return ing.Stats().Retries >= 1 })
	if _, err := lockConn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatalf("release write lock: %v", err)
	}
	_ = lockConn.Close()

	waitFor(t, func() bool { return ing.Stats().Written >= total })
	n, err := st.CountEvents(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != total {
		t.Fatalf("events = %d, want %d (retry must not duplicate)", n, total)
	}
	stats := ing.Stats()
	if stats.Dropped != 0 || stats.BatchFailed != 0 || stats.Failed != 0 {
		t.Fatalf("unexpected failure stats after recovery: %+v", stats)
	}
	if stats.Retries == 0 {
		t.Fatal("expected at least one retry")
	}
}

func TestPersistentBatchFailureDropsAndLogs(t *testing.T) {
	st, site := newTestStore(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ing := New(st, Options{
		QueueSize:      16,
		BatchSize:      8,
		FlushInterval:  5 * time.Millisecond,
		MaxAttempts:    3,
		RetryBaseDelay: time.Millisecond,
		RetryMaxDelay:  2 * time.Millisecond,
		Logger:         logger,
	})
	ing.writeBatch = func(context.Context, []store.Session, []store.Event) error {
		return errors.New("database is locked")
	}
	ing.Start()

	for i := 0; i < 5; i++ {
		if err := ing.Submit(context.Background(), Item{Event: &store.Event{
			WebsiteID: site.ID, SessionID: "s", VisitID: "v", URLPath: "/fail",
		}}); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	waitFor(t, func() bool { return ing.Stats().BatchFailed == 1 })
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ing.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	stats := ing.Stats()
	if stats.Dropped != 5 || stats.Failed != 1 || stats.BatchFailed != 1 || stats.Retries != 2 || stats.Written != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	if !strings.Contains(logs.String(), "ingest batch dropped") {
		t.Fatalf("expected drop log, got: %s", logs.String())
	}
}

func TestNonRetryableErrorIsNotRetried(t *testing.T) {
	st, site := newTestStore(t)
	ing := New(st, Options{
		QueueSize:      8,
		BatchSize:      4,
		FlushInterval:  5 * time.Millisecond,
		MaxAttempts:    5,
		RetryBaseDelay: time.Millisecond,
		Logger:         testLogger(),
	})
	ing.writeBatch = func(context.Context, []store.Session, []store.Event) error {
		return errors.New("constraint failed: NOT NULL")
	}
	ing.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ing.Stop(ctx)
	}()

	for i := 0; i < 3; i++ {
		if err := ing.Submit(context.Background(), Item{Event: &store.Event{
			WebsiteID: site.ID, SessionID: "s", VisitID: "v", URLPath: "/bad",
		}}); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	waitFor(t, func() bool { return ing.Stats().BatchFailed == 1 })
	stats := ing.Stats()
	if stats.Retries != 0 || stats.Dropped != 3 || stats.Failed != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestIdentifyFailureIsSeparate(t *testing.T) {
	st, site := newTestStore(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ing := New(st, Options{
		QueueSize:      8,
		BatchSize:      4,
		FlushInterval:  5 * time.Millisecond,
		MaxAttempts:    2,
		RetryBaseDelay: time.Millisecond,
		Logger:         logger,
	})
	ing.updateIdentity = func(context.Context, string, string, string, string) error {
		return errors.New("database is locked")
	}
	ing.Start()

	if err := ing.Submit(context.Background(), Item{
		Session:  &store.Session{ID: "s1", WebsiteID: site.ID},
		Identify: &Identify{WebsiteID: site.ID, SessionID: "s1", DistinctID: "u1", Props: `{"a":1}`},
	}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	waitFor(t, func() bool { return ing.Stats().IdentifyFailed == 1 })
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ing.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	stats := ing.Stats()
	if stats.BatchFailed != 0 || stats.Dropped != 0 || stats.Failed != 1 || stats.Retries != 1 || stats.Batches != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if !strings.Contains(logs.String(), "ingest identify failed") {
		t.Fatalf("expected identify failure log, got: %s", logs.String())
	}
}
