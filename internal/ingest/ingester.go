// Package ingest decouples the HTTP collector from SQLite writes.
//
// Requests enqueue items into a bounded channel; a single goroutine flushes
// them in batches through store.WriteBatch. This is what turns one INSERT per
// event into one transaction per few hundred events, which is the difference
// between a few hundred and tens of thousands of events per second.
package ingest

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// ErrClosed is returned by Submit after the ingester has started shutting down.
var ErrClosed = errors.New("ingest: closed")

// Identify carries the session properties written by an identify() call.
type Identify struct {
	WebsiteID  string
	SessionID  string
	DistinctID string
	Props      string
}

// Item is one unit of work. At least one field must be set.
type Item struct {
	Session  *store.Session
	Event    *store.Event
	Identify *Identify
}

// Options tunes the queue and flush cadence.
type Options struct {
	QueueSize     int
	BatchSize     int
	FlushInterval time.Duration
	Logger        *slog.Logger
}

func (o Options) withDefaults() Options {
	if o.QueueSize <= 0 {
		o.QueueSize = 8192
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 512
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = 250 * time.Millisecond
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

// Stats is a point-in-time snapshot for health checks.
type Stats struct {
	QueueDepth int   `json:"queueDepth"`
	Enqueued   int64 `json:"enqueued"`
	Written    int64 `json:"written"`
	Batches    int64 `json:"batches"`
	Failed     int64 `json:"failed"`
}

// Ingester owns the write goroutine.
type Ingester struct {
	st   *store.Store
	opts Options
	log  *slog.Logger

	queue  chan Item
	stopCh chan struct{}

	startOnce sync.Once
	stopOnce  sync.Once
	wg        sync.WaitGroup
	stopping  atomic.Bool

	enqueued atomic.Int64
	written  atomic.Int64
	batches  atomic.Int64
	failed   atomic.Int64
}

// New creates an ingester. Call Start before serving traffic.
func New(st *store.Store, opts Options) *Ingester {
	opts = opts.withDefaults()
	return &Ingester{
		st:     st,
		opts:   opts,
		log:    opts.Logger,
		queue:  make(chan Item, opts.QueueSize),
		stopCh: make(chan struct{}),
	}
}

// Start launches the writer goroutine. It is safe to call once.
func (i *Ingester) Start() {
	i.startOnce.Do(func() {
		i.wg.Add(1)
		go i.run()
	})
}

// Submit blocks until the item is queued, the queue is full and ctx is done,
// or the ingester is shutting down. Blocking instead of dropping is deliberate:
// it pushes back on the HTTP handler rather than losing analytics.
func (i *Ingester) Submit(ctx context.Context, item Item) error {
	if i.stopping.Load() {
		return ErrClosed
	}
	if item.Session == nil && item.Event == nil && item.Identify == nil {
		return nil
	}

	select {
	case i.queue <- item:
		i.enqueued.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stop drains the queue and flushes the final batch.
func (i *Ingester) Stop(ctx context.Context) error {
	i.stopping.Store(true)
	i.stopOnce.Do(func() { close(i.stopCh) })

	done := make(chan struct{})
	go func() {
		i.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stats returns a snapshot for /healthz.
func (i *Ingester) Stats() Stats {
	return Stats{
		QueueDepth: len(i.queue),
		Enqueued:   i.enqueued.Load(),
		Written:    i.written.Load(),
		Batches:    i.batches.Load(),
		Failed:     i.failed.Load(),
	}
}

func (i *Ingester) run() {
	defer i.wg.Done()

	ticker := time.NewTicker(i.opts.FlushInterval)
	defer ticker.Stop()

	batch := make([]Item, 0, i.opts.BatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		i.flush(batch)
		batch = batch[:0]
	}

	for {
		select {
		case item := <-i.queue:
			batch = append(batch, item)
			if len(batch) >= i.opts.BatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-i.stopCh:
			// Drain whatever is already queued, then flush and exit.
			for {
				select {
				case item := <-i.queue:
					batch = append(batch, item)
					if len(batch) >= i.opts.BatchSize {
						flush()
					}
				default:
					flush()
					return
				}
			}
		}
	}
}

func (i *Ingester) flush(items []Item) {
	sessions := make([]store.Session, 0, len(items))
	events := make([]store.Event, 0, len(items))
	identifies := make([]Identify, 0, len(items))

	for _, item := range items {
		if item.Session != nil {
			sessions = append(sessions, *item.Session)
		}
		if item.Event != nil {
			events = append(events, *item.Event)
		}
		if item.Identify != nil {
			identifies = append(identifies, *item.Identify)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if len(sessions) > 0 || len(events) > 0 {
		if err := i.st.WriteBatch(ctx, sessions, events); err != nil {
			i.failed.Add(1)
			i.log.Error("ingest batch failed", "items", len(items), "events", len(events), "err", err)
			return
		}
		i.batches.Add(1)
		i.written.Add(int64(len(events)))
	}

	for _, id := range identifies {
		if err := i.st.UpdateSessionIdentity(ctx, id.WebsiteID, id.SessionID, id.DistinctID, id.Props); err != nil {
			i.failed.Add(1)
			i.log.Error("ingest identify failed", "website", id.WebsiteID, "session", id.SessionID, "err", err)
		}
	}
}
