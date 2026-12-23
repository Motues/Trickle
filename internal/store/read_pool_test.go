package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestReadMethodsUseReaderPool pins read methods to the read-only pool: while a
// writer transaction is open, pure reads must return promptly with the
// pre-transaction snapshot instead of blocking on the single writer connection.
func TestReadMethodsUseReaderPool(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	site, err := st.CreateWebsite(ctx, "Reader Pool", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	user, err := st.CreateUser(ctx, "reader", "hash", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := st.SetSetting(ctx, "theme", "dark"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	sessions := []Session{{ID: "s1", WebsiteID: site.ID}}
	events := []Event{{
		WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
		CreatedAt: 100, URLPath: "/",
	}}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	tx, err := st.w.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE website SET name = 'Pending' WHERE id = ?`, site.ID); err != nil {
		t.Fatalf("tx update website: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_setting SET value = 'light' WHERE key = ?`, "theme"); err != nil {
		t.Fatalf("tx update setting: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM event WHERE website_id = ?`, site.ID); err != nil {
		t.Fatalf("tx delete events: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM app_user WHERE id = ?`, user.ID); err != nil {
		t.Fatalf("tx delete user: %v", err)
	}

	read := func(name string, fn func(context.Context) error) {
		t.Helper()
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := fn(readCtx); err != nil {
			t.Fatalf("%s while writer is busy: %v", name, err)
		}
	}

	read("GetWebsite", func(ctx context.Context) error {
		got, err := st.GetWebsite(ctx, site.ID)
		if err != nil {
			return err
		}
		if got.Name != "Reader Pool" {
			return fmt.Errorf("name = %q, want pre-transaction value", got.Name)
		}
		return nil
	})
	read("ListWebsites", func(ctx context.Context) error {
		got, err := st.ListWebsites(ctx)
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].Name != "Reader Pool" {
			return fmt.Errorf("list = %+v, want pre-transaction snapshot", got)
		}
		return nil
	})
	read("CountEvents", func(ctx context.Context) error {
		n, err := st.CountEvents(ctx, site.ID)
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("count = %d, want 1", n)
		}
		return nil
	})
	read("ListEvents", func(ctx context.Context) error {
		got, err := st.ListEvents(ctx, site.ID, 10, 0)
		if err != nil {
			return err
		}
		if len(got) != 1 {
			return fmt.Errorf("events = %d, want 1", len(got))
		}
		return nil
	})
	read("GetSetting", func(ctx context.Context) error {
		got, err := st.GetSetting(ctx, "theme")
		if err != nil {
			return err
		}
		if got != "dark" {
			return fmt.Errorf("setting = %q, want dark", got)
		}
		return nil
	})
	read("GetUserByUsername", func(ctx context.Context) error {
		got, err := st.GetUserByUsername(ctx, "reader")
		if err != nil {
			return err
		}
		if got.ID != user.ID {
			return fmt.Errorf("user id = %q, want %q", got.ID, user.ID)
		}
		return nil
	})
	read("GetUserByID", func(ctx context.Context) error {
		got, err := st.GetUserByID(ctx, user.ID)
		if err != nil {
			return err
		}
		if got.Username != "reader" {
			return fmt.Errorf("username = %q, want reader", got.Username)
		}
		return nil
	})
	read("CountUsers", func(ctx context.Context) error {
		n, err := st.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("users = %d, want 1", n)
		}
		return nil
	})

	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// The reader pool must observe the committed transaction immediately.
	gotSite, err := st.GetWebsite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetWebsite after commit: %v", err)
	}
	if gotSite.Name != "Pending" {
		t.Errorf("name after commit = %q, want Pending", gotSite.Name)
	}
	if n, err := st.CountEvents(ctx, site.ID); err != nil || n != 0 {
		t.Errorf("CountEvents after commit = %d, %v; want 0, nil", n, err)
	}
	if v, err := st.GetSetting(ctx, "theme"); err != nil || v != "light" {
		t.Errorf("GetSetting after commit = %q, %v; want light, nil", v, err)
	}
	if _, err := st.GetUserByID(ctx, user.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserByID after commit = %v, want ErrNotFound", err)
	}
	if _, err := st.GetUserByUsername(ctx, "reader"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserByUsername after commit = %v, want ErrNotFound", err)
	}
	if n, err := st.CountUsers(ctx); err != nil || n != 0 {
		t.Errorf("CountUsers after commit = %d, %v; want 0, nil", n, err)
	}
}

// TestConcurrentReadsDuringWrites runs continuous batch writes alongside the
// pure read methods. Reads must keep completing promptly without errors while
// WAL commits stream in.
func TestConcurrentReadsDuringWrites(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	site, err := st.CreateWebsite(ctx, "Concurrent", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	user, err := st.CreateUser(ctx, "reader", "hash", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := st.SetSetting(ctx, "theme", "dark"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if err := st.WriteBatch(ctx,
		[]Session{{ID: "seed", WebsiteID: site.ID}},
		[]Event{{WebsiteID: site.ID, SessionID: "seed", VisitID: "seed-v", CreatedAt: 1, URLPath: "/"}},
	); err != nil {
		t.Fatalf("seed WriteBatch: %v", err)
	}

	const (
		writers        = 3
		batchesPerProc = 15
		eventsPerBatch = 10
		readers        = 3
		readTimeout    = 5 * time.Second
	)
	wantEvents := int64(1 + writers*batchesPerProc*eventsPerBatch)

	errCh := make(chan error, 1)
	report := func(err error) {
		if err == nil {
			return
		}
		select {
		case errCh <- err:
		default:
		}
	}

	var writersWG sync.WaitGroup
	for p := 0; p < writers; p++ {
		writersWG.Add(1)
		go func(p int) {
			defer writersWG.Done()
			for b := 0; b < batchesPerProc; b++ {
				events := make([]Event, 0, eventsPerBatch)
				for i := 0; i < eventsPerBatch; i++ {
					events = append(events, Event{
						WebsiteID: site.ID,
						SessionID: fmt.Sprintf("s-%d", p),
						VisitID:   fmt.Sprintf("v-%d-%d", p, b),
						CreatedAt: int64(1_700_000_000 + b*100 + i),
						URLPath:   "/concurrent",
					})
				}
				if err := st.WriteBatch(ctx, nil, events); err != nil {
					report(err)
					return
				}
			}
		}(p)
	}

	writersDone := make(chan struct{})
	go func() {
		writersWG.Wait()
		close(writersDone)
	}()

	var readersWG sync.WaitGroup
	var reads atomic.Int64
	for p := 0; p < readers; p++ {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			for {
				select {
				case <-writersDone:
					return
				default:
				}

				readCtx, cancel := context.WithTimeout(ctx, readTimeout)
				if _, err := st.GetWebsite(readCtx, site.ID); err != nil {
					cancel()
					report(fmt.Errorf("GetWebsite: %w", err))
					return
				}
				if _, err := st.ListWebsites(readCtx); err != nil {
					cancel()
					report(fmt.Errorf("ListWebsites: %w", err))
					return
				}
				if _, err := st.CountEvents(readCtx, site.ID); err != nil {
					cancel()
					report(fmt.Errorf("CountEvents: %w", err))
					return
				}
				if _, err := st.GetSetting(readCtx, "theme"); err != nil {
					cancel()
					report(fmt.Errorf("GetSetting: %w", err))
					return
				}
				if _, err := st.GetUserByID(readCtx, user.ID); err != nil {
					cancel()
					report(fmt.Errorf("GetUserByID: %w", err))
					return
				}
				if _, err := st.CountUsers(readCtx); err != nil {
					cancel()
					report(fmt.Errorf("CountUsers: %w", err))
					return
				}
				if _, err := st.ListEvents(readCtx, site.ID, 20, 0); err != nil {
					cancel()
					report(fmt.Errorf("ListEvents: %w", err))
					return
				}
				cancel()
				reads.Add(1)
			}
		}()
	}

	writersWG.Wait()
	<-writersDone
	readersWG.Wait()

	select {
	case err := <-errCh:
		t.Fatalf("concurrent operation failed: %v", err)
	default:
	}
	if reads.Load() == 0 {
		t.Fatal("readers did not complete a single read round")
	}
	got, err := st.CountEvents(ctx, site.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if got != wantEvents {
		t.Fatalf("CountEvents = %d, want %d", got, wantEvents)
	}
}

func BenchmarkReadMethodsDuringWrites(b *testing.B) {
	st, err := Open(filepath.Join(b.TempDir(), "bench.db"), DefaultOptions())
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Bench", "example.com", "UTC")
	if err != nil {
		b.Fatalf("CreateWebsite: %v", err)
	}
	user, err := st.CreateUser(ctx, "bench", "hash", "admin")
	if err != nil {
		b.Fatalf("CreateUser: %v", err)
	}
	if err := st.SetSetting(ctx, "theme", "dark"); err != nil {
		b.Fatalf("SetSetting: %v", err)
	}

	stop := make(chan struct{})
	writerDone := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				writerDone <- nil
				return
			default:
			}
			events := make([]Event, 0, 16)
			for i := 0; i < cap(events); i++ {
				events = append(events, Event{
					WebsiteID: site.ID, SessionID: "bench", VisitID: "bench-v",
					CreatedAt: 1_700_000_000, URLPath: "/bench",
				})
			}
			if err := st.WriteBatch(ctx, nil, events); err != nil {
				writerDone <- err
				return
			}
		}
	}()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.GetWebsite(ctx, site.ID); err != nil {
			b.Fatalf("GetWebsite: %v", err)
		}
		if _, err := st.ListWebsites(ctx); err != nil {
			b.Fatalf("ListWebsites: %v", err)
		}
		if _, err := st.CountEvents(ctx, site.ID); err != nil {
			b.Fatalf("CountEvents: %v", err)
		}
		if _, err := st.GetSetting(ctx, "theme"); err != nil {
			b.Fatalf("GetSetting: %v", err)
		}
		if _, err := st.GetUserByID(ctx, user.ID); err != nil {
			b.Fatalf("GetUserByID: %v", err)
		}
		if _, err := st.CountUsers(ctx); err != nil {
			b.Fatalf("CountUsers: %v", err)
		}
	}
	b.StopTimer()
	close(stop)
	if err := <-writerDone; err != nil {
		b.Fatalf("writer: %v", err)
	}
}
