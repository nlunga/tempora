package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"time"

	"github.com/nlunga/tempora/internal/api/alerts"
	"github.com/nlunga/tempora/internal/api/backup"
	"github.com/nlunga/tempora/internal/api/monitor"
	"github.com/nlunga/tempora/internal/platform/logring"
	"github.com/nlunga/tempora/internal/platform/metrics"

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
	// Backups copies the database on a schedule and on demand.
	Backups *backup.Service
}

// NewServices builds the services over a store.
func NewServices(store *sqlite.Store, cfg Config, logger *slog.Logger) (*Services, error) {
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
		Backups: backup.New(store.DB(), store, auditLog, backup.Config{Dir: cfg.BackupDir, Interval: cfg.BackupInterval, Keep: cfg.BackupKeep},
			logger.With("worker", "backup")),
	}, nil
}

// Run starts the public and internal listeners and background workers, and
// blocks until ctx is cancelled or a component fails.
func Run(ctx context.Context, cfg Config, logger *slog.Logger) error {
	// Warnings and errors are also kept in memory for the admin console.
	logs := logring.New(500)
	logger = slog.New(logring.Wrap(logger.Handler(), logs, slog.LevelWarn))
	db, err := OpenDatabase(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			logger.Error("closing database", "error", err)
		}
	}()
	svc, err := NewServices(sqlite.New(db), cfg, logger)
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
	registry := metrics.New()
	deps.Registry, deps.Metrics = registry, httpapi.NewMetrics(registry)
	registry.NewGaugeFunc("tempora_api_live_streams", "Open live-update streams.", func() float64 {
		return float64(deps.Events.Subscribers())
	})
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

	backups := svc.Backups
	if cfg.BackupInterval == 0 {
		logger.Warn("TEMPORA_BACKUP_INTERVAL=0: scheduled database backups are disabled")
	}
	var mailerClient *monitor.MailerClient
	if cfg.MailerStatusURL != "" {
		mailerClient = monitor.NewMailerClient(cfg.MailerStatusURL, cfg.InternalToken)
	}
	checks := []monitor.Checker{}
	for _, c := range deps.Checks {
		checks = append(checks, c)
	}
	mon := monitor.New(monitor.Sources{
		Version: Version, Checks: checks, Counts: store.OperationalCounts, DB: db,
		Schema: func(ctx context.Context) (sqlitedb.MigrationStatus, error) {
			return db.Status(ctx, sqlite.Migrations())
		},
		DataDir: cfg.DataDir, Retention: worker.Last, Mailer: mailerClient,
		Traffic: deps.Metrics.Snapshot, Streams: deps.Events.Subscribers, Domains: svc.Admin.List,
		Backup: backups.Status, Generation: svc.Settings.GenerationEnabled,
	})
	alertEngine := alerts.New(alerts.Thresholds{
		QueueDepth: cfg.Thresholds.QueueDepth, QueueAge: cfg.Thresholds.QueueAge,
		DiskFreePercent: cfg.Thresholds.DiskFreePercent, ErrorRatePercent: cfg.Thresholds.ErrorRatePercent,
		SMTPRejectRatio: cfg.Thresholds.SMTPRejectRatio, BackupMaxAge: cfg.Thresholds.BackupMaxAge,
		AuthFailures: cfg.Thresholds.AuthFailures,
	}, cfg.AlertWebhookURL, logger.With("component", "alerts"))
	deps.Admin = &httpapi.AdminDeps{
		Accounts: svc.Accounts, Domains: svc.Admin, Health: svc.Health, HealthStore: store,
		Settings: svc.Settings, Audit: svc.Audit, Monitor: mon, Alerts: alertEngine, Backups: backups, Logs: logs,
		Networks: cfg.AdminNetworks, LoginPerMinute: cfg.AdminLoginPerMinute,
		Fixed: map[string]any{
			"max_message_bytes": cfg.MaxMessageBytes, "max_attachment_bytes": cfg.MaxAttachmentBytes,
			"max_attachments": cfg.MaxAttachments, "create_per_hour": cfg.CreatePerHour, "create_burst": cfg.CreateBurst,
			"api_per_minute": cfg.APIPerMinute, "auth_failures_per_minute": cfg.AuthFailuresPerMinute,
			"tombstone_retention_seconds": int64(cfg.TombstoneRetention / time.Second),
			"mfa_available":               cfg.AdminKey != "", "admin_networks_restricted": len(cfg.AdminNetworks) > 0,
		},
	}
	if cfg.AdminKey == "" {
		logger.Warn("TEMPORA_ADMIN_KEY is not set: administrator MFA cannot be enabled")
	}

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
	g.Go(func() error { backups.Schedule(gctx); return nil })
	g.Go(func() error { alertEngine.Run(gctx, cfg.AlertInterval, mon.Overview); return nil })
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
