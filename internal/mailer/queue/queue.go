// Package queue implements the mailer's durable, database-backed ingestion
// queue. The queue lives in the mailer's own SQLite database, independent
// of the core backend's database.
package queue

import (
	"embed"
	"io/fs"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the embedded migrations for the mailer database.
func Migrations() fs.FS {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}
