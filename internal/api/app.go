package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"

	"github.com/nlunga/tempora/internal/api/events"

	"golang.org/x/sync/errgroup"

	"github.com/nlunga/tempora/internal/api/attachments"
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/domainhealth"
	"github.com/nlunga/tempora/internal/api/httpapi"
	"github.com/nlunga/tempora/internal/api/ingest"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/preview"
	"github.com/nlunga/tempora/internal/api/retention"
	"github.com/nlunga/tempora/internal/api/settings"
	"github.com/nlunga/tempora/internal/api/store/sqlite"
	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/clientip"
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
	st, err := db.Migrate(ctx, sqlite.Migrations())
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
	st, err := c.db.Status(ctx, sqlite.Migrations())
	if err != nil {
		return err
	}
	if st.Pending > 0 || st.Current != st.Latest {
		return fmt.Errorf("schema at %d, latest %d, %d pending", st.Current, st.Latest, st.Pending)
	}
	return nil
}

// Services are the business services shared by the server and the admin CLI.
type Services struct {
	Store    *sqlite.Store
	Audit    *audit.Log
	Settings *settings.Service
	Domains  *domain.Service
	Admin    *domain.Admin
	Health   *domainhealth.Checker
	// HealthChecks reports whether automatic DNS checks are enabled.
	HealthChecks bool
	// Accounts manages administrator accounts and sessions.
	Accounts *admin.Service
}

// NewServices builds the services over a store.
func NewServices(store *sqlite.Store, cfg Config) (*Services, error) {
	auditLog := audit.New(store)
	accounts, err := admin.New(store, auditLog, admin.Config{
		IdleTimeout: cfg.AdminIdleTimeout, AbsoluteTimeout: cfg.AdminSessionLifetime,
		MaxFailures: admin.DefaultConfig.MaxFailures, LockoutDuration: admin.DefaultConfig.LockoutDuration,
	}, cfg.AdminKey)
	if err != nil {
		return nil, fmt.Errorf("TEMPORA_ADMIN_KEY: %w", err)
	}
	set := settings.New(store, auditLog, store, domain.Settings{
		UserSelection: cfg.DomainUserSelection, Strategy: cfg.DomainStrategy, Preferred: cfg.DomainPreferred,
	}).WithMailboxDefaults(settings.Mailbox{
		Lifetime: cfg.MailboxLifetime, MaxLifetime: cfg.MailboxMaxLifetime, MaxExtensions: cfg.MailboxMaxExtension,
		MaxPerClient: cfg.MaxMailboxesPerClient, GenerationEnabled: cfg.GenerationEnabled,
	})
	domains := domain.NewService(store, set, rand.IntN)
	return &Services{
		Store: store, Audit: auditLog, Settings: set, Domains: domains,
		Admin:        domain.NewAdmin(domains, auditLog),
		Health:       domainhealth.NewChecker(net.DefaultResolver, domainhealth.Config{MXHosts: cfg.ExpectedMX, PublicIPs: cfg.PublicIPs}),
		HealthChecks: cfg.HealthChecks,
		Accounts:     accounts,
	}, nil
}

// Run starts the public and internal listeners and background workers, and
// blocks until ctx is cancelled or a component fails.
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
	svc, err := NewServices(sqlite.New(db), cfg)
	if err != nil {
		return err
	}
	store, domains := svc.Store, svc.Domains
	created, err := domains.Bootstrap(ctx, cfg.Domains)
	if err != nil {
		return fmt.Errorf("bootstrap domains: %w", err)
	}
	if len(created) > 0 {
		logger.Info("receiving domains added from configuration", "domains", created)
	}
	if !cfg.HealthChecks {
		logger.Warn("TEMPORA_DOMAIN_HEALTH_CHECKS=false: domain DNS is not being verified")
	}

	keys, err := mailbox.NewKeyring(cfg.MailboxKeyVersion, []byte(cfg.MailboxKey))
	if err != nil {
		return err
	}
	if cfg.PreviousMailboxKey != "" {
		if err := keys.AddPrevious(cfg.PreviousKeyVersion, []byte(cfg.PreviousMailboxKey)); err != nil {
			return err
		}
		logger.Info("mailbox key rotation active", "current_version", cfg.MailboxKeyVersion, "previous_version", cfg.PreviousKeyVersion)
	}
	mailboxes := mailbox.NewService(store, domains, keys, mailbox.Config{
		Lifetime: cfg.MailboxLifetime, MaxLifetime: cfg.MailboxMaxLifetime,
		MaxExtensions: cfg.MailboxMaxExtension, LocalPartLength: cfg.LocalPartLength,
	}).WithPolicy(svc.Settings)
	resolver, err := clientip.New(cfg.TrustedProxies)
	if err != nil {
		return err
	}
	files, err := attachments.New(cfg.AttachmentDir)
	if err != nil {
		return err
	}
	ingester := ingest.New(store, files, ingest.Limits{
		MaxMessageBytes: cfg.MaxMessageBytes, MaxAttachmentBytes: cfg.MaxAttachmentBytes,
		MaxAttachments: cfg.MaxAttachments,
		MaxTextBytes:   contract.MaxTextBodyBytes, MaxHTMLBytes: contract.MaxHTMLBodyBytes,
	})

	deps := httpapi.Deps{
		Logger:        logger,
		InternalToken: cfg.InternalToken,
		Checks:        []httpapi.ReadinessChecker{dbCheck{db}, migrationCheck{db}},
		Mailboxes:     mailboxes,
		Domains:       domains,
		Messages:      store,
		Attachments:   files,
		Ingest:        ingester,
		ClientIP:      resolver,
		SecureCookie:  cfg.SecureCookies,
		Limits: httpapi.Limits{
			CreatePerHour: cfg.CreatePerHour, CreateBurst: cfg.CreateBurst,
			APIPerMinute: cfg.APIPerMinute, AuthFailuresPerMinute: cfg.AuthFailuresPerMinute,
			MaxTrackedClients: 100_000,
		},
		Runtime: svc.Settings,
		Events: events.New(events.Limits{
			MaxSubscribers: 2000, MaxPerClient: 6, MailboxesPerSub: 20, SubscriberBacklog: 16,
		}),
	}
	var previews *preview.Tickets
	if cfg.PreviewOrigin != "" {
		previews = preview.NewTickets(10_000, nil)
		deps.Previews, deps.PreviewOrigin = previews, cfg.PreviewOrigin
	} else {
		logger.Warn("TEMPORA_PREVIEW_ORIGIN is not set: HTML previews are disabled (messages are shown as text)")
	}
	if !cfg.SecureCookies {
		logger.Warn("TEMPORA_COOKIE_SECURE=false: mailbox cookies are not marked Secure; use only for local development")
	}

	worker := retention.NewWorker(store, retention.Config{
		Interval: cfg.RetentionInterval, TombstoneRetention: cfg.TombstoneRetention,
		OrphanInterval: 15 * time.Minute,
		OrphanSweep: func(ctx context.Context, now time.Time) (int, error) {
			// The age guard covers ingests that have written files but
			// not yet committed their database rows.
			return files.SweepOrphans(ctx, 10*time.Minute, now, store.AttachmentExists)
		},
	}, logger.With("worker", "retention"))

	public := httpx.NewServer(cfg.PublicAddr, httpapi.Public(deps), logger.With("listener", "public"))
	// Live streams never finish on their own; end them when shutdown starts
	// so graceful shutdown does not wait out the grace period.
	public.RegisterOnShutdown(deps.Events.Close)
	internal := httpx.NewServer(cfg.InternalAddr, httpapi.Internal(deps), logger.With("listener", "internal"))

	g, gctx := errgroup.WithContext(ctx)
	if previews != nil {
		// The preview listener serves untrusted, sanitized email HTML for
		// the separate preview origin. It shares no handler, cookie or
		// route with the public API.
		pl := logger.With("listener", "preview")
		previewSrv := httpx.NewServer(cfg.PreviewAddr, httpx.ObserveRoutes(pl, preview.NewHandler(preview.HandlerConfig{
			Tickets: previews, Store: store, Files: files, Logger: pl,
			Origin: cfg.PreviewOrigin, AppOrigin: cfg.AppOrigin,
		})), pl)
		g.Go(func() error { return httpx.Serve(gctx, previewSrv, cfg.ShutdownGrace, logger) })
	}
	g.Go(func() error { return httpx.Serve(gctx, public, cfg.ShutdownGrace, logger) })
	g.Go(func() error { return httpx.Serve(gctx, internal, cfg.ShutdownGrace, logger) })
	g.Go(func() error { worker.Run(gctx); return nil })
	if cfg.HealthChecks {
		health := domainhealth.NewWorker(svc.Health, store, logger.With("worker", "domain_health"),
			cfg.HealthInterval, cfg.HealthHistory)
		g.Go(func() error { return health.Run(gctx) })
	}
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}
