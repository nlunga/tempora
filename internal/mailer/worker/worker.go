// Package worker processes queued messages with a bounded pool: it parses
// each spooled message and delivers it to the core API, retrying
// temporary failures with exponential backoff.
//
// Outcomes per job:
//   - delivered: stored (or already stored: the API deduplicates).
//   - dropped: the recipient can no longer receive mail (its mailbox
//     expired or was deleted after Postfix accepted the message). This is
//     expected for a disposable service and is not an error.
//   - retry: the API was unreachable or returned a temporary error.
//   - failed: a permanent error, or retries exhausted. The job and its raw
//     message are kept so an operator can inspect them and requeue them
//     (tempora-mailer queue retry).
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/nlunga/tempora/internal/mailer/stats"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/mailer/parse"
	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/spool"
)

// Ingester delivers parsed messages (implemented by apiclient.Client).
type Ingester interface {
	Ingest(ctx context.Context, msg contract.IngestMessage, files []string) (contract.IngestResult, error)
}

// Config controls the pool.
type Config struct {
	Workers       int
	Lease         time.Duration
	MaxAttempts   int
	BaseBackoff   time.Duration
	MaxBackoff    time.Duration
	PollInterval  time.Duration
	UploadTimeout time.Duration
	Stats         *stats.Stats // optional
}

// Pool processes jobs.
type Pool struct {
	cfg     Config
	queue   *queue.Queue
	spool   *spool.Spool
	api     Ingester
	limits  parse.Limits
	workDir string
	logger  *slog.Logger
	now     func() time.Time
	wake    chan struct{}
}

// New returns a pool.
func New(cfg Config, q *queue.Queue, sp *spool.Spool, api Ingester, limits parse.Limits, workDir string, logger *slog.Logger) *Pool {
	return &Pool{cfg: cfg, queue: q, spool: sp, api: api, limits: limits, workDir: workDir, logger: logger,
		now: time.Now, wake: make(chan struct{}, cfg.Workers)}
}

// WithClock overrides the time source (tests).
func (p *Pool) WithClock(now func() time.Time) *Pool { p.now = now; return p }

// Notify wakes idle workers; it never blocks.
func (p *Pool) Notify() {
	for i := 0; i < cap(p.wake); i++ {
		select {
		case p.wake <- struct{}{}:
		default:
			return
		}
	}
}

// Run starts the workers and blocks until ctx is cancelled. Jobs being
// processed at shutdown or in a crash are abandoned; Run first returns all
// of them to the queue, so they are retried straight after a restart.
func (p *Pool) Run(ctx context.Context) {
	if n, err := p.queue.RecoverInterrupted(ctx, p.now()); err != nil {
		p.logger.Error("recovering interrupted jobs", "error", err)
	} else if n > 0 {
		p.logger.Warn("recovered interrupted jobs", "count", n)
	}
	var wg sync.WaitGroup
	for i := 0; i < p.cfg.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.loop(ctx)
		}()
	}
	wg.Wait()
}

func (p *Pool) loop(ctx context.Context) {
	t := time.NewTicker(p.cfg.PollInterval)
	defer t.Stop()
	for ctx.Err() == nil {
		worked, err := p.ProcessOne(ctx)
		if err != nil && ctx.Err() == nil {
			p.logger.Error("queue error", "error", err)
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
		case <-p.wake:
		case <-t.C:
			if _, err := p.queue.RecoverExpired(ctx, p.now()); err != nil && ctx.Err() == nil {
				p.logger.Error("recovering interrupted jobs", "error", err)
			}
		}
	}
}

// ProcessOne claims and processes one due job. It reports whether a job
// was processed.
func (p *Pool) ProcessOne(ctx context.Context) (bool, error) {
	job, err := p.queue.Claim(ctx, p.now(), p.cfg.Lease)
	if errors.Is(err, queue.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, p.process(ctx, job)
}

// outcome classifies a delivery attempt.
type outcome int

const (
	outDelivered outcome = iota
	outDropped
	outRetry
	outFailed
)

func classify(err error) outcome {
	if err == nil {
		return outDelivered
	}
	var se *apiclient.StatusError
	if !errors.As(err, &se) {
		return outRetry // network error, timeout, local I/O
	}
	switch {
	case se.Code == contract.CodeMailboxInactive:
		return outDropped
	case se.Temporary(),
		// Authentication or contract mismatches are deployment errors that
		// an operator will fix; keep retrying rather than failing mail.
		se.Status == http.StatusUnauthorized, se.Status == http.StatusForbidden,
		se.Status == http.StatusUpgradeRequired:
		return outRetry
	}
	return outFailed
}

func (p *Pool) backoff(attempts int) time.Duration {
	d := p.cfg.BaseBackoff
	for i := 1; i < attempts && d < p.cfg.MaxBackoff; i++ {
		d *= 2
	}
	return min(d, p.cfg.MaxBackoff)
}

func (p *Pool) process(ctx context.Context, job queue.Job) error {
	log := p.logger.With("job_id", job.ID, "attempt", job.Attempts)
	res, err := p.deliver(ctx, job)
	now := p.now()
	var permanent *permanentError
	out := classify(err)
	if errors.As(err, &permanent) {
		out = outFailed
	}
	if out == outRetry && job.Attempts >= p.cfg.MaxAttempts {
		out = outFailed
		err = fmt.Errorf("giving up after %d attempts: %w", job.Attempts, err)
	}
	switch out {
	case outDelivered:
		if err := p.queue.Delivered(ctx, job.ID, res.ID, now); err != nil {
			return err
		}
		p.cfg.Stats.Delivery(stats.Delivered, now.Sub(job.ReceivedAt))
		log.Info("message delivered", "duplicate", res.Duplicate)
	case outDropped:
		if err := p.queue.Dropped(ctx, job.ID, "recipient no longer accepts mail", now); err != nil {
			return err
		}
		p.cfg.Stats.Delivery(stats.Dropped, 0)
		log.Info("message dropped: recipient no longer accepts mail")
	case outRetry:
		delay := p.backoff(job.Attempts)
		if err := p.queue.Retry(ctx, job.ID, err.Error(), now.Add(delay), now); err != nil {
			return err
		}
		p.cfg.Stats.Delivery(stats.Retried, 0)
		log.Warn("delivery failed; will retry", "error", err, "retry_in", delay.String())
		return nil
	case outFailed:
		if err := p.queue.Failed(ctx, job.ID, err.Error(), now); err != nil {
			return err
		}
		p.cfg.Stats.Delivery(stats.Failed, 0)
		log.Error("delivery failed permanently; kept for recovery", "error", err)
		return nil
	}
	return p.releaseSpool(ctx, job.SpoolPath)
}

// permanentError marks local failures that retrying cannot fix.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func (p *Pool) deliver(ctx context.Context, job queue.Job) (contract.IngestResult, error) {
	f, err := p.spool.Open(job.SpoolPath)
	if errors.Is(err, os.ErrNotExist) {
		return contract.IngestResult{}, &permanentError{fmt.Errorf("spool file missing: %w", err)}
	}
	if err != nil {
		return contract.IngestResult{}, err
	}
	defer func() { _ = f.Close() }()

	dir, err := parse.NewWorkDir(p.workDir)
	if err != nil {
		return contract.IngestResult{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	parsed, err := parse.Parse(f, job.SizeBytes, dir, p.limits)
	if err != nil {
		return contract.IngestResult{}, err
	}
	defer parsed.Cleanup()
	msg := parsed.Message
	msg.IngestKey = job.SHA256
	msg.Recipient = job.Recipient
	msg.ReceivedAt = job.ReceivedAt

	uctx, cancel := context.WithTimeout(ctx, p.cfg.UploadTimeout)
	defer cancel()
	return p.api.Ingest(uctx, msg, parsed.Files)
}

func (p *Pool) releaseSpool(ctx context.Context, name string) error {
	inUse, err := p.queue.SpoolInUse(ctx, name)
	if err != nil || inUse {
		return err
	}
	return p.spool.Remove(name)
}
