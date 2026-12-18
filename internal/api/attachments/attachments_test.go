package attachments

import (
	"context"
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
	w, err := s.Write(strings.NewReader("data"), 4)
	if err != nil || w.Size != 4 || len(w.SHA256) != 64 {
		t.Fatalf("write = %+v %v", w, err)
	}
	f, err := s.Open(w.Key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if string(b) != "data" {
		t.Fatalf("content = %q", b)
	}
	if err := s.Remove(w.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(w.Key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("open after remove: %v", err)
	}
}

func TestLimitsAndKeyValidation(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	if _, err := s.Write(strings.NewReader("12345"), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			n++
		}
		return nil
	})
	if n != 0 {
		t.Fatalf("oversize left %d files", n)
	}
	for _, bad := range []string{"../../x", "", "zz", "/etc/passwd"} {
		if _, err := s.Open(bad); err == nil {
			t.Errorf("Open(%q) accepted", bad)
		}
	}
}

func TestSweepOrphans(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	kept, _ := s.Write(strings.NewReader("a"), 10)
	orphan, _ := s.Write(strings.NewReader("b"), 10)
	ref := func(_ context.Context, key string) (bool, error) { return key == kept.Key, nil }
	// Fresh files are protected by the age guard (an ingest may be in flight).
	if n, err := s.SweepOrphans(context.Background(), time.Hour, time.Now(), ref); err != nil || n != 0 {
		t.Fatalf("fresh sweep = %d %v", n, err)
	}
	n, err := s.SweepOrphans(context.Background(), time.Hour, time.Now().Add(2*time.Hour), ref)
	if err != nil || n != 1 {
		t.Fatalf("sweep = %d %v", n, err)
	}
	if _, err := s.Open(kept.Key); err != nil {
		t.Fatal("referenced file removed")
	}
	if _, err := s.Open(orphan.Key); err == nil {
		t.Fatal("orphan kept")
	}
}
