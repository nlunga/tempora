// Package backup makes consistent copies of the core database with SQLite's
// VACUUM INTO, on a schedule and on demand, keeps the newest N, and records
// the outcome in system_settings so every process (server and CLI) sees the
// same status.
//
// Attachments are not backed up: they live only as long as their mailbox
// (hours), and the mailer's queue database holds only in-flight work.
// Copying backups off the host is the operator's responsibility.
package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nlunga/tempora/internal/platform/diskusage"
)

// SettingKey stores the last backup status (JSON) in system_settings.
const SettingKey = "ops.backup.last"

const (
	prefix = "tempora-"
	suffix = ".db"
)

// Database is the source (implemented by *sqlitedb.DB).
type Database interface {
	BackupTo(ctx context.Context, dest string) error
	SizeBytes() (int64, error)
}

// Store persists the status (implemented by the SQLite store).
type Store interface {
	GetSettings(ctx context.Context, keys []string) (map[string]string, error)
	PutSettings(ctx context.Context, values map[string]string, actor string, at time.Time) error
}

// Auditor records manual backups.
type Auditor interface {
	Record(ctx context.Context, actor, action, target string, details map[string]any) error
}

// Config controls scheduling and retention.
type Config struct {
	Dir      string
	Interval time.Duration // 0 disables scheduled backups
	Keep     int
}

// Status is the most recent outcome.
type Status struct {
	LastAttempt   *time.Time `json:"last_attempt,omitempty"`
	LastSuccess   *time.Time `json:"last_success,omitempty"`
	LastFile      string     `json:"last_file,omitempty"` // file name only
	LastSizeBytes int64      `json:"last_size_bytes,omitempty"`
	LastDuration  int64      `json:"last_duration_ms,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	// Configuration, filled in when read.
	ScheduleEnabled bool   `json:"schedule_enabled"`
	IntervalSeconds int64  `json:"interval_seconds"`
	Keep            int    `json:"keep"`
	Files           int    `json:"files"`
	Running         bool   `json:"running"`
	Actor           string `json:"actor,omitempty"`
}

// Service runs backups.
type Service struct {
	db     Database
	store  Store
	audit  Auditor
	cfg    Config
	logger *slog.Logger
	now    func() time.Time

	mu      sync.Mutex // one backup at a time
	running bool
}

// ErrRunning is returned when a backup is already in progress.
var ErrRunning = errors.New("a backup is already running")

// New returns a backup service.
func New(db Database, store Store, audit Auditor, cfg Config, logger *slog.Logger) *Service {
	return &Service{db: db, store: store, audit: audit, cfg: cfg, logger: logger, now: time.Now}
}

// WithClock overrides the time source (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// Status returns the recorded status plus configuration.
func (s *Service) Status(ctx context.Context) (Status, error) {
	var st Status
	raw, err := s.store.GetSettings(ctx, []string{SettingKey})
	if err != nil {
		return st, err
	}
	if v, ok := raw[SettingKey]; ok {
		_ = json.Unmarshal([]byte(v), &st) // a corrupt record reads as "never"
	}
	st.ScheduleEnabled, st.IntervalSeconds, st.Keep = s.cfg.Interval > 0, int64(s.cfg.Interval/time.Second), s.cfg.Keep
	files, _ := s.files()
	st.Files = len(files)
	s.mu.Lock()
	st.Running = s.running
	s.mu.Unlock()
	return st, nil
}

// files lists existing backups, oldest first (names sort by time).
func (s *Service) files() ([]string, error) {
	entries, err := os.ReadDir(s.cfg.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, suffix) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// Run makes one backup now, records the outcome and prunes old files.
// actor is "scheduler" for scheduled runs; other actors are audited.
func (s *Service) Run(ctx context.Context, actor string) (Status, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return Status{}, ErrRunning
	}
	s.running = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.running = false; s.mu.Unlock() }()

	prev, err := s.Status(ctx)
	if err != nil {
		return prev, err
	}
	start := s.now()
	st := Status{LastAttempt: &start, LastSuccess: prev.LastSuccess, LastFile: prev.LastFile,
		LastSizeBytes: prev.LastSizeBytes, Actor: actor}
	name, size, runErr := s.backup(ctx, start)
	st.LastDuration = s.now().Sub(start).Milliseconds()
	if runErr != nil {
		st.LastError = runErr.Error()
		s.logger.Error("database backup failed", "error", runErr)
	} else {
		st.LastSuccess, st.LastFile, st.LastSizeBytes = &start, name, size
		s.logger.Info("database backup complete", "file", name, "size_bytes", size, "duration_ms", st.LastDuration)
	}
	raw, _ := json.Marshal(st) // plain struct
	if err := s.store.PutSettings(ctx, map[string]string{SettingKey: string(raw)}, actor, s.now()); err != nil {
		return st, errors.Join(runErr, fmt.Errorf("record backup status: %w", err))
	}
	if actor != "scheduler" {
		details := map[string]any{"ok": runErr == nil}
		if runErr == nil {
			details["file"] = name
		}
		if err := s.audit.Record(ctx, actor, "backup.run", "database", details); err != nil {
			return st, errors.Join(runErr, err)
		}
	}
	out, err := s.Status(ctx)
	if err != nil {
		return st, err
	}
	return out, runErr
}

func (s *Service) backup(ctx context.Context, at time.Time) (string, int64, error) {
	if err := os.MkdirAll(s.cfg.Dir, 0o750); err != nil {
		return "", 0, fmt.Errorf("create backup directory: %w", err)
	}
	need, err := s.db.SizeBytes()
	if err != nil {
		return "", 0, err
	}
	if u, err := diskusage.Of(s.cfg.Dir); err == nil && u.FreeBytes < uint64(need)+uint64(need)/10+(16<<20) { //nolint:gosec // G115: sizes are non-negative
		return "", 0, fmt.Errorf("not enough free disk space: %d bytes free, about %d needed", u.FreeBytes, need)
	}
	name := prefix + at.UTC().Format("20060102T150405.000Z") + suffix
	final := filepath.Join(s.cfg.Dir, name)
	tmp := final + ".partial"
	_ = os.Remove(tmp) // leftover from an interrupted run
	if err := s.db.BackupTo(ctx, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("copy database: %w", err)
	}
	if err := syncFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	info, err := os.Stat(final)
	if err != nil {
		return "", 0, err
	}
	if err := s.prune(); err != nil {
		s.logger.Warn("pruning old backups failed", "error", err)
	}
	return name, info.Size(), nil
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0) //nolint:gosec // G304: path is built from the configured backup directory
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// prune removes all but the newest Keep backups.
func (s *Service) prune() error {
	files, err := s.files()
	if err != nil {
		return err
	}
	var errs []error
	for len(files) > s.cfg.Keep {
		if err := os.Remove(filepath.Join(s.cfg.Dir, files[0])); err != nil {
			errs = append(errs, err)
		}
		files = files[1:]
	}
	return errors.Join(errs...)
}

// Due reports whether a scheduled backup should run now.
func (s *Service) Due(ctx context.Context) (bool, error) {
	if s.cfg.Interval <= 0 {
		return false, nil
	}
	st, err := s.Status(ctx)
	if err != nil {
		return false, err
	}
	last := st.LastSuccess
	if st.LastAttempt != nil && st.LastError != "" {
		// After a failure retry sooner than a full interval.
		retry := st.LastAttempt.Add(min(s.cfg.Interval, time.Hour))
		return !s.now().Before(retry), nil
	}
	return last == nil || !s.now().Before(last.Add(s.cfg.Interval)), nil
}

// Schedule runs backups when due until ctx is cancelled. It checks every
// few minutes, so restarts never skip or repeat a backup.
func (s *Service) Schedule(ctx context.Context) {
	if s.cfg.Interval <= 0 {
		return
	}
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if due, err := s.Due(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error("checking backup schedule", "error", err)
		} else if due {
			_, _ = s.Run(ctx, "scheduler") // outcome is logged and recorded
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
