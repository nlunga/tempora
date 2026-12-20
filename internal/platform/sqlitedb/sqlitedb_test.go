package sqlitedb

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
)

var testMigrations = fstest.MapFS{
	"00001_init.sql": {Data: []byte(`-- +goose Up
CREATE TABLE parent (id TEXT PRIMARY KEY) STRICT;
CREATE TABLE child (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parent(id) ON DELETE CASCADE
) STRICT;
-- +goose Down
DROP TABLE child;
DROP TABLE parent;
`)},
	"00002_counter.sql": {Data: []byte(`-- +goose Up
CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL) STRICT;
INSERT INTO counter (id, n) VALUES (1, 0);
-- +goose Down
DROP TABLE counter;
`)},
}

func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "sub", "t.db"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigrateAndStatus(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	st, err := db.Migrate(ctx, testMigrations)
	if err != nil {
		t.Fatal(err)
	}
	if st.Current != 2 || st.Latest != 2 || st.Pending != 0 {
		t.Fatalf("unexpected status %+v", st)
	}
	// Re-running is a no-op.
	if _, err := db.Migrate(ctx, testMigrations); err != nil {
		t.Fatal(err)
	}
}

// An older release must not start against a database a newer release has
// migrated: it does not know the newer schema (rollbacks restore a backup).
func TestMigrateRefusesNewerSchema(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	if _, err := db.Migrate(ctx, testMigrations); err != nil {
		t.Fatal(err)
	}
	older := fstest.MapFS{"00001_init.sql": testMigrations["00001_init.sql"]}
	st, err := db.Migrate(ctx, older)
	if !errors.Is(err, ErrSchemaNewer) {
		t.Fatalf("older migrations against a newer database: err=%v status=%+v", err, st)
	}
	if st.Current != 2 || st.Latest != 1 {
		t.Fatalf("status %+v", st)
	}
}

func TestPragmas(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	var mode string
	if err := db.W.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	for _, conn := range []struct {
		name string
		q    func() (int, error)
	}{
		{"writer foreign_keys", func() (int, error) {
			var v int
			return v, db.W.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&v)
		}},
		{"reader foreign_keys", func() (int, error) {
			var v int
			return v, db.R.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&v)
		}},
	} {
		v, err := conn.q()
		if err != nil || v != 1 {
			t.Errorf("%s = %d (err %v), want 1", conn.name, v, err)
		}
	}
}

func TestForeignKeysEnforcedAndReaderIsReadOnly(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	if _, err := db.Migrate(ctx, testMigrations); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.ExecContext(ctx, "INSERT INTO child (id, parent_id) VALUES ('c', 'missing')"); err == nil {
		t.Error("expected foreign key violation")
	}
	if _, err := db.R.ExecContext(ctx, "INSERT INTO parent (id) VALUES ('p')"); err == nil {
		t.Error("expected read pool to reject writes")
	}
	// Cascade delete works.
	if _, err := db.W.ExecContext(ctx, "INSERT INTO parent (id) VALUES ('p')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.ExecContext(ctx, "INSERT INTO child (id, parent_id) VALUES ('c', 'p')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.ExecContext(ctx, "DELETE FROM parent WHERE id = 'p'"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.R.QueryRowContext(ctx, "SELECT count(*) FROM child").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("cascade left %d child rows", n)
	}
}

// Concurrent transactional increments through the single-writer pool must
// not lose updates or fail with SQLITE_BUSY.
func TestConcurrentWritesSerialised(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	if _, err := db.Migrate(ctx, testMigrations); err != nil {
		t.Fatal(err)
	}
	const workers, perWorker = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				tx, err := db.W.BeginTx(ctx, nil)
				if err != nil {
					errs <- err
					return
				}
				var n int
				if err := tx.QueryRowContext(ctx, "SELECT n FROM counter WHERE id = 1").Scan(&n); err != nil {
					_ = tx.Rollback()
					errs <- err
					return
				}
				if _, err := tx.ExecContext(ctx, "UPDATE counter SET n = ? WHERE id = 1", n+1); err != nil {
					_ = tx.Rollback()
					errs <- err
					return
				}
				if err := tx.Commit(); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	var n int
	if err := db.R.QueryRowContext(ctx, "SELECT n FROM counter WHERE id = 1").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != workers*perWorker {
		t.Fatalf("counter = %d, want %d", n, workers*perWorker)
	}
	if size, err := db.SizeBytes(); err != nil || size == 0 {
		t.Errorf("SizeBytes = %d, %v", size, err)
	}
}
