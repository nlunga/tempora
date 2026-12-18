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
}

// Result summarises one sweep.
type Result struct {
	Expired int
	Purged  int
}

// Worker runs periodic retention sweeps.
type Worker struct {
	store  Store
	cfg    Config
	logger *slog.Logger
	now    func() time.Time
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
	return r, nil
}

// Run sweeps immediately and then every Interval until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTicker(w.cfg.Interval)
	defer t.Stop()
	for {
		r, err := w.Sweep(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			w.logger.Error("retention sweep failed", "error", err, "expired", r.Expired, "purged", r.Purged)
		case r.Expired > 0 || r.Purged > 0:
			w.logger.Info("retention sweep", "expired", r.Expired, "purged", r.Purged)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
