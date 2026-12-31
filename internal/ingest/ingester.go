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
	"fmt"
	"log/slog"
	"strings"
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
	Error    *store.ErrorEvent
	// flush is an internal barrier item: when the writer reaches it, every
	// earlier queued item has been committed and the channel is closed.
	flush chan struct{}
}

// Options tunes the queue and flush cadence.
type Options struct {
	QueueSize     int
	BatchSize     int
	FlushInterval time.Duration
	Logger        *slog.Logger
	// MaxAttempts bounds how many times a failed batch/identify write is tried
	// (including the first attempt).
	MaxAttempts int
	// RetryBaseDelay and RetryMaxDelay control the exponential backoff between
	// attempts. They are variables for tests.
	RetryBaseDelay time.Duration
	RetryMaxDelay  time.Duration
	// OnWriteFailure is called after a batch or identify write is finally
	// dropped. It must return quickly; webhook dispatch is asynchronous.
	OnWriteFailure func(WriteFailure)
}

// WriteFailure describes a batch or identify write that exhausted its retries.
type WriteFailure struct {
	Kind      string
	WebsiteID string
	Events    int
	Sessions  int
	Attempts  int
	Err       string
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
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 5
	}
	if o.RetryBaseDelay <= 0 {
		o.RetryBaseDelay = 50 * time.Millisecond
	}
	if o.RetryMaxDelay <= 0 {
		o.RetryMaxDelay = 2 * time.Second
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

// Stats is a point-in-time snapshot for health checks.
type Stats struct {
	QueueDepth     int   `json:"queueDepth"`
	Enqueued       int64 `json:"enqueued"`
	Written        int64 `json:"written"`
	Batches        int64 `json:"batches"`
	Failed         int64 `json:"failed"`
	BatchFailed    int64 `json:"batchFailed"`
	IdentifyFailed int64 `json:"identifyFailed"`
	Dropped        int64 `json:"dropped"`
	Retries        int64 `json:"retries"`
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
	// admission serializes Submit's check-and-enqueue against Stop: a Submit
	// that has been admitted always finishes enqueueing before Stop closes
	// stopCh, and a Submit arriving after Stop sees stopping and is rejected.
	admission sync.RWMutex

	enqueued       atomic.Int64
	written        atomic.Int64
	batches        atomic.Int64
	failed         atomic.Int64
	batchFailed    atomic.Int64
	identifyFailed atomic.Int64
	dropped        atomic.Int64
	retries        atomic.Int64

	// writeBatch and updateIdentity are seams for failure-injection tests.
	writeBatch     func(context.Context, []store.Session, []store.Event) error
	updateIdentity func(context.Context, string, string, string, string) error
	insertError    func(context.Context, store.ErrorEvent) (bool, error)
}

// New creates an ingester. Call Start before serving traffic.
func New(st *store.Store, opts Options) *Ingester {
	opts = opts.withDefaults()
	i := &Ingester{
		st:             st,
		opts:           opts,
		log:            opts.Logger,
		queue:          make(chan Item, opts.QueueSize),
		stopCh:         make(chan struct{}),
		writeBatch:     st.WriteBatch,
		updateIdentity: st.UpdateSessionIdentity,
		insertError:    st.InsertErrorEvent,
	}
	return i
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
	if item.Session == nil && item.Event == nil && item.Identify == nil && item.Error == nil {
		return nil
	}

	// Hold the read lock across the channel send so Stop cannot close stopCh
	// and let the writer drain while this item is still in flight between the
	// stopping check and the enqueue.
	i.admission.RLock()
	defer i.admission.RUnlock()
	if i.stopping.Load() {
		return ErrClosed
	}

	select {
	case i.queue <- item:
		i.enqueued.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Flush waits until every item submitted before the call has been written to
// the database. It is used by destructive operations such as a privacy
// deletion so queued events cannot arrive after the rows are removed. It takes
// the admission write lock while enqueueing the barrier, so an in-flight
// Submit either enqueues before the barrier (and is flushed) or waits until
// Flush returns; a request accepted after that is new data and can recreate a
// deleted visitor if they keep browsing.
func (i *Ingester) Flush(ctx context.Context) error {
	i.admission.Lock()
	defer i.admission.Unlock()
	if i.stopping.Load() {
		return ErrClosed
	}
	ack := make(chan struct{})
	select {
	case i.queue <- Item{flush: ack}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-ack:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stop drains the queue and flushes the final batch.
func (i *Ingester) Stop(ctx context.Context) error {
	i.admission.Lock()
	i.stopping.Store(true)
	i.stopOnce.Do(func() { close(i.stopCh) })
	i.admission.Unlock()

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
		QueueDepth:     len(i.queue),
		Enqueued:       i.enqueued.Load(),
		Written:        i.written.Load(),
		Batches:        i.batches.Load(),
		Failed:         i.failed.Load(),
		BatchFailed:    i.batchFailed.Load(),
		IdentifyFailed: i.identifyFailed.Load(),
		Dropped:        i.dropped.Load(),
		Retries:        i.retries.Load(),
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
	// handle processes one queued item. A flush barrier first commits the
	// current partial batch so the barrier's ack covers everything before it.
	handle := func(item Item) {
		if item.flush != nil {
			flush()
			close(item.flush)
			return
		}
		batch = append(batch, item)
		if len(batch) >= i.opts.BatchSize {
			flush()
		}
	}

	for {
		select {
		case item := <-i.queue:
			handle(item)
		case <-ticker.C:
			flush()
		case <-i.stopCh:
			// Drain whatever is already queued, then flush and exit.
			for {
				select {
				case item := <-i.queue:
					handle(item)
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
	errorsList := make([]store.ErrorEvent, 0, len(items))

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
		if item.Error != nil {
			errorsList = append(errorsList, *item.Error)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if len(sessions) > 0 || len(events) > 0 {
		err := i.withRetry(ctx, "batch", func() error {
			return i.writeBatch(ctx, sessions, events)
		})
		if err != nil {
			i.failed.Add(1)
			i.batchFailed.Add(1)
			i.dropped.Add(int64(len(events)))
			i.log.Error("ingest batch dropped",
				"items", len(items), "events", len(events), "sessions", len(sessions),
				"attempts", i.opts.MaxAttempts, "dropped", len(events), "err", err)
			i.notifyFailure(WriteFailure{
				Kind: "batch", Events: len(events), Sessions: len(sessions),
				Attempts: i.opts.MaxAttempts, Err: truncateFailureError(err),
			})
			return
		}
		i.batches.Add(1)
		i.written.Add(int64(len(events)))
	}

	for _, id := range identifies {
		iden := id
		err := i.withRetry(ctx, "identify", func() error {
			return i.updateIdentity(ctx, iden.WebsiteID, iden.SessionID, iden.DistinctID, iden.Props)
		})
		if err != nil {
			i.failed.Add(1)
			i.identifyFailed.Add(1)
			i.log.Error("ingest identify failed",
				"website", id.WebsiteID, "session", id.SessionID,
				"attempts", i.opts.MaxAttempts, "err", err)
			i.notifyFailure(WriteFailure{
				Kind: "identify", WebsiteID: id.WebsiteID,
				Attempts: i.opts.MaxAttempts, Err: truncateFailureError(err),
			})
		}
	}

	for _, errorEvent := range errorsList {
		event := errorEvent
		if _, err := i.insertError(ctx, event); err != nil {
			i.failed.Add(1)
			i.log.Error("ingest error event failed", "website", event.WebsiteID, "err", err)
		}
	}
}

func (i *Ingester) notifyFailure(failure WriteFailure) {
	if i.opts.OnWriteFailure != nil {
		i.opts.OnWriteFailure(failure)
	}
}

func truncateFailureError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.Join(strings.Fields(err.Error()), " ")
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}

// withRetry retries fn on transient storage errors with exponential backoff.
// WriteBatch is transactional, so retrying the same batch after a failed
// commit cannot duplicate events: SQLite rolls the failed transaction back
// before the error is returned.
func (i *Ingester) withRetry(ctx context.Context, kind string, fn func() error) error {
	delay := i.opts.RetryBaseDelay
	for attempt := 1; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		if attempt >= i.opts.MaxAttempts || !isRetryable(err) || ctx.Err() != nil {
			return err
		}

		i.retries.Add(1)
		i.log.Warn("ingest write failed; retrying",
			"kind", kind, "attempt", attempt, "maxAttempts", i.opts.MaxAttempts,
			"delay", delay, "err", err)

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%w: %w", err, ctx.Err())
		case <-timer.C:
		}
		delay *= 2
		if delay > i.opts.RetryMaxDelay {
			delay = i.opts.RetryMaxDelay
		}
	}
}

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if store.IsBusy(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "disk i/o error") ||
		strings.Contains(msg, "sqlite_ioerr")
}
