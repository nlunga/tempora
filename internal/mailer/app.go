package mailer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/mailer/queue"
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
	cfg    Config
	logger *slog.Logger
	db     *sqlitedb.DB
	api    *apiclient.Client
	link   apiLink
}

// New opens the mailer database, applies migrations and prepares the spool.
func New(ctx context.Context, cfg Config, logger *slog.Logger) (*Service, error) {
	if err := os.MkdirAll(cfg.SpoolDir, 0o750); err != nil {
		return nil, fmt.Errorf("create spool directory: %w", err)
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
	return &Service{cfg: cfg, logger: logger, db: db, api: apiclient.New(cfg.APIInternalURL, cfg.InternalToken)}, nil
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
	status := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"service": "tempora-mailer",
			"version": Version,
			"api":     s.link.snapshot(),
		}})
	})
	mux.Handle("GET /internal/v1/status", svcauth.Require(s.cfg.InternalToken, s.logger, status))
	return httpx.Observe(s.logger, mux)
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

// Run serves until ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	srv := httpx.NewServer(s.cfg.HTTPAddr, s.Handler(), s.logger)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return httpx.Serve(gctx, srv, s.cfg.ShutdownGrace, s.logger) })
	g.Go(func() error {
		s.checkAPI(gctx)
		t := time.NewTicker(s.cfg.APICheckEvery)
		defer t.Stop()
		for {
			select {
			case <-gctx.Done():
				return nil
			case <-t.C:
				s.checkAPI(gctx)
			}
		}
	})
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
