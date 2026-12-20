package spool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriteOpenRemove(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.Write(strings.NewReader("hello"), 10)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	if e.Size != 5 || e.SHA256 != hex.EncodeToString(sum[:]) || !strings.HasSuffix(e.Name, ".eml") {
		t.Fatalf("entry = %+v", e)
	}
	f, err := s.Open(e.Name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if string(b) != "hello" {
		t.Fatalf("content = %q", b)
	}
	if err := s.Remove(e.Name); err != nil || s.Remove(e.Name) != nil {
		t.Fatal("remove must be idempotent")
	}
}

func TestWriteRejectsOversizeAndLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	if _, err := s.Write(strings.NewReader(strings.Repeat("x", 11)), 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left files behind: %v", entries)
	}
}

func TestNamesAreValidated(t *testing.T) {
	s, _ := New(t.TempDir())
	for _, bad := range []string{"../etc/passwd", "x.eml", "/abs.eml", "..", ""} {
		if _, err := s.Open(bad); err == nil {
			t.Errorf("Open(%q) accepted", bad)
		}
		if err := s.Remove(bad); err == nil {
			t.Errorf("Remove(%q) accepted", bad)
		}
	}
}

func TestSweepOrphans(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	kept, _ := s.Write(strings.NewReader("a"), 10)
	orphan, _ := s.Write(strings.NewReader("b"), 10)
	fresh, _ := s.Write(strings.NewReader("c"), 10)
	_ = os.WriteFile(filepath.Join(dir, ".tmp-123"), []byte("partial"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "README"), []byte("not ours"), 0o600)
	old := time.Now().Add(-2 * time.Hour)
	for _, n := range []string{kept.Name, orphan.Name, ".tmp-123", "README"} {
		_ = os.Chtimes(filepath.Join(dir, n), old, old)
	}
	referenced := func(_ context.Context, name string) (bool, error) { return name == kept.Name, nil }
	n, err := s.SweepOrphans(context.Background(), time.Hour, time.Now(), referenced)
	if err != nil || n != 2 {
		t.Fatalf("removed %d, err %v", n, err)
	}
	for name, want := range map[string]bool{kept.Name: true, orphan.Name: false, fresh.Name: true, ".tmp-123": false, "README": true} {
		_, err := os.Stat(filepath.Join(dir, name))
		if (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", name, err == nil, want)
		}
	}
}
