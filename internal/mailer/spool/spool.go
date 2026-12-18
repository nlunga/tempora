// Package spool stores raw accepted messages on disk until processed.
//
// A message is written to a temporary file, fsynced, renamed to its final
// name and the directory fsynced, so after Write returns the message
// survives a crash or power loss. File names are random and generated
// here.
package spool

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

// ErrTooLarge is returned when a message exceeds the size limit.
var ErrTooLarge = errors.New("message exceeds size limit")

const suffix = ".eml"

// Spool is a directory of raw messages.
type Spool struct {
	dir string
}

// New returns a spool in dir, creating it if needed.
func New(dir string) (*Spool, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create spool directory: %w", err)
	}
	return &Spool{dir: dir}, nil
}

// Dir returns the spool directory.
func (s *Spool) Dir() string { return s.dir }

// Entry describes a spooled message.
type Entry struct {
	Name   string // file name within the spool directory
	Size   int64
	SHA256 string
}

// Write durably stores r, rejecting more than maxBytes.
func (s *Spool) Write(r io.Reader, maxBytes int64) (Entry, error) {
	tmp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return Entry{}, err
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
		return Entry{}, err
	}
	if n > maxBytes {
		return Entry{}, ErrTooLarge
	}
	if err := tmp.Sync(); err != nil {
		return Entry{}, err
	}
	if err := tmp.Close(); err != nil {
		return Entry{}, err
	}
	name := ids.New() + suffix
	if err := os.Rename(tmp.Name(), filepath.Join(s.dir, name)); err != nil {
		return Entry{}, err
	}
	ok = true
	if err := syncDir(s.dir); err != nil {
		return Entry{}, err
	}
	return Entry{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // G304: the configured spool directory
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

func validName(name string) bool {
	return strings.HasSuffix(name, suffix) && ids.Valid(strings.TrimSuffix(name, suffix))
}

// Open opens a spooled message.
func (s *Spool) Open(name string) (*os.File, error) {
	if !validName(name) {
		return nil, fmt.Errorf("invalid spool name %q", name)
	}
	return os.Open(filepath.Join(s.dir, name)) //nolint:gosec // G304: validated generated name
}

// Remove deletes a spooled message; a missing file is not an error.
func (s *Spool) Remove(name string) error {
	if !validName(name) {
		return fmt.Errorf("invalid spool name %q", name)
	}
	if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// SweepOrphans removes spool files older than minAge that no job refers to
// (left by a crash between writing the file and committing its jobs, in
// which case Postfix redelivers the message), and stale temporary files.
func (s *Spool) SweepOrphans(ctx context.Context, minAge time.Duration, now time.Time,
	referenced func(ctx context.Context, name string) (bool, error)) (int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		if ctx.Err() != nil {
			return removed, ctx.Err()
		}
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < minAge {
			continue
		}
		name := e.Name()
		switch {
		case strings.HasPrefix(name, ".tmp-"):
		case validName(name):
			ok, err := referenced(ctx, name)
			if err != nil {
				return removed, err
			}
			if ok {
				continue
			}
		default:
			continue // not ours (e.g. readiness probe files are removed by their writer)
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err == nil {
			removed++
		}
	}
	return removed, nil
}
