// Package retention enforces data lifetimes: it expires mailboxes whose
// time is up (purging messages and revoking credentials) and later deletes
// their tombstones. Every operation is idempotent and batched, so the
// worker can be interrupted and restarted at any point.
//
// Access control does not depend on this worker: authorization checks the
// expiry time directly, so an expired mailbox is inaccessible the instant
// it expires even if a sweep has not run yet.
package retention

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Store is the persistence the worker needs.
type Store interface {
	ExpireMailboxes(ctx context.Context, now time.Time, limit int) (int, error)
	PurgeTombstones(ctx context.Context, before time.Time, limit int) (int, error)
}

// Config controls the worker.
type Config struct {
	Interval           time.Duration
	TombstoneRetention time.Duration
	BatchSize          int
	// OrphanSweep deletes attachment files no longer referenced by any
	// message (messages are deleted in SQL; their files are removed here).
	// It walks the whole attachment directory, so it runs at most every
	// OrphanInterval. Nil disables it.
	OrphanSweep    func(ctx context.Context, now time.Time) (int, error)
	OrphanInterval time.Duration
}

// Result summarises one sweep.
type Result struct {
	Expired     int
	Purged      int
	OrphanFiles int
}

// Worker runs periodic retention sweeps.
type Worker struct {
	store  Store
	cfg    Config
	logger *slog.Logger
	now    func() time.Time

	lastOrphanSweep time.Time

	mu   sync.Mutex
	last Status
}

// Status describes the most recent sweep, for monitoring.
type Status struct {
	At     time.Time `json:"at"`
	Result Result    `json:"result"`
	Error  string    `json:"error,omitempty"`
	// Totals since the process started.
	TotalExpired int `json:"total_expired"`
	TotalPurged  int `json:"total_purged"`
	TotalOrphans int `json:"total_orphan_files"`
}

// Last returns the most recent sweep's status (zero before the first).
func (w *Worker) Last() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last
}

func (w *Worker) record(at time.Time, r Result, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last.At, w.last.Result, w.last.Error = at, r, ""
	if err != nil {
		w.last.Error = err.Error()
	}
	w.last.TotalExpired += r.Expired
	w.last.TotalPurged += r.Purged
	w.last.TotalOrphans += r.OrphanFiles
}

// NewWorker returns a retention worker.
func NewWorker(store Store, cfg Config, logger *slog.Logger) *Worker {
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 200
	}
	return &Worker{store: store, cfg: cfg, logger: logger, now: time.Now}
}

// WithClock overrides the time source (tests).
func (w *Worker) WithClock(now func() time.Time) *Worker { w.now = now; return w }

// Sweep processes everything currently due, in batches.
func (w *Worker) Sweep(ctx context.Context) (Result, error) {
	var r Result
	now := w.now()
	for {
		n, err := w.store.ExpireMailboxes(ctx, now, w.cfg.BatchSize)
		r.Expired += n
		if err != nil {
			return r, err
		}
		if n < w.cfg.BatchSize {
			break
		}
	}
	cutoff := now.Add(-w.cfg.TombstoneRetention)
	for {
		n, err := w.store.PurgeTombstones(ctx, cutoff, w.cfg.BatchSize)
		r.Purged += n
		if err != nil {
			return r, err
		}
		if n < w.cfg.BatchSize {
			break
		}
	}
	if w.cfg.OrphanSweep != nil && now.Sub(w.lastOrphanSweep) >= w.cfg.OrphanInterval {
		n, err := w.cfg.OrphanSweep(ctx, now)
		r.OrphanFiles = n
		if err != nil {
			return r, err
		}
		w.lastOrphanSweep = now
	}
	return r, nil
}

// Run sweeps immediately and then every Interval until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTicker(w.cfg.Interval)
	defer t.Stop()
	for {
		r, err := w.Sweep(ctx)
		if ctx.Err() == nil {
			w.record(w.now(), r, err)
		}
		switch {
		case err != nil && ctx.Err() == nil:
			w.logger.Error("retention sweep failed", "error", err, "expired", r.Expired, "purged", r.Purged)
		case r.Expired > 0 || r.Purged > 0 || r.OrphanFiles > 0:
			w.logger.Info("retention sweep", "expired", r.Expired, "purged", r.Purged, "orphan_files", r.OrphanFiles)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
