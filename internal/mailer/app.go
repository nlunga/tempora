package mailer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nlunga/tempora/internal/mailer/stats"
	"github.com/nlunga/tempora/internal/platform/logring"
	"github.com/nlunga/tempora/internal/platform/metrics"

	"github.com/emersion/go-smtp"
	"golang.org/x/sync/errgroup"

	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/mailer/intake"
	"github.com/nlunga/tempora/internal/mailer/parse"
	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/smtpgate"
	"github.com/nlunga/tempora/internal/mailer/spool"
	"github.com/nlunga/tempora/internal/mailer/worker"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

// Version is overridden at build time via -ldflags.
var Version = "dev"

// apiLink tracks the most recent result of probing the core backend.
// The mailer stays ready when the API is down: Postfix must keep handing
// mail to the durable queue, which delivers once the API recovers.
type apiLink struct {
	mu        sync.RWMutex
	reachable bool
	checkedAt time.Time
	lastError string
}

func (a *apiLink) set(err error) (changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reachable := err == nil
	changed = reachable != a.reachable || a.checkedAt.IsZero()
	a.reachable, a.checkedAt = reachable, time.Now()
	a.lastError = ""
	if err != nil {
		a.lastError = err.Error()
	}
	return changed
}

func (a *apiLink) snapshot() map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := map[string]any{"reachable": a.reachable, "last_error": a.lastError}
	if !a.checkedAt.IsZero() {
		s["checked_at"] = a.checkedAt.UTC().Format(time.RFC3339)
	}
	return s
}

// Service is a running mailer instance.
type Service struct {
	cfg     Config
	logger  *slog.Logger
	db      *sqlitedb.DB
	api     *apiclient.Client
	link    apiLink
	probe   *smtpProbe // nil when TEMPORA_MAILER_SMTP_PROBE_ADDR is unset
	metrics *metrics.Registry
	stats   *stats.Stats
	logs    *logring.Ring
	Queue   *queue.Queue
	Spool   *spool.Spool
}

// New opens the mailer database, applies migrations and prepares the spool.
func New(ctx context.Context, cfg Config, logger *slog.Logger) (*Service, error) {
	sp, err := spool.New(cfg.SpoolDir)
	if err != nil {
		return nil, err
	}
	db, err := sqlitedb.Open(ctx, cfg.DBPath, sqlitedb.Options{ReadConns: 2})
	if err != nil {
		return nil, err
	}
	st, err := db.Migrate(ctx, queue.Migrations())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	logger.Info("queue database ready", "schema_version", st.Current)
	// Warnings and errors are also kept in memory for the admin console.
	logs := logring.New(200)
	logger = slog.New(logring.Wrap(logger.Handler(), logs, slog.LevelWarn))
	reg := metrics.New()
	s := &Service{cfg: cfg, logger: logger, db: db, api: apiclient.New(cfg.APIInternalURL, cfg.InternalToken),
		metrics: reg, stats: stats.New(reg), logs: logs, Queue: queue.New(db), Spool: sp}
	if cfg.SMTPProbeAddr != "" {
		s.probe = &smtpProbe{addr: cfg.SMTPProbeAddr}
	}
	return s, nil
}

// Close releases resources.
func (s *Service) Close() error { return s.db.Close() }

// spoolWritable verifies the spool directory accepts and fsyncs writes.
func (s *Service) spoolWritable() error {
	f, err := os.CreateTemp(s.cfg.SpoolDir, ".probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := f.Write([]byte("ok")); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Handler serves health, readiness and authenticated status endpoints.
// The listener is bound to the internal network only.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]string{"status": "ok"}})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		checks := map[string]string{"database": "ok", "spool": "ok"}
		ready := true
		if err := s.db.Ping(ctx); err != nil {
			ready, checks["database"] = false, "fail"
			s.logger.Warn("readiness check failed", "check", "database", "error", err)
		}
		if err := s.spoolWritable(); err != nil {
			ready, checks["spool"] = false, "fail"
			s.logger.Warn("readiness check failed", "check", "spool", "error", err)
		}
		code, status := http.StatusOK, "ready"
		if !ready {
			code, status = http.StatusServiceUnavailable, "not_ready"
		}
		httpx.JSON(w, code, map[string]any{"data": map[string]any{"status": status, "checks": checks}})
	})
	status := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st, err := s.Queue.Stats(r.Context())
		if err != nil {
			s.logger.Error("queue stats", "error", err)
			httpx.Error(w, r, http.StatusInternalServerError, "internal_error", "Internal error.")
			return
		}
		q := map[string]any{"jobs": st.Counts}
		if st.OldestPending != nil {
			q["oldest_pending_age_seconds"] = int(time.Since(*st.OldestPending).Seconds())
		}
		failures, err := s.recentFailures(r.Context())
		if err != nil {
			s.logger.Error("recent failures", "error", err)
			httpx.Error(w, r, http.StatusInternalServerError, "internal_error", "Internal error.")
			return
		}
		q["recent_failures"] = failures
		smtpState := map[string]any{"configured": false}
		if s.probe != nil {
			smtpState = s.probe.snapshot()
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"service": "tempora-mailer",
			"version": Version,
			"api":     s.link.snapshot(),
			"queue":   q,
			"smtp":    smtpState,
			"traffic": s.stats.Snapshot(),
			"logs":    s.logs.Recent(50),
		}})
	})
	mux.Handle("GET /internal/v1/status", svcauth.Require(s.cfg.InternalToken, s.logger, status))
	mux.Handle("GET /internal/v1/metrics", svcauth.Require(s.cfg.InternalToken, s.logger, http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			s.metrics.WriteText(w)
		})))
	return httpx.Observe(s.logger, mux)
}

// failureView is a failed or retrying job, without recipient or content.
type failureView struct {
	JobID     string `json:"job_id"`
	State     string `json:"state"`
	Attempts  int    `json:"attempts"`
	LastError string `json:"last_error"`
	UpdatedAt string `json:"updated_at"`
}

// recentFailures lists the latest failed and retrying jobs.
func (s *Service) recentFailures(ctx context.Context) ([]failureView, error) {
	out := []failureView{}
	for _, state := range []string{queue.StateFailed, queue.StateRetry} {
		jobs, err := s.Queue.List(ctx, state, 10)
		if err != nil {
			return nil, err
		}
		for _, j := range jobs {
			msg := j.LastError
			if len(msg) > 300 {
				msg = msg[:300] + "…"
			}
			out = append(out, failureView{JobID: j.ID, State: j.State, Attempts: j.Attempts, LastError: msg,
				UpdatedAt: j.UpdatedAt.UTC().Format(time.RFC3339)})
		}
	}
	return out, nil
}

// checkSMTP probes Postfix and logs only state transitions.
func (s *Service) checkSMTP(ctx context.Context) {
	changed, err := s.probe.check(ctx)
	if !changed {
		return
	}
	if err != nil {
		s.logger.Error("SMTP listener unavailable", "addr", s.cfg.SMTPProbeAddr, "error", err)
	} else {
		s.logger.Info("SMTP listener available", "addr", s.cfg.SMTPProbeAddr)
	}
}

// checkAPI probes the core backend and logs only state transitions.
func (s *Service) checkAPI(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.api.Health(cctx)
	if s.link.set(err) {
		if err != nil {
			s.logger.Warn("core API unreachable", "error", err)
		} else {
			s.logger.Info("core API reachable")
		}
	}
}

// Maintain purges finished jobs and their spool files, removes orphaned
// spool files, and clears stale parser work directories.
func (s *Service) Maintain(ctx context.Context, now time.Time) error {
	paths, err := s.Queue.PurgeFinished(ctx, now.Add(-s.cfg.JobRetention), now.Add(-s.cfg.FailedRetention))
	if err != nil {
		return err
	}
	for _, p := range paths {
		used, err := s.Queue.SpoolReferenced(ctx, p)
		if err != nil {
			return err
		}
		if !used {
			if err := s.Spool.Remove(p); err != nil {
				return err
			}
		}
	}
	orphans, err := s.Spool.SweepOrphans(ctx, time.Hour, now, s.Queue.SpoolReferenced)
	if err != nil {
		return err
	}
	stale := 0
	if entries, err := os.ReadDir(s.cfg.WorkDir); err == nil {
		for _, e := range entries {
			info, err := e.Info()
			if err == nil && e.IsDir() && strings.HasPrefix(e.Name(), "job-") && now.Sub(info.ModTime()) > time.Hour {
				if os.RemoveAll(filepath.Join(s.cfg.WorkDir, e.Name())) == nil {
					stale++
				}
			}
		}
	}
	if len(paths) > 0 || orphans > 0 || stale > 0 {
		s.logger.Info("queue maintenance", "purged_job_spools", len(paths), "orphan_spool_files", orphans,
			"stale_work_dirs", stale)
	}
	return nil
}

// every runs fn now and then every interval until ctx is cancelled.
func every(ctx context.Context, interval time.Duration, fn func()) {
	fn()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
		}
	}
}

// lmtpServer configures the LMTP listener Postfix delivers to.
func (s *Service) lmtpServer(in *intake.Intake) *smtp.Server {
	srv := smtp.NewServer(&intake.Backend{Intake: in, MaxRecipients: s.cfg.MaxRecipients, Logger: s.logger, Stats: s.stats})
	srv.LMTP = true
	// go-smtp defaults to a unix socket in LMTP mode; Postfix connects
	// over the internal container network.
	srv.Network = "tcp"
	srv.Addr = s.cfg.LMTPAddr
	srv.Domain = "tempora-mailer"
	// Allow for headers added in transit above Postfix's own limit, which
	// is the real bound.
	srv.MaxMessageBytes = s.cfg.MaxMessageBytes + 1<<20
	srv.MaxRecipients = s.cfg.MaxRecipients
	srv.ReadTimeout = 5 * time.Minute
	srv.WriteTimeout = time.Minute
	in.MaxBytes = srv.MaxMessageBytes
	return srv
}

// Run serves until ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	if err := os.MkdirAll(s.cfg.WorkDir, 0o750); err != nil {
		return fmt.Errorf("create work directory: %w", err)
	}
	pool := worker.New(worker.Config{
		Workers: s.cfg.Workers, Lease: 5 * time.Minute, MaxAttempts: s.cfg.MaxAttempts,
		BaseBackoff: 30 * time.Second, MaxBackoff: time.Hour, PollInterval: 5 * time.Second,
		UploadTimeout: 2 * time.Minute, Stats: s.stats,
	}, s.Queue, s.Spool, s.api, parse.DefaultLimits(s.cfg.MaxAttachmentBytes, s.cfg.MaxAttachments),
		s.cfg.WorkDir, s.logger.With("component", "worker"))

	in := &intake.Intake{
		Spool: s.Spool, Queue: s.Queue, MaxPending: s.cfg.MaxPending,
		Notify: pool.Notify, Logger: s.logger.With("component", "intake"), Now: time.Now,
	}
	lmtp := s.lmtpServer(in)

	resolver := smtpgate.NewResolver(s.api, 30*time.Second, 5*time.Second)
	gateLog := s.logger.With("component", "smtpgate")
	socketmap := &smtpgate.Server{Name: "socketmap", Addr: s.cfg.SocketmapAddr, MaxConns: 200, Idle: 10 * time.Minute,
		Logger: gateLog, Handler: &smtpgate.SocketmapHandler{Resolver: resolver, Logger: gateLog, Stats: s.stats}}
	policy := &smtpgate.Server{Name: "policy", Addr: s.cfg.PolicyAddr, MaxConns: 200, Idle: 10 * time.Minute,
		Logger: gateLog, Handler: &smtpgate.PolicyHandler{Resolver: resolver, Logger: gateLog, GlobalLimit: s.cfg.MaxMessageBytes, Stats: s.stats}}

	srv := httpx.NewServer(s.cfg.HTTPAddr, s.Handler(), s.logger)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return httpx.Serve(gctx, srv, s.cfg.ShutdownGrace, s.logger) })
	g.Go(func() error { return socketmap.ListenAndServe(gctx) })
	g.Go(func() error { return policy.ListenAndServe(gctx) })
	g.Go(func() error {
		s.logger.Info("listening", "listener", "lmtp", "addr", s.cfg.LMTPAddr)
		errc := make(chan error, 1)
		go func() { errc <- lmtp.ListenAndServe() }()
		select {
		case err := <-errc:
			return err
		case <-gctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownGrace)
			defer cancel()
			if err := lmtp.Shutdown(sctx); err != nil {
				_ = lmtp.Close()
			}
			return nil
		}
	})
	g.Go(func() error { pool.Run(gctx); return nil })
	g.Go(func() error {
		every(gctx, s.cfg.APICheckEvery, func() { s.checkAPI(gctx) })
		return nil
	})
	if s.probe != nil {
		g.Go(func() error {
			every(gctx, s.cfg.APICheckEvery, func() { s.checkSMTP(gctx) })
			return nil
		})
	}
	g.Go(func() error {
		every(gctx, 10*time.Minute, func() {
			if err := s.Maintain(gctx, time.Now()); err != nil && gctx.Err() == nil {
				s.logger.Error("queue maintenance failed", "error", err)
			}
		})
		return nil
	})
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, smtp.ErrServerClosed) {
		return err
	}
	return nil
}
