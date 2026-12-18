// Package store is the persistence boundary of the core backend. Business
// modules depend on the interfaces defined here, never on SQL. The SQLite
// implementation and its migrations live alongside; a PostgreSQL
// implementation would provide its own migrations and satisfy the same
// interfaces.
package store

import (
	"embed"
	"io/fs"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the embedded SQLite migrations for the core database.
func Migrations() fs.FS {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic(err) // embedded path is fixed at compile time
	}
	return sub
}
