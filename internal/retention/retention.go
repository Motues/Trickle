// Package retention deletes analytics data that is older than the configured
// retention window. It runs as a low-priority background job on the single
// SQLite writer: rows are removed in short batched statements with a pause
// between batches, so ingestion keeps getting turns and a shutdown or pause
// stops the job at the next batch boundary.
//
// The job is disabled by default (RetentionDays == 0). Pausing is persisted in
// app_setting so a restart does not silently resume deleting data.
package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// Sentinel errors returned by RunOnce and the pause/resume operations.
var (
	ErrDisabled = errors.New("retention: disabled")
	ErrPaused   = errors.New("retention: paused")
	ErrBusy     = errors.New("retention: cleanup already running")
)

// Defaults for the background job. RetentionDays and VacuumThreshold are
// deliberately not defaulted here: the caller passes the resolved
// configuration (0 keeps cleanup or automatic VACUUM off).
const (
	DefaultInterval  = time.Hour
	DefaultBatchSize = 2000
	// DefaultBatchPause is the quiet period between batches so the ingest
	// writer can commit queued events between delete statements.
	DefaultBatchPause = 5 * time.Millisecond

	// pausedSettingKey stores whether automatic cleanup is paused. Keeping it
	// in the database means a restart after pausing does not resume deletion.
	pausedSettingKey = "retention.paused"
)

// Options configures a Manager.
type Options struct {
	// RetentionDays deletes events and sessions older than this many days.
	// Zero disables cleanup. The retention job never runs when zero.
	RetentionDays int
	// ErrorsEnabled enables browser-error storage; error retention only runs
	// when this is true and ErrorRetentionDays is positive.
	ErrorsEnabled bool
	// ErrorRetentionDays deletes error events older than this many days,
	// independently of RetentionDays.
	ErrorRetentionDays int
	// Interval is how often the scheduler runs. Zero uses DefaultInterval.
	Interval time.Duration
	// BatchSize bounds rows deleted per statement. Zero uses DefaultBatchSize.
	BatchSize int
	// VacuumThreshold is the number of deleted rows (since startup or the last
	// VACUUM) that triggers a space-reclaiming VACUUM after a cleanup. Zero
	// disables automatic VACUUM.
	VacuumThreshold int
	// BatchPause is the pause between delete statements. Zero uses
	// DefaultBatchPause; negative disables the pause (tests only).
	BatchPause time.Duration
	// Now is injectable for deterministic retention cutoffs.
	Now func() time.Time
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

func (o Options) withDefaults() Options {
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	if o.BatchSize <= 0 {
		o.BatchSize = DefaultBatchSize
	}
	if o.BatchPause == 0 {
		o.BatchPause = DefaultBatchPause
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

// Result describes one cleanup run.
type Result struct {
	// Cutoff is the unix second before which rows were eligible.
	Cutoff          int64
	EventsDeleted   int64
	SessionsDeleted int64
	ErrorsDeleted   int64
	Batches         int
	Vacuumed        bool
	Duration        time.Duration
}

// Status is the storage and retention snapshot exposed by the settings API.
// It never includes filesystem paths.
type Status struct {
	RetentionDays         int    `json:"retentionDays"`
	ErrorsEnabled         bool   `json:"errorsEnabled"`
	ErrorRetentionDays    int    `json:"errorRetentionDays"`
	Enabled               bool   `json:"enabled"`
	IntervalSeconds       int64  `json:"intervalSeconds"`
	BatchSize             int    `json:"batchSize"`
	VacuumThreshold       int    `json:"vacuumThreshold"`
	DatabaseBytes         int64  `json:"databaseBytes"`
	WALBytes              int64  `json:"walBytes"`
	TotalBytes            int64  `json:"totalBytes"`
	Events                int64  `json:"events"`
	Sessions              int64  `json:"sessions"`
	OldestEventAt         int64  `json:"oldestEventAt"`
	NewestEventAt         int64  `json:"newestEventAt"`
	Running               bool   `json:"running"`
	Paused                bool   `json:"paused"`
	LastCleanupAt         int64  `json:"lastCleanupAt"`
	LastCleanupDurationMs int64  `json:"lastCleanupDurationMs"`
	LastCleanupEvents     int64  `json:"lastCleanupEvents"`
	LastCleanupSessions   int64  `json:"lastCleanupSessions"`
	LastCleanupErrors     int64  `json:"lastCleanupErrors"`
	LastCleanupError      string `json:"lastCleanupError,omitempty"`
	TotalEventsDeleted    int64  `json:"totalEventsDeleted"`
	TotalSessionsDeleted  int64  `json:"totalSessionsDeleted"`
	TotalErrorsDeleted    int64  `json:"totalErrorsDeleted"`
	LastVacuumAt          int64  `json:"lastVacuumAt"`
	VacuumCount           int64  `json:"vacuumCount"`
}

// Manager owns the cleanup scheduler and the observable state.
type Manager struct {
	st   *store.Store
	opts Options
	log  *slog.Logger
	now  func() time.Time

	mu        sync.Mutex
	paused    bool
	running   bool
	runCancel context.CancelFunc

	lastRunAt          time.Time
	lastRunDuration    time.Duration
	lastEvents         int64
	lastSessions       int64
	lastErrors         int64
	lastError          string
	totalEvents        int64
	totalSessions      int64
	totalErrors        int64
	lastVacuumAt       time.Time
	vacuumCount        int64
	deletedSinceVacuum int64

	startOnce sync.Once
	stopOnce  sync.Once
	stopCh    chan struct{}
	triggerCh chan struct{}
	wg        sync.WaitGroup

	// afterBatch is a test hook called after each non-empty delete batch.
	afterBatch func()
}

// New builds a manager. Call Start to run it in the background; tests and
// one-off tools can call RunOnce directly.
func New(st *store.Store, opts Options) *Manager {
	opts = opts.withDefaults()
	return &Manager{
		st:     st,
		opts:   opts,
		log:    opts.Logger,
		now:    opts.Now,
		stopCh: make(chan struct{}),
		// One slot: Resume and the scheduler never block on each other, and a
		// duplicate wake-up collapses into the next normal run.
		triggerCh: make(chan struct{}, 1),
	}
}

// Enabled reports whether a retention window is configured.
func (m *Manager) Enabled() bool {
	return m.opts.RetentionDays > 0 || (m.opts.ErrorsEnabled && m.opts.ErrorRetentionDays > 0)
}

// Start loads the persisted pause flag and launches the scheduler. It is safe
// to call once; an initial cleanup runs immediately unless paused.
func (m *Manager) Start() {
	m.startOnce.Do(func() {
		m.loadPaused()
		m.wg.Add(1)
		go m.loop()
	})
}

func (m *Manager) loadPaused() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := m.st.GetSetting(ctx, pausedSettingKey)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			m.log.Warn("read retention pause state; assuming running", "err", err)
		}
		return
	}
	if raw == "true" {
		m.mu.Lock()
		m.paused = true
		m.mu.Unlock()
	}
}

func (m *Manager) loop() {
	defer m.wg.Done()

	m.runScheduled()
	ticker := time.NewTicker(m.opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.runScheduled()
		case <-m.triggerCh:
			m.runScheduled()
		}
	}
}

func (m *Manager) runScheduled() {
	select {
	case <-m.stopCh:
		return
	default:
	}
	if _, err := m.RunOnce(context.Background()); err != nil {
		switch {
		case errors.Is(err, ErrPaused), errors.Is(err, ErrBusy), errors.Is(err, ErrDisabled):
			// Expected states, not failures.
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			m.log.Debug("retention cleanup interrupted", "err", err)
		default:
			m.log.Error("retention cleanup failed", "err", err)
		}
	}
}

// Stop cancels an in-flight cleanup at the next batch boundary and waits for
// the scheduler to exit. It is safe to call more than once.
func (m *Manager) Stop(ctx context.Context) error {
	m.stopOnce.Do(func() {
		close(m.stopCh)
		m.mu.Lock()
		cancel := m.runCancel
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	})
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Pause prevents new cleanup runs and asks an in-flight run to stop before its
// next batch. The flag is persisted so a restart stays paused.
func (m *Manager) Pause(ctx context.Context) error {
	m.mu.Lock()
	m.paused = true
	cancel := m.runCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if err := m.st.SetSetting(ctx, pausedSettingKey, "true"); err != nil {
		return fmt.Errorf("retention: persist pause: %w", err)
	}
	return nil
}

// Resume clears the pause flag and wakes the scheduler so cleanup starts
// without waiting for the next full interval.
func (m *Manager) Resume(ctx context.Context) error {
	m.mu.Lock()
	m.paused = false
	m.mu.Unlock()
	if err := m.st.SetSetting(ctx, pausedSettingKey, "false"); err != nil {
		return fmt.Errorf("retention: persist resume: %w", err)
	}
	select {
	case m.triggerCh <- struct{}{}:
	default:
	}
	return nil
}

// RunOnce executes a cleanup now. It returns ErrDisabled when no retention
// window is configured, ErrPaused while paused, and ErrBusy when another run is
// already in progress. A cancelled context or Pause stops the run at the next
// batch boundary and returns the partial Result.
func (m *Manager) RunOnce(ctx context.Context) (Result, error) {
	if !m.Enabled() {
		return Result{}, ErrDisabled
	}

	m.mu.Lock()
	if m.paused {
		m.mu.Unlock()
		return Result{}, ErrPaused
	}
	if m.running {
		m.mu.Unlock()
		return Result{}, ErrBusy
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.running = true
	m.runCancel = cancel
	m.mu.Unlock()

	defer func() {
		cancel()
		m.mu.Lock()
		m.running = false
		m.runCancel = nil
		m.mu.Unlock()
	}()

	return m.execute(runCtx)
}

func (m *Manager) execute(ctx context.Context) (Result, error) {
	start := m.now()
	wallStart := time.Now()
	result := Result{Cutoff: start.Unix() - int64(m.opts.RetentionDays)*86400}

	var runErr error
	if m.opts.RetentionDays > 0 {
		runErr = m.deleteEvents(ctx, &result)
		if runErr == nil {
			runErr = m.deleteSessions(ctx, &result)
		}
	}
	if runErr == nil && m.opts.ErrorsEnabled && m.opts.ErrorRetentionDays > 0 {
		runErr = m.deleteErrors(ctx, &result)
	}
	var vacuumErr string

	// Space reclamation only after a run that actually freed rows and only
	// when the cumulative threshold is reached. VACUUM blocks the writer, so
	// a failure is reported in the status but does not undo the deletions.
	if runErr == nil && ctx.Err() == nil && m.opts.VacuumThreshold > 0 {
		var doVacuum bool
		m.mu.Lock()
		m.deletedSinceVacuum += result.EventsDeleted + result.SessionsDeleted + result.ErrorsDeleted
		doVacuum = m.deletedSinceVacuum >= int64(m.opts.VacuumThreshold)
		m.mu.Unlock()
		if doVacuum {
			m.log.Info("reclaiming database space", "threshold", m.opts.VacuumThreshold)
			if err := m.st.ReclaimSpace(ctx); err != nil {
				m.log.Error("reclaim database space", "err", err)
				vacuumErr = fmt.Sprintf("reclaim space: %v", err)
			} else {
				result.Vacuumed = true
				m.mu.Lock()
				m.deletedSinceVacuum = 0
				m.lastVacuumAt = m.now()
				m.vacuumCount++
				m.mu.Unlock()
				m.log.Info("database space reclaimed")
			}
		}
	}

	finish := m.now()
	result.Duration = time.Since(wallStart)

	m.mu.Lock()
	m.lastRunAt = finish
	m.lastRunDuration = result.Duration
	m.lastEvents = result.EventsDeleted
	m.lastSessions = result.SessionsDeleted
	m.lastErrors = result.ErrorsDeleted
	m.totalEvents += result.EventsDeleted
	m.totalSessions += result.SessionsDeleted
	m.totalErrors += result.ErrorsDeleted
	if runErr == nil {
		m.lastError = vacuumErr
	} else if !isCancellation(runErr) {
		m.lastError = runErr.Error()
	}
	paused := m.paused
	m.mu.Unlock()

	if runErr == nil {
		if result.EventsDeleted > 0 || result.SessionsDeleted > 0 || result.ErrorsDeleted > 0 || result.Vacuumed {
			m.log.Info("retention cleanup finished",
				"events", result.EventsDeleted,
				"sessions", result.SessionsDeleted,
				"errors", result.ErrorsDeleted,
				"batches", result.Batches,
				"duration", result.Duration,
				"vacuumed", result.Vacuumed,
			)
		}
		return result, nil
	}
	if errors.Is(runErr, context.Canceled) && paused {
		return result, ErrPaused
	}
	return result, runErr
}

func (m *Manager) deleteEvents(ctx context.Context, result *Result) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := m.st.DeleteEventsBefore(ctx, result.Cutoff, m.opts.BatchSize)
		if err != nil {
			return fmt.Errorf("delete events: %w", err)
		}
		if n > 0 {
			result.EventsDeleted += n
			result.Batches++
			if m.afterBatch != nil {
				m.afterBatch()
			}
		}
		if n < int64(m.opts.BatchSize) {
			return nil
		}
		if err := m.batchPause(ctx); err != nil {
			return err
		}
	}
}

func (m *Manager) deleteSessions(ctx context.Context, result *Result) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := m.st.DeleteSessionsBefore(ctx, result.Cutoff, m.opts.BatchSize)
		if err != nil {
			return fmt.Errorf("delete sessions: %w", err)
		}
		if n > 0 {
			result.SessionsDeleted += n
			result.Batches++
			if m.afterBatch != nil {
				m.afterBatch()
			}
		}
		if n < int64(m.opts.BatchSize) {
			return nil
		}
		if err := m.batchPause(ctx); err != nil {
			return err
		}
	}
}

func (m *Manager) deleteErrors(ctx context.Context, result *Result) error {
	cutoff := m.now().Unix() - int64(m.opts.ErrorRetentionDays)*86400
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := m.st.DeleteErrorsBefore(ctx, cutoff, m.opts.BatchSize)
		if err != nil {
			return fmt.Errorf("delete error events: %w", err)
		}
		if n > 0 {
			result.ErrorsDeleted += n
			result.Batches++
			if m.afterBatch != nil {
				m.afterBatch()
			}
		}
		if n < int64(m.opts.BatchSize) {
			break
		}
		if err := m.batchPause(ctx); err != nil {
			return err
		}
	}

	// A fingerprint with no remaining event has no live issue; drop its status
	// so a later regression starts from a clean unresolved row.
	if _, err := m.st.DeleteOrphanErrorIssues(ctx); err != nil {
		return fmt.Errorf("delete orphan error issues: %w", err)
	}
	return nil
}

func (m *Manager) batchPause(ctx context.Context) error {
	if m.opts.BatchPause <= 0 {
		return nil
	}
	timer := time.NewTimer(m.opts.BatchPause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Status returns the current storage sizes, row counts and cleanup state.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	stats, err := m.st.StorageStats(ctx)
	if err != nil {
		return Status{}, err
	}

	status := Status{
		RetentionDays:      m.opts.RetentionDays,
		ErrorsEnabled:      m.opts.ErrorsEnabled,
		ErrorRetentionDays: m.opts.ErrorRetentionDays,
		Enabled:            m.Enabled(),
		IntervalSeconds:    int64((m.opts.Interval + time.Second - 1) / time.Second),
		BatchSize:          m.opts.BatchSize,
		VacuumThreshold:    m.opts.VacuumThreshold,
		DatabaseBytes:      stats.DatabaseBytes,
		WALBytes:           stats.WALBytes,
		TotalBytes:         stats.DatabaseBytes + stats.WALBytes,
		Events:             stats.Events,
		Sessions:           stats.Sessions,
		OldestEventAt:      stats.OldestEventAt,
		NewestEventAt:      stats.NewestEventAt,
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	status.Running = m.running
	status.Paused = m.paused
	if !m.lastRunAt.IsZero() {
		status.LastCleanupAt = m.lastRunAt.Unix()
	}
	status.LastCleanupDurationMs = m.lastRunDuration.Milliseconds()
	status.LastCleanupEvents = m.lastEvents
	status.LastCleanupSessions = m.lastSessions
	status.LastCleanupErrors = m.lastErrors
	status.LastCleanupError = m.lastError
	status.TotalEventsDeleted = m.totalEvents
	status.TotalSessionsDeleted = m.totalSessions
	status.TotalErrorsDeleted = m.totalErrors
	if !m.lastVacuumAt.IsZero() {
		status.LastVacuumAt = m.lastVacuumAt.Unix()
	}
	status.VacuumCount = m.vacuumCount
	return status, nil
}

func isCancellation(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
