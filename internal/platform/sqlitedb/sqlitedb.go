// Package sqlitedb opens SQLite databases with Tempora's standard settings
// and runs embedded migrations. All SQLite-specific connection behaviour is
// centralised here so that a PostgreSQL implementation only needs to
// replace this package and the store implementations, not business logic.
//
// Concurrency model: SQLite permits one writer at a time. DB.W is a pool
// limited to a single connection, so application writes are serialised in
// process rather than contending on the file lock. DB.R is a small pool of
// read-only connections that run concurrently under WAL.
package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// DB holds the writer and reader pools for one SQLite file.
type DB struct {
	W    *sql.DB
	R    *sql.DB
	path string
}

// Options tune the connection pools.
type Options struct {
	ReadConns   int           // concurrent read connections (default 4)
	BusyTimeout time.Duration // how long to wait on a locked database (default 5s)
}

func dsn(path string, busy time.Duration, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busy.Milliseconds()))
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "temp_store(MEMORY)")
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	} else {
		// BEGIN IMMEDIATE takes the write lock up front, avoiding
		// SQLITE_BUSY upgrades in the middle of a transaction.
		q.Set("_txlock", "immediate")
	}
	return path + "?" + q.Encode()
}

// Open opens (creating if necessary) the database at path.
func Open(ctx context.Context, path string, opts Options) (*DB, error) {
	if opts.ReadConns <= 0 {
		opts.ReadConns = 4
	}
	if opts.BusyTimeout <= 0 {
		opts.BusyTimeout = 5 * time.Second
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	w, err := sql.Open("sqlite", dsn(path, opts.BusyTimeout, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxIdleTime(0)

	// Open the writer first so the file and WAL mode exist before readers.
	if err := w.PingContext(ctx); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}

	r, err := sql.Open("sqlite", dsn(path, opts.BusyTimeout, true))
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(opts.ReadConns)
	r.SetMaxIdleConns(opts.ReadConns)
	if err := r.PingContext(ctx); err != nil {
		_ = w.Close()
		_ = r.Close()
		return nil, fmt.Errorf("open read pool: %w", err)
	}
	return &DB{W: w, R: r, path: path}, nil
}

// Path returns the database file path.
func (db *DB) Path() string { return db.path }

// Ping verifies that both pools are usable.
func (db *DB) Ping(ctx context.Context) error {
	return errors.Join(db.W.PingContext(ctx), db.R.PingContext(ctx))
}

// Close runs PRAGMA optimize and closes both pools.
func (db *DB) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = db.W.ExecContext(ctx, "PRAGMA optimize")
	return errors.Join(db.R.Close(), db.W.Close())
}

// SizeBytes returns the combined size of the database and its WAL file.
func (db *DB) SizeBytes() (int64, error) {
	var total int64
	for _, suffix := range []string{"", "-wal"} {
		st, err := os.Stat(db.path + suffix)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, err
		}
		total += st.Size()
	}
	return total, nil
}

// MigrationStatus summarises the schema state for readiness checks.
type MigrationStatus struct {
	Current int64 `json:"current"`
	Latest  int64 `json:"latest"`
	Pending int   `json:"pending"`
}

func provider(db *sql.DB, migrations fs.FS) (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectSQLite3, db, migrations)
}

// ErrSchemaNewer means a newer release has migrated the database. An older
// release does not know that schema and must not run against it: rolling
// back across a migration means restoring the backup taken before the
// update.
var ErrSchemaNewer = errors.New("database schema is newer than this release")

// Migrate applies all pending migrations from the given filesystem. It
// refuses (ErrSchemaNewer) a database migrated beyond the latest of them.
func (db *DB) Migrate(ctx context.Context, migrations fs.FS) (MigrationStatus, error) {
	p, err := provider(db.W, migrations)
	if err != nil {
		return MigrationStatus{}, fmt.Errorf("load migrations: %w", err)
	}
	current, err := p.GetDBVersion(ctx)
	if err != nil {
		return MigrationStatus{}, fmt.Errorf("read schema version: %w", err)
	}
	var latest int64
	if src := p.ListSources(); len(src) > 0 {
		latest = src[len(src)-1].Version
	}
	if current > latest {
		return MigrationStatus{Current: current, Latest: latest}, fmt.Errorf(
			"%w (database at version %d, this release knows up to %d): run the newer release, or restore the backup taken before the update",
			ErrSchemaNewer, current, latest)
	}
	if _, err := p.Up(ctx); err != nil {
		return MigrationStatus{}, fmt.Errorf("apply migrations: %w", err)
	}
	return db.Status(ctx, migrations)
}

// Status reports the current and latest migration versions.
func (db *DB) Status(ctx context.Context, migrations fs.FS) (MigrationStatus, error) {
	p, err := provider(db.W, migrations)
	if err != nil {
		return MigrationStatus{}, err
	}
	statuses, err := p.Status(ctx)
	if err != nil {
		return MigrationStatus{}, err
	}
	var st MigrationStatus
	for _, s := range statuses {
		if s.Source.Version > st.Latest {
			st.Latest = s.Source.Version
		}
		if s.State == goose.StatePending {
			st.Pending++
		}
	}
	st.Current, err = p.GetDBVersion(ctx)
	return st, err
}

// BackupTo writes a consistent, compacted copy of the database to dest
// (which must not exist) using VACUUM INTO. It uses its own connection:
// the reader pool is query-only and the single writer must stay free. In
// WAL mode the copy is a read transaction, so writers are not blocked.
func (db *DB) BackupTo(ctx context.Context, dest string) error {
	c, err := sql.Open("sqlite", dsn(db.path, 5*time.Second, false))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_, err = c.ExecContext(ctx, `VACUUM INTO ?`, dest)
	return err
}
