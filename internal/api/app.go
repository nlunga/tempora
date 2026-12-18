package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"golang.org/x/sync/errgroup"

	"github.com/nlunga/tempora/internal/api/httpapi"
	"github.com/nlunga/tempora/internal/api/store"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

// Version is overridden at build time via -ldflags.
var Version = "dev"

// OpenDatabase opens the core database and applies pending migrations.
func OpenDatabase(ctx context.Context, cfg Config, logger *slog.Logger) (*sqlitedb.DB, error) {
	db, err := sqlitedb.Open(ctx, cfg.DBPath, sqlitedb.Options{ReadConns: cfg.DBReadConns})
	if err != nil {
		return nil, err
	}
	st, err := db.Migrate(ctx, store.Migrations())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	logger.Info("database ready", "schema_version", st.Current)
	return db, nil
}

type dbCheck struct{ db *sqlitedb.DB }

func (dbCheck) Name() string                      { return "database" }
func (c dbCheck) Check(ctx context.Context) error { return c.db.Ping(ctx) }

type migrationCheck struct{ db *sqlitedb.DB }

func (migrationCheck) Name() string { return "migrations" }
func (c migrationCheck) Check(ctx context.Context) error {
	st, err := c.db.Status(ctx, store.Migrations())
	if err != nil {
		return err
	}
	if st.Pending > 0 || st.Current != st.Latest {
		return fmt.Errorf("schema at %d, latest %d, %d pending", st.Current, st.Latest, st.Pending)
	}
	return nil
}

// Run starts the public and internal listeners and blocks until ctx is
// cancelled or a listener fails.
func Run(ctx context.Context, cfg Config, logger *slog.Logger) error {
	db, err := OpenDatabase(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			logger.Error("closing database", "error", err)
		}
	}()

	deps := httpapi.Deps{
		Logger:        logger,
		InternalToken: cfg.InternalToken,
		Checks:        []httpapi.ReadinessChecker{dbCheck{db}, migrationCheck{db}},
	}
	public := httpx.NewServer(cfg.PublicAddr, httpapi.Public(deps), logger.With("listener", "public"))
	internal := httpx.NewServer(cfg.InternalAddr, httpapi.Internal(deps), logger.With("listener", "internal"))

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return httpx.Serve(gctx, public, cfg.ShutdownGrace, logger) })
	g.Go(func() error { return httpx.Serve(gctx, internal, cfg.ShutdownGrace, logger) })
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
