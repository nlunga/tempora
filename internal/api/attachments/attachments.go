// Package attachments stores attachment content on disk.
//
// Files are named by a random storage key that the server generates, never
// by anything taken from the message, so a hostile filename cannot cause
// path traversal or overwrite another file. Keys are validated before
// every path is built. Files are written to a temporary name, fsynced, and
// renamed into place, so a crash never leaves a partial file under a real
// key.
package attachments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/platform/ids"
)

// ErrTooLarge is returned when content exceeds the size limit.
var ErrTooLarge = errors.New("attachment exceeds size limit")

// ErrInvalidKey is returned for malformed storage keys.
var ErrInvalidKey = errors.New("invalid storage key")

// Store keeps attachment files under a root directory.
type Store struct {
	root string
}

// New returns a store rooted at dir, creating it if needed.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create attachment directory: %w", err)
	}
	return &Store{root: dir}, nil
}

// path maps a key to root/<first two chars>/<key>, spreading files over
// subdirectories.
func (s *Store) path(key string) (string, error) {
	if !ids.Valid(key) {
		return "", ErrInvalidKey
	}
	return filepath.Join(s.root, key[:2], key), nil
}

// Written describes a stored file.
type Written struct {
	Key    string
	Size   int64
	SHA256 string
}

// Write streams r into a new file, rejecting content over maxBytes.
func (s *Store) Write(r io.Reader, maxBytes int64) (Written, error) {
	key := ids.New()
	final, err := s.path(key)
	if err != nil {
		return Written{}, err
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		return Written{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(final), ".tmp-*")
	if err != nil {
		return Written{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, maxBytes+1))
	if err != nil {
		return Written{}, err
	}
	if n > maxBytes {
		return Written{}, ErrTooLarge
	}
	if err := tmp.Sync(); err != nil {
		return Written{}, err
	}
	if err := tmp.Close(); err != nil {
		return Written{}, err
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return Written{}, err
	}
	ok = true
	return Written{Key: key, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// Open opens a stored file for reading.
func (s *Store) Open(key string) (*os.File, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	return os.Open(p) //nolint:gosec // G304: path built from a validated server-generated key
}

// Remove deletes a stored file; a missing file is not an error.
func (s *Store) Remove(key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// SweepOrphans deletes files older than minAge that referenced() reports
// as unknown, plus stale temporary files. The age guard keeps it from
// deleting a file that an in-flight ingest has written but not yet
// committed. It returns the number of files removed.
func (s *Store) SweepOrphans(ctx context.Context, minAge time.Duration, now time.Time,
	referenced func(ctx context.Context, key string) (bool, error)) (int, error) {
	// Deletions go through an os.Root so a symlink swapped in during the
	// walk cannot redirect them outside the store.
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	removed := 0
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if now.Sub(info.ModTime()) < minAge {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, ".tmp-") {
			if !ids.Valid(name) {
				return nil // not ours; leave it alone
			}
			ok, err := referenced(ctx, name)
			if err != nil || ok {
				return err
			}
		}
		if err := root.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		removed++
		return nil
	})
	return removed, err
}
