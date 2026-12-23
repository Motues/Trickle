package retention

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "retention.db")
	st, err := store.Open(path, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	return st
}

func newSite(t *testing.T, st *store.Store) *store.Website {
	t.Helper()
	site, err := st.CreateWebsite(context.Background(), "retention", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	return site
}

func insertRows(t *testing.T, st *store.Store, sessions []store.Session, events []store.Event) {
	t.Helper()
	if err := st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func countEvents(t *testing.T, st *store.Store, siteID string) int64 {
	t.Helper()
	n, err := st.CountEvents(context.Background(), siteID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	return n
}

func countSessions(t *testing.T, st *store.Store) int64 {
	t.Helper()
	var n int64
	if err := st.Reader().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM session`).Scan(&n); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return n
}

func waitFor(t *testing.T, timeout time.Duration, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRunOnceDisabledByDefault(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	insertRows(t, st,
		[]store.Session{{ID: "s1", WebsiteID: site.ID, CreatedAt: 1000}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1000}},
	)

	m := New(st, Options{Logger: quietLogger()})
	res, err := m.RunOnce(context.Background())
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("RunOnce with default days error = %v, want ErrDisabled", err)
	}
	if res.EventsDeleted != 0 || res.SessionsDeleted != 0 {
		t.Fatalf("disabled run deleted %+v", res)
	}
	if countEvents(t, st, site.ID) != 1 || countSessions(t, st) != 1 {
		t.Fatal("disabled retention deleted data")
	}

	status, err := m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.Enabled || status.RetentionDays != 0 {
		t.Errorf("status enabled=%v days=%d, want disabled/0", status.Enabled, status.RetentionDays)
	}
	if status.Events != 1 || status.Sessions != 1 {
		t.Errorf("status counts = %d/%d, want 1/1", status.Events, status.Sessions)
	}
	if status.DatabaseBytes <= 0 {
		t.Errorf("DatabaseBytes = %d, want > 0", status.DatabaseBytes)
	}
	if status.LastCleanupAt != 0 || status.TotalEventsDeleted != 0 || status.Paused || status.Running {
		t.Errorf("initial status = %+v", status)
	}
	if status.IntervalSeconds != 3600 {
		t.Errorf("IntervalSeconds = %d, want 3600", status.IntervalSeconds)
	}
}

func TestRunOnceDeletesExpiredAndKeepsRecent(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	cutoff := now.Unix() - 7*86400

	sessions := []store.Session{
		{ID: "old-only", WebsiteID: site.ID, CreatedAt: cutoff - 1},
		{ID: "old-empty", WebsiteID: site.ID, CreatedAt: cutoff - 1},
		{ID: "boundary", WebsiteID: site.ID, CreatedAt: cutoff},
		{ID: "mixed", WebsiteID: site.ID, CreatedAt: cutoff - 10*86400},
		{ID: "recent", WebsiteID: site.ID, CreatedAt: cutoff + 10},
	}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "old-only", VisitID: "v1", CreatedAt: cutoff - 1},
		{WebsiteID: site.ID, SessionID: "boundary", VisitID: "v2", CreatedAt: cutoff},
		{WebsiteID: site.ID, SessionID: "mixed", VisitID: "v3", CreatedAt: now.Unix() - 3600},
		{WebsiteID: site.ID, SessionID: "recent", VisitID: "v4", CreatedAt: cutoff + 10},
	}
	insertRows(t, st, sessions, events)

	m := New(st, Options{
		RetentionDays: 7,
		BatchSize:     2,
		Now:           func() time.Time { return now },
		Logger:        quietLogger(),
	})
	res, err := m.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if res.Cutoff != cutoff {
		t.Errorf("Cutoff = %d, want %d", res.Cutoff, cutoff)
	}
	if res.EventsDeleted != 1 || res.SessionsDeleted != 2 {
		t.Errorf("deleted events=%d sessions=%d, want 1/2", res.EventsDeleted, res.SessionsDeleted)
	}
	if got := countEvents(t, st, site.ID); got != 3 {
		t.Errorf("remaining events = %d, want 3", got)
	}
	if got := countSessions(t, st); got != 3 {
		t.Errorf("remaining sessions = %d, want 3", got)
	}

	// The boundary row, the recent row and the old session with a newer event
	// must all survive.
	rows, err := st.Reader().QueryContext(context.Background(), `SELECT id FROM session ORDER BY id`)
	if err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan session: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if fmt.Sprint(ids) != "[boundary mixed recent]" {
		t.Fatalf("remaining sessions = %v, want [boundary mixed recent]", ids)
	}

	status, err := m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.Enabled || status.RetentionDays != 7 {
		t.Errorf("status enabled=%v days=%d", status.Enabled, status.RetentionDays)
	}
	if status.Events != 3 || status.Sessions != 3 {
		t.Errorf("status counts = %d/%d, want 3/3", status.Events, status.Sessions)
	}
	if status.OldestEventAt != cutoff || status.NewestEventAt != now.Unix()-3600 {
		t.Errorf("event times = %d..%d", status.OldestEventAt, status.NewestEventAt)
	}
	if status.LastCleanupAt != now.Unix() {
		t.Errorf("LastCleanupAt = %d, want %d", status.LastCleanupAt, now.Unix())
	}
	if status.LastCleanupEvents != 1 || status.LastCleanupSessions != 2 {
		t.Errorf("last cleanup = %d/%d, want 1/2", status.LastCleanupEvents, status.LastCleanupSessions)
	}
	if status.TotalEventsDeleted != 1 || status.TotalSessionsDeleted != 2 {
		t.Errorf("totals = %d/%d, want 1/2", status.TotalEventsDeleted, status.TotalSessionsDeleted)
	}
	if status.LastCleanupError != "" || status.Paused || status.Running {
		t.Errorf("unexpected state: %+v", status)
	}
}

func TestRunOnceBatchesAndCancellation(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	events := make([]store.Event, 0, 25)
	for i := 0; i < 25; i++ {
		events = append(events, store.Event{
			WebsiteID: site.ID, SessionID: "s", VisitID: "v", CreatedAt: int64(1000 + i),
		})
	}
	insertRows(t, st, nil, events)

	m := New(st, Options{
		RetentionDays: 1,
		BatchSize:     5,
		BatchPause:    time.Millisecond,
		Now:           func() time.Time { return now },
		Logger:        quietLogger(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	batches := 0
	m.afterBatch = func() {
		batches++
		if batches == 2 {
			cancel()
		}
	}

	res, err := m.RunOnce(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled RunOnce error = %v, want context.Canceled", err)
	}
	if res.EventsDeleted != 10 {
		t.Fatalf("cancelled run deleted %d events, want 10 (two batches of 5)", res.EventsDeleted)
	}
	if got := countEvents(t, st, site.ID); got != 15 {
		t.Fatalf("events after cancellation = %d, want 15", got)
	}
	status, err := m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.LastCleanupError != "" {
		t.Errorf("cancellation recorded as error: %q", status.LastCleanupError)
	}
	if status.TotalEventsDeleted != 10 || status.LastCleanupEvents != 10 {
		t.Errorf("partial counts = total %d last %d, want 10/10", status.TotalEventsDeleted, status.LastCleanupEvents)
	}

	// A later run picks up the rest; the paused flag is untouched.
	m.afterBatch = nil
	res, err = m.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	if res.EventsDeleted != 15 {
		t.Errorf("second run deleted %d, want 15", res.EventsDeleted)
	}
	if got := countEvents(t, st, site.ID); got != 0 {
		t.Errorf("events after second run = %d, want 0", got)
	}
	status, err = m.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.TotalEventsDeleted != 25 {
		t.Errorf("TotalEventsDeleted = %d, want 25", status.TotalEventsDeleted)
	}
}

func TestPauseAndResume(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	insertRows(t, st,
		[]store.Session{{ID: "old", WebsiteID: site.ID, CreatedAt: now.Unix() - 10*86400}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "old", VisitID: "v", CreatedAt: now.Unix() - 10*86400}},
	)
	opts := Options{RetentionDays: 7, Now: func() time.Time { return now }, Logger: quietLogger()}
	m := New(st, opts)
	ctx := context.Background()

	if err := m.Pause(ctx); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	status, err := m.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.Paused {
		t.Fatal("status.Paused = false after Pause")
	}
	if _, err := m.RunOnce(ctx); !errors.Is(err, ErrPaused) {
		t.Fatalf("RunOnce while paused error = %v, want ErrPaused", err)
	}
	if countEvents(t, st, site.ID) != 1 {
		t.Fatal("paused cleanup deleted data")
	}

	// The pause flag lives in app_setting, so a new manager for the same
	// database starts paused after a restart.
	m2 := New(st, opts)
	m2.Start()
	status, err = m2.Status(ctx)
	if err != nil {
		t.Fatalf("Status(m2): %v", err)
	}
	if !status.Paused {
		t.Fatal("new manager did not load the persisted pause flag")
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m2.Stop(stopCtx); err != nil {
		t.Fatalf("Stop(m2): %v", err)
	}

	if err := m.Resume(ctx); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	status, err = m.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.Paused {
		t.Fatal("status.Paused = true after Resume")
	}
	res, err := m.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce after Resume: %v", err)
	}
	if res.EventsDeleted != 1 || res.SessionsDeleted != 1 {
		t.Errorf("resumed run deleted %d/%d, want 1/1", res.EventsDeleted, res.SessionsDeleted)
	}
	if countEvents(t, st, site.ID) != 0 || countSessions(t, st) != 0 {
		t.Fatal("resumed cleanup left expired data behind")
	}
}

func TestSchedulerSkipsWhilePausedAndStops(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Now()
	insertRows(t, st,
		[]store.Session{{ID: "old", WebsiteID: site.ID, CreatedAt: now.Add(-10 * 24 * time.Hour).Unix()}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "old", VisitID: "v", CreatedAt: now.Add(-10 * 24 * time.Hour).Unix()}},
	)
	m := New(st, Options{
		RetentionDays: 7,
		Interval:      20 * time.Millisecond,
		BatchSize:     10,
		BatchPause:    time.Millisecond,
		Logger:        quietLogger(),
	})
	ctx := context.Background()
	if err := m.Pause(ctx); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	m.Start()
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := m.Stop(stopCtx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})

	// Several scheduler intervals pass without a run.
	time.Sleep(120 * time.Millisecond)
	if got := countEvents(t, st, site.ID); got != 1 {
		t.Fatalf("events while paused = %d, want 1", got)
	}
	status, err := m.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.LastCleanupAt != 0 || status.TotalEventsDeleted != 0 {
		t.Fatalf("scheduler ran while paused: %+v", status)
	}

	if err := m.Resume(ctx); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	waitFor(t, 3*time.Second, "cleanup after resume", func() bool {
		status, err := m.Status(ctx)
		return err == nil && status.Paused == false && status.LastCleanupAt > 0 && status.Events == 0
	})
	if got := countEvents(t, st, site.ID); got != 0 {
		t.Fatalf("events after resume = %d, want 0", got)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestSchedulerRunsOnceAtStartup(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Now()
	insertRows(t, st,
		[]store.Session{{ID: "old", WebsiteID: site.ID, CreatedAt: now.Add(-10 * 24 * time.Hour).Unix()}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "old", VisitID: "v", CreatedAt: now.Add(-10 * 24 * time.Hour).Unix()}},
	)
	m := New(st, Options{
		RetentionDays: 7,
		Interval:      time.Hour,
		BatchPause:    time.Millisecond,
		Logger:        quietLogger(),
	})
	m.Start()
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer func() { _ = m.Stop(stopCtx) }()

	waitFor(t, 3*time.Second, "startup cleanup", func() bool {
		return countEvents(t, st, site.ID) == 0
	})
}

func TestVacuumThresholdCumulative(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	old := now.Unix() - 10*86400
	opts := Options{
		RetentionDays:   7,
		BatchSize:       10,
		VacuumThreshold: 2,
		BatchPause:      time.Millisecond,
		Now:             func() time.Time { return now },
		Logger:          quietLogger(),
	}
	m := New(st, opts)
	ctx := context.Background()

	insertRows(t, st, nil, []store.Event{{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: old}})
	res, err := m.RunOnce(ctx)
	if err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	if res.Vacuumed {
		t.Fatal("VACUUM ran before the threshold was reached")
	}
	status, err := m.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.VacuumCount != 0 || status.LastVacuumAt != 0 {
		t.Fatalf("vacuum state after one row = %+v", status)
	}

	insertRows(t, st, nil, []store.Event{{WebsiteID: site.ID, SessionID: "s2", VisitID: "v2", CreatedAt: old}})
	res, err = m.RunOnce(ctx)
	if err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	if !res.Vacuumed {
		t.Fatal("VACUUM did not run after the cumulative threshold was reached")
	}
	status, err = m.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.VacuumCount != 1 || status.LastVacuumAt != now.Unix() {
		t.Errorf("vacuum state after threshold = count %d at %d, want 1 at %d", status.VacuumCount, status.LastVacuumAt, now.Unix())
	}
	if status.LastCleanupError != "" {
		t.Errorf("LastCleanupError = %q", status.LastCleanupError)
	}
	if err := st.IntegrityCheck(ctx); err != nil {
		t.Fatalf("IntegrityCheck after vacuum: %v", err)
	}

	// Threshold 0 keeps automatic VACUUM off.
	disabled := New(st, Options{
		RetentionDays:   7,
		VacuumThreshold: 0,
		BatchPause:      time.Millisecond,
		Now:             func() time.Time { return now },
		Logger:          quietLogger(),
	})
	insertRows(t, st, nil, []store.Event{{WebsiteID: site.ID, SessionID: "s3", VisitID: "v3", CreatedAt: old}})
	res, err = disabled.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce with vacuum disabled: %v", err)
	}
	if res.Vacuumed {
		t.Fatal("VACUUM ran with threshold 0")
	}
}

func TestRunOnceRejectsConcurrentRun(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)
	old := now.Unix() - 10*86400
	insertRows(t, st, nil, []store.Event{{WebsiteID: site.ID, SessionID: "s", VisitID: "v", CreatedAt: old}})

	m := New(st, Options{
		RetentionDays: 7,
		BatchSize:     10,
		BatchPause:    time.Millisecond,
		Now:           func() time.Time { return now },
		Logger:        quietLogger(),
	})
	entered := make(chan struct{})
	release := make(chan struct{})
	m.afterBatch = func() {
		close(entered)
		<-release
	}

	first := make(chan error, 1)
	go func() {
		_, err := m.RunOnce(context.Background())
		first <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first run never reached the batch hook")
	}
	if _, err := m.RunOnce(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent RunOnce error = %v, want ErrBusy", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
}
