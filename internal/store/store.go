// Package store owns the SQLite database: connection pools, migrations and
// all SQL. It is the only package that talks to the database.
//
// Concurrency model:
//   - exactly one write connection, serialized in Go, so SQLite never has to
//     resolve a write lock between our own goroutines;
//   - a small pool of read-only (query_only) connections for dashboards;
//   - WAL journal + synchronous=NORMAL for throughput.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/Motues/trickle/migrations"
)

// Options tunes the database connections. The zero value is usable via
// DefaultOptions.
type Options struct {
	// ReadConns is the size of the read-only pool.
	ReadConns int
	// BusyTimeout bounds how long SQLite waits on a locked database.
	BusyTimeout time.Duration
	// CacheSizeKiB is the writer connection's page cache, in KiB. SQLite's
	// cache_size pragma is negative to express KiB. Readers use
	// ReadCacheSizeKiB so a small instance does not pay for a large cache on
	// every reporting connection.
	CacheSizeKiB int
	// ReadCacheSizeKiB is the page cache of each read-only connection, in KiB.
	ReadCacheSizeKiB int
	// SkipMigrate is useful for tests that want to exercise migration steps
	// explicitly.
	SkipMigrate bool
	// MigrateBackup writes a consistent snapshot of an existing database before
	// Migrate applies pending migrations. A snapshot failure aborts the upgrade
	// instead of leaving an unbacked-up schema change. New databases and
	// databases without pending migrations are never snapshotted.
	MigrateBackup bool
	// MigrateBackupKeep is how many pre-migration snapshots are kept in the
	// database directory. Values <= 0 use DefaultMigrateBackupKeep.
	MigrateBackupKeep int
	// SkipCloseCheckpoint skips the final WAL checkpoint in Close. Short-lived
	// helpers such as `-backup` use it so they do not wait on a live server's
	// WAL readers while shutting down.
	SkipCloseCheckpoint bool
	// Now supplies the clock for snapshot file names; nil means time.Now.
	Now func() time.Time
	// Logger receives migration snapshot notices; nil means slog.Default().
	Logger *slog.Logger
	// SkipLock lets short-lived maintenance commands (backup and one-off admin
	// flags) open a database that a live server is serving. Server instances
	// leave this false so a second instance fails instead of sharing state.
	SkipLock bool
}

// ErrDatabaseLocked is returned when another process already holds the
// database's instance lock.
var ErrDatabaseLocked = errors.New("store: database is already in use by another Trickle instance")

// DefaultMigrateBackupKeep is how many pre-migration snapshots are retained
// unless TRICKLE_MIGRATE_BACKUP_KEEP says otherwise.
const DefaultMigrateBackupKeep = 3

// DefaultOptions returns the production defaults.
func DefaultOptions() Options {
	return Options{
		ReadConns:         4,
		BusyTimeout:       5 * time.Second,
		CacheSizeKiB:      16 * 1024, // 16 MiB
		ReadCacheSizeKiB:  4 * 1024,  // 4 MiB per reader (4 readers = 16 MiB)
		MigrateBackupKeep: DefaultMigrateBackupKeep,
	}
}

func (o Options) withDefaults() Options {
	d := DefaultOptions()
	if o.ReadConns <= 0 {
		o.ReadConns = d.ReadConns
	}
	if o.BusyTimeout <= 0 {
		o.BusyTimeout = d.BusyTimeout
	}
	if o.CacheSizeKiB <= 0 {
		o.CacheSizeKiB = d.CacheSizeKiB
	}
	if o.ReadCacheSizeKiB <= 0 {
		o.ReadCacheSizeKiB = d.ReadCacheSizeKiB
	}
	if o.MigrateBackupKeep <= 0 {
		o.MigrateBackupKeep = d.MigrateBackupKeep
	}
	return o
}

// Store is the database handle. Create it with Open and release it with Close.
type Store struct {
	path string
	opts Options
	lock *fileLock

	// w is the single write connection. All writes must go through it.
	w *sql.DB
	// r is the read pool. It is opened with query_only so a mistake cannot
	// corrupt data from a reporting query.
	r *sql.DB

	closeOnce sync.Once
	closeErr  error
}

// Open creates (if needed) and opens the SQLite database at path, applies the
// schema migrations unless SkipMigrate is set, and opens the read pool.
//
// The file lives on local disk. WAL mode requires shared memory between
// connections, so network filesystems (NFS/SMB) are not supported.
func Open(path string, opts Options) (*Store, error) {
	opts = opts.withDefaults()

	if path == "" {
		return nil, fmt.Errorf("%w: empty database path", ErrInvalid)
	}
	if path == ":memory:" {
		// A per-connection in-memory database would give the writer and the
		// readers different databases. Tests use temporary files instead.
		return nil, fmt.Errorf("%w: in-memory databases are not supported", ErrInvalid)
	}

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		// The database holds password hashes and every collected event, so the
		// directory is private to the service account rather than world
		// readable.
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("store: create database directory: %w", err)
		}
	}

	s := &Store{path: path, opts: opts}

	if !opts.SkipLock {
		lock, err := lockDatabaseFile(path + ".lock")
		if err != nil {
			return nil, err
		}
		s.lock = lock
	}
	releaseLock := func() {
		if s.lock != nil {
			_ = s.lock.release()
			s.lock = nil
		}
	}

	w, err := sql.Open("sqlite", writeDSN(path, opts))
	if err != nil {
		releaseLock()
		return nil, fmt.Errorf("store: open writer: %w", err)
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	s.w = w

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := w.PingContext(ctx); err != nil {
		_ = w.Close()
		releaseLock()
		return nil, fmt.Errorf("store: ping writer: %w", err)
	}
	// Best effort: SQLite creates the file with the process umask, which is
	// often 0644. Windows and unusual filesystems may not support chmod, and
	// failing to tighten permissions must not stop the server.
	_ = os.Chmod(path, 0o600)

	if !opts.SkipMigrate {
		if err := s.Migrate(ctx); err != nil {
			_ = w.Close()
			releaseLock()
			return nil, err
		}
	}

	r, err := sql.Open("sqlite", readDSN(path, opts))
	if err != nil {
		_ = w.Close()
		releaseLock()
		return nil, fmt.Errorf("store: open reader: %w", err)
	}
	r.SetMaxOpenConns(opts.ReadConns)
	r.SetMaxIdleConns(opts.ReadConns)
	r.SetConnMaxLifetime(0)
	s.r = r

	return s, nil
}

// WriteDSN builds the connection string used by the single writer. Exposed for
// tests that want to inspect pragmas.
func WriteDSN(path string, opts Options) string { return writeDSN(path, opts.withDefaults()) }

func writeDSN(path string, opts Options) string {
	pragmas := []string{
		fmt.Sprintf("busy_timeout(%d)", opts.BusyTimeout.Milliseconds()),
		"foreign_keys(1)",
		fmt.Sprintf("cache_size(-%d)", opts.CacheSizeKiB),
		"temp_store(MEMORY)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
	}
	return dsn(path, pragmas, "")
}

func readDSN(path string, opts Options) string {
	// query_only turns accidental writes on a reporting connection into an
	// error, while still allowing WAL readers to create the -shm file.
	pragmas := []string{
		fmt.Sprintf("busy_timeout(%d)", opts.BusyTimeout.Milliseconds()),
		"foreign_keys(1)",
		fmt.Sprintf("cache_size(-%d)", opts.ReadCacheSizeKiB),
		"temp_store(MEMORY)",
		"query_only(1)",
	}
	return dsn(path, pragmas, "")
}

func dsn(path string, pragmas []string, extra string) string {
	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	if extra != "" {
		q.Add("mode", extra)
	}
	// SQLite URI filenames are slash separated on every platform and use
	// percent-encoding for reserved characters. Escape the whole path instead
	// of hand-replacing spaces so '#', '?', '%' and non-ASCII bytes survive the
	// URI parser unchanged.
	slash := filepath.ToSlash(path)
	var base string
	if filepath.IsAbs(path) || strings.HasPrefix(slash, "/") {
		// A Windows drive path such as C:/dir/data.db needs a leading slash in
		// the URI (file:///C:/dir/data.db), while Unix absolute paths already
		// start with one.
		if !strings.HasPrefix(slash, "/") {
			slash = "/" + slash
		}
		base = "file://" + (&url.URL{Path: slash}).EscapedPath()
	} else {
		// Relative paths must not gain a "//" authority: file:data.db.
		base = "file:" + (&url.URL{Path: slash}).EscapedPath()
	}
	return base + "?" + q.Encode()
}

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// Writer returns the single write connection. Never write through Reader.
func (s *Store) Writer() *sql.DB { return s.w }

// Reader returns the read-only pool.
func (s *Store) Reader() *sql.DB { return s.r }

// Close checkpoints the WAL and closes both pools. It is safe to call twice.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		var errs []error
		if s.w != nil && !s.opts.SkipCloseCheckpoint {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			// TRUNCATE keeps the -wal file from growing across restarts.
			_, err := s.w.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
			if err != nil {
				errs = append(errs, fmt.Errorf("store: checkpoint: %w", err))
			}
			cancel()
		}
		if s.r != nil {
			if err := s.r.Close(); err != nil {
				errs = append(errs, fmt.Errorf("store: close readers: %w", err))
			}
		}
		if s.w != nil {
			if err := s.w.Close(); err != nil {
				errs = append(errs, fmt.Errorf("store: close writer: %w", err))
			}
		}
		if s.lock != nil {
			if err := s.lock.release(); err != nil {
				errs = append(errs, fmt.Errorf("store: release database lock: %w", err))
			}
			s.lock = nil
		}
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}

var gooseOnce struct {
	sync.Once
	err error
}

func initGoose() error {
	gooseOnce.Do(func() {
		goose.SetLogger(goose.NopLogger())
		goose.SetBaseFS(migrations.FS)
		gooseOnce.err = goose.SetDialect("sqlite3")
	})
	return gooseOnce.err
}

// Migrate applies all pending migrations. It is idempotent: running it on an
// up-to-date database is a no-op.
func (s *Store) Migrate(ctx context.Context) error {
	if err := initGoose(); err != nil {
		return fmt.Errorf("store: init migrations: %w", err)
	}
	if s.opts.MigrateBackup {
		if err := s.backupBeforeMigrate(ctx); err != nil {
			return err
		}
	}
	if err := goose.UpContext(ctx, s.w, "."); err != nil {
		return fmt.Errorf("store: migrate up: %w", err)
	}
	if err := s.backfillAttribution(ctx); err != nil {
		return fmt.Errorf("store: backfill attribution: %w", err)
	}
	if err := s.backfillClickIDs(ctx); err != nil {
		return fmt.Errorf("store: backfill click ids: %w", err)
	}
	return nil
}

// MigrateDown rolls every migration back. Only used by tests and by
// `trickle -migrate-down`, never by the server.
func (s *Store) MigrateDown(ctx context.Context) error {
	if err := initGoose(); err != nil {
		return fmt.Errorf("store: init migrations: %w", err)
	}
	if err := goose.DownToContext(ctx, s.w, ".", 0); err != nil {
		return fmt.Errorf("store: migrate down: %w", err)
	}
	return nil
}

// SchemaVersion reports the current migration version (0 on an empty database).
func (s *Store) SchemaVersion(ctx context.Context) (int64, error) {
	var exists int
	err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'`,
	).Scan(&exists)
	if err != nil {
		return 0, fmt.Errorf("store: schema version: %w", err)
	}
	if exists == 0 {
		return 0, nil
	}

	var version int64
	err = s.w.QueryRowContext(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("store: schema version: %w", err)
	}
	return version, nil
}

// Ping verifies the writer connection is alive.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.w.PingContext(ctx); err != nil {
		return fmt.Errorf("store: ping: %w", err)
	}
	return nil
}

// IntegrityCheck runs SQLite's integrity_check and returns nil when the
// database reports "ok".
func (s *Store) IntegrityCheck(ctx context.Context) error {
	var result string
	if err := s.w.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return fmt.Errorf("store: integrity check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("store: integrity check failed: %s", result)
	}
	return nil
}

// JournalMode reports the active journal mode, mostly for diagnostics.
func (s *Store) JournalMode(ctx context.Context) (string, error) {
	var mode string
	if err := s.w.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return "", fmt.Errorf("store: journal mode: %w", err)
	}
	return mode, nil
}

// VacuumInto writes a consistent snapshot of the database to dst. The target
// must not exist.
func (s *Store) VacuumInto(ctx context.Context, dst string) error {
	if dst == "" {
		return fmt.Errorf("%w: empty backup path", ErrInvalid)
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%w: backup target already exists: %s", ErrConflict, dst)
	}
	if dir := filepath.Dir(dst); dir != "" && dir != "." {
		// Backups contain password hashes and every collected event, so a new
		// backup directory is private to the service account like the database
		// directory.
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("store: create backup directory: %w", err)
		}
	}
	// VACUUM INTO does not accept a bound parameter in all SQLite builds, so
	// the literal is escaped instead.
	quoted := "'" + strings.ReplaceAll(dst, "'", "''") + "'"
	if _, err := s.w.ExecContext(ctx, "VACUUM INTO "+quoted); err != nil {
		return fmt.Errorf("store: vacuum into: %w", err)
	}
	// The snapshot contains password hashes and every collected event, so keep
	// it private to the service account like the live database.
	_ = os.Chmod(dst, 0o600)
	return nil
}

// IsBusy reports whether err is SQLite's SQLITE_BUSY/locked error.
func IsBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "sqlite_busy")
}
