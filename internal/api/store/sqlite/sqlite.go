// Package sqlite is the SQLite implementation of the core backend's
// persistence interfaces (domain.Store, mailbox.Store, message.Store,
// retention.Store). All SQL for the core database lives in this package.
//
// SQLite-specific behaviour to revisit for PostgreSQL is marked "PG:".
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"io/fs"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the embedded migrations for the core database.
func Migrations() fs.FS {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// Store implements the core persistence interfaces on SQLite.
type Store struct {
	db *sqlitedb.DB
}

// New wraps an open database. Migrations must already be applied.
func New(db *sqlitedb.DB) *Store { return &Store{db: db} }

// DB returns the underlying database (for backups and statistics).
func (s *Store) DB() *sqlitedb.DB { return s.db }

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMs(v int64) time.Time { return time.UnixMilli(v).UTC() }

func nullMs(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMs(v.Int64)
	return &t
}

func optMs(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isUniqueViolation reports a UNIQUE/PRIMARY KEY constraint failure.
// PG: replace with a check for SQLSTATE 23505.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// withTx runs fn in a write transaction (BEGIN IMMEDIATE on SQLite).
func (s *Store) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// placeholders returns "?, ?, ..." for n parameters.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}
