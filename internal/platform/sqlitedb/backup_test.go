package sqlitedb

import (
	"context"
	"path/filepath"
	"testing"
)

func TestBackupTo(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "src.db"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.W.ExecContext(ctx, `CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('kept')`); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "copy.db")
	if err := db.BackupTo(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if err := db.BackupTo(ctx, dest); err == nil {
		t.Fatal("overwrote an existing backup")
	}
	cp, err := Open(ctx, dest, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cp.Close() }()
	var v, ok string
	if err := cp.R.QueryRowContext(ctx, `SELECT v FROM t`).Scan(&v); err != nil || v != "kept" {
		t.Fatalf("copy = %q %v", v, err)
	}
	if err := cp.R.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity = %q %v", ok, err)
	}
}
