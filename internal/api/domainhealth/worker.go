package domainhealth

import (
	"context"
	"log/slog"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
)

// Store is the persistence the worker needs.
type Store interface {
	ListDomains(ctx context.Context) ([]domain.Domain, error)
	RecordHealth(ctx context.Context, id, status, detail string, at time.Time) (changed bool, err error)
	PurgeHealthEvents(ctx context.Context, before time.Time) (int, error)
}

// Worker periodically checks every domain whose health checks are enabled.
type Worker struct {
	checker   *Checker
	store     Store
	logger    *slog.Logger
	interval  time.Duration
	retention time.Duration
	now       func() time.Time
}

// NewWorker returns a health worker. History older than retention is purged.
func NewWorker(checker *Checker, store Store, logger *slog.Logger, interval, retention time.Duration) *Worker {
	return &Worker{checker: checker, store: store, logger: logger, interval: interval, retention: retention, now: time.Now}
}

// WithClock overrides the time source (tests).
func (w *Worker) WithClock(now func() time.Time) *Worker { w.now = now; return w }

// CheckAll checks every enabled domain once and records the results.
func (w *Worker) CheckAll(ctx context.Context) error {
	domains, err := w.store.ListDomains(ctx)
	if err != nil {
		return err
	}
	for _, d := range domains {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.HealthCheckEnabled {
			continue
		}
		if _, err := Record(ctx, w.store, d, w.checker.Check(ctx, d.Name), w.now(), w.logger); err != nil {
			return err
		}
	}
	if w.retention > 0 {
		if _, err := w.store.PurgeHealthEvents(ctx, w.now().Add(-w.retention)); err != nil {
			return err
		}
	}
	return nil
}

// Record stores a report for d and logs status changes.
func Record(ctx context.Context, store interface {
	RecordHealth(ctx context.Context, id, status, detail string, at time.Time) (bool, error)
}, d domain.Domain, rep Report, at time.Time, logger *slog.Logger) (bool, error) {
	changed, err := store.RecordHealth(ctx, d.ID, rep.Status, rep.Summary(), at)
	if err != nil {
		return false, err
	}
	if changed {
		level := slog.LevelInfo
		if rep.Status != domain.HealthHealthy {
			level = slog.LevelWarn
		}
		logger.Log(ctx, level, "domain health changed", "domain", d.Name,
			"previous", d.HealthStatus, "status", rep.Status, "detail", rep.Summary())
	}
	return changed, nil
}

// Run checks immediately, then every interval, until ctx is cancelled.
// Failures are logged and retried on the next tick.
func (w *Worker) Run(ctx context.Context) error {
	t := time.NewTicker(w.interval)
	defer t.Stop()
	for {
		if err := w.CheckAll(ctx); err != nil && ctx.Err() == nil {
			w.logger.Error("domain health check failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
