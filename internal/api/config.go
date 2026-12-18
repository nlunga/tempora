// Package api wires together the core backend (Component B): the public
// REST API, the internal API used by the email engine, and the database.
package api

import (
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/platform/clientip"
	"github.com/nlunga/tempora/internal/platform/config"
)

// Config is the complete runtime configuration of tempora-api.
// See docs/ENVIRONMENT_VARIABLES.md for descriptions and defaults.
type Config struct {
	PublicAddr    string
	InternalAddr  string
	DataDir       string
	DBPath        string
	DBReadConns   int
	LogFormat     string
	LogLevel      string
	ShutdownGrace time.Duration
	InternalToken string

	// Mailboxes
	MailboxKey          string
	MailboxKeyVersion   int
	PreviousMailboxKey  string
	PreviousKeyVersion  int
	MailboxLifetime     time.Duration
	MailboxMaxLifetime  time.Duration
	MailboxMaxExtension int
	LocalPartLength     int
	TombstoneRetention  time.Duration
	RetentionInterval   time.Duration

	// Message ingestion
	AttachmentDir      string
	MaxMessageBytes    int64
	MaxAttachmentBytes int64
	MaxAttachments     int

	// Domains
	Domains             []string
	DomainUserSelection bool
	DomainStrategy      string
	DomainPreferred     string
	HealthChecks        bool
	HealthInterval      time.Duration
	HealthHistory       time.Duration
	ExpectedMX          []string
	PublicIPs           []netip.Addr

	// Isolated HTML preview origin (empty PreviewOrigin disables previews)
	PreviewAddr   string
	PreviewOrigin string
	AppOrigin     string

	// HTTP / abuse prevention
	SecureCookies         bool
	TrustedProxies        string
	GenerationEnabled     bool
	CreatePerHour         int
	CreateBurst           int
	APIPerMinute          int
	AuthFailuresPerMinute int
	MaxMailboxesPerClient int

	// Administration
	AdminKey             string // seals TOTP secrets; optional (MFA unavailable without it)
	AdminNetworks        []netip.Prefix
	AdminIdleTimeout     time.Duration
	AdminSessionLifetime time.Duration
	AdminLoginPerMinute  int

	// Monitoring
	MailerStatusURL string
	AlertWebhookURL string
	AlertInterval   time.Duration
	Thresholds      Thresholds

	// Backups (BackupInterval 0 disables scheduled backups)
	BackupDir      string
	BackupInterval time.Duration
	BackupKeep     int
}

// Thresholds are the alert rules' trigger levels.
type Thresholds struct {
	QueueDepth       int
	QueueAge         time.Duration
	DiskFreePercent  int
	ErrorRatePercent int
	SMTPRejectRatio  int // percent of recipient checks rejected
	BackupMaxAge     time.Duration
	AuthFailures     int // failed mailbox authorizations per 5 minutes
}

// LoadConfig reads configuration from the given loader.
func LoadConfig(l *config.Loader) (Config, error) {
	c := Config{
		PublicAddr:    l.String("TEMPORA_API_PUBLIC_ADDR", ":8080"),
		InternalAddr:  l.String("TEMPORA_API_INTERNAL_ADDR", ":8081"),
		DataDir:       l.String("TEMPORA_API_DATA_DIR", "./data/api"),
		DBReadConns:   l.Int("TEMPORA_API_DB_READ_CONNS", 4, 1, 64),
		LogFormat:     l.OneOf("TEMPORA_LOG_FORMAT", "json", "json", "text"),
		LogLevel:      l.OneOf("TEMPORA_LOG_LEVEL", "info", "debug", "info", "warn", "error"),
		ShutdownGrace: l.Duration("TEMPORA_SHUTDOWN_GRACE", 15*time.Second, time.Second, 2*time.Minute),
		InternalToken: l.Secret("TEMPORA_INTERNAL_TOKEN", 32),

		MailboxKey:          l.Secret("TEMPORA_MAILBOX_KEY", 32),
		MailboxKeyVersion:   l.Int("TEMPORA_MAILBOX_KEY_VERSION", 1, 1, 1000),
		PreviousMailboxKey:  l.OptionalSecret("TEMPORA_MAILBOX_PREVIOUS_KEY", 32),
		PreviousKeyVersion:  l.Int("TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION", 0, 0, 999),
		MailboxLifetime:     l.Duration("TEMPORA_MAILBOX_LIFETIME", 2*time.Hour, 5*time.Minute, 7*24*time.Hour),
		MailboxMaxLifetime:  l.Duration("TEMPORA_MAILBOX_MAX_LIFETIME", 24*time.Hour, 5*time.Minute, 30*24*time.Hour),
		MailboxMaxExtension: l.Int("TEMPORA_MAILBOX_MAX_EXTENSIONS", 3, 0, 100),
		LocalPartLength:     l.Int("TEMPORA_MAILBOX_LOCAL_PART_LENGTH", 12, 10, 32),
		TombstoneRetention:  l.Duration("TEMPORA_MAILBOX_TOMBSTONE_RETENTION", 30*24*time.Hour, time.Hour, 365*24*time.Hour),
		RetentionInterval:   l.Duration("TEMPORA_RETENTION_INTERVAL", time.Minute, 5*time.Second, time.Hour),

		DomainUserSelection: l.Bool("TEMPORA_DOMAIN_USER_SELECTION", true),
		DomainStrategy:      l.OneOf("TEMPORA_DOMAIN_STRATEGY", domain.StrategyLeastRecentlyUsed, domain.Strategies...),
		HealthChecks:        l.Bool("TEMPORA_DOMAIN_HEALTH_CHECKS", true),
		HealthInterval:      l.Duration("TEMPORA_DOMAIN_HEALTH_INTERVAL", 15*time.Minute, time.Minute, 24*time.Hour),
		HealthHistory:       l.Duration("TEMPORA_DOMAIN_HEALTH_HISTORY", 90*24*time.Hour, 24*time.Hour, 3650*24*time.Hour),

		PreviewAddr:   l.String("TEMPORA_API_PREVIEW_ADDR", ":8082"),
		PreviewOrigin: strings.TrimSuffix(strings.TrimSpace(l.String("TEMPORA_PREVIEW_ORIGIN", "")), "/"),
		AppOrigin:     strings.TrimSuffix(strings.TrimSpace(l.String("TEMPORA_APP_ORIGIN", "")), "/"),

		SecureCookies:         l.Bool("TEMPORA_COOKIE_SECURE", true),
		TrustedProxies:        l.String("TEMPORA_TRUSTED_PROXIES", clientip.DefaultTrusted),
		GenerationEnabled:     l.Bool("TEMPORA_GENERATION_ENABLED", true),
		CreatePerHour:         l.Int("TEMPORA_RATE_CREATE_PER_HOUR", 10, 1, 10000),
		CreateBurst:           l.Int("TEMPORA_RATE_CREATE_BURST", 5, 1, 1000),
		APIPerMinute:          l.Int("TEMPORA_RATE_API_PER_MINUTE", 300, 10, 100000),
		AuthFailuresPerMinute: l.Int("TEMPORA_RATE_AUTH_FAILURES_PER_MINUTE", 30, 1, 10000),
		MaxMailboxesPerClient: l.Int("TEMPORA_MAILBOX_MAX_PER_CLIENT", 5, 1, maxCookieMailboxesHint),

		AdminKey:             l.OptionalSecret("TEMPORA_ADMIN_KEY", 32),
		AdminIdleTimeout:     l.Duration("TEMPORA_ADMIN_IDLE_TIMEOUT", 30*time.Minute, 5*time.Minute, 8*time.Hour),
		AdminSessionLifetime: l.Duration("TEMPORA_ADMIN_SESSION_LIFETIME", 12*time.Hour, 15*time.Minute, 7*24*time.Hour),
		AdminLoginPerMinute:  l.Int("TEMPORA_ADMIN_LOGIN_PER_MINUTE", 10, 1, 1000),

		MailerStatusURL: strings.TrimSpace(l.String("TEMPORA_MAILER_STATUS_URL", "")),
		AlertWebhookURL: strings.TrimSpace(l.String("TEMPORA_ALERT_WEBHOOK_URL", "")),
		AlertInterval:   l.Duration("TEMPORA_ALERT_INTERVAL", time.Minute, 10*time.Second, time.Hour),
		Thresholds: Thresholds{
			QueueDepth:       l.Int("TEMPORA_ALERT_QUEUE_DEPTH", 500, 1, 10_000_000),
			QueueAge:         l.Duration("TEMPORA_ALERT_QUEUE_AGE", 10*time.Minute, time.Minute, 24*time.Hour),
			DiskFreePercent:  l.Int("TEMPORA_ALERT_DISK_FREE_PERCENT", 10, 1, 90),
			ErrorRatePercent: l.Int("TEMPORA_ALERT_ERROR_RATE_PERCENT", 5, 1, 100),
			SMTPRejectRatio:  l.Int("TEMPORA_ALERT_SMTP_REJECT_PERCENT", 80, 1, 100),
			BackupMaxAge:     l.Duration("TEMPORA_ALERT_BACKUP_MAX_AGE", 36*time.Hour, time.Hour, 30*24*time.Hour),
			AuthFailures:     l.Int("TEMPORA_ALERT_AUTH_FAILURES", 200, 1, 10_000_000),
		},

		BackupInterval: l.Duration("TEMPORA_BACKUP_INTERVAL", 24*time.Hour, 0, 30*24*time.Hour),
		BackupKeep:     l.Int("TEMPORA_BACKUP_KEEP", 7, 1, 365),
	}
	c.BackupDir = l.String("TEMPORA_BACKUP_DIR", filepath.Join(c.DataDir, "backups"))
	c.DBPath = l.String("TEMPORA_API_DB_PATH", filepath.Join(c.DataDir, "tempora.db"))
	c.AttachmentDir = l.String("TEMPORA_API_ATTACHMENT_DIR", filepath.Join(c.DataDir, "attachments"))
	c.MaxMessageBytes = int64(l.Int("TEMPORA_SMTP_MESSAGE_SIZE_LIMIT", 10<<20, 64<<10, 100<<20))
	c.MaxAttachmentBytes = int64(l.Int("TEMPORA_MAX_ATTACHMENT_BYTES", 10<<20, 1<<10, 100<<20))
	c.MaxAttachments = l.Int("TEMPORA_MAX_ATTACHMENTS", 20, 0, 200)

	var errs []error
	for _, raw := range splitList(l.String("TEMPORA_DOMAINS", "")) {
		name, err := domain.NormalizeName(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("TEMPORA_DOMAINS: %w", err))
			continue
		}
		c.Domains = append(c.Domains, name)
	}
	if raw := strings.TrimSpace(l.String("TEMPORA_DOMAIN_PREFERRED", "")); raw != "" {
		name, err := domain.NormalizeName(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("TEMPORA_DOMAIN_PREFERRED: %w", err))
		}
		c.DomainPreferred = name
	}
	if c.DomainStrategy == domain.StrategyPreferred && c.DomainPreferred == "" {
		errs = append(errs, fmt.Errorf("TEMPORA_DOMAIN_STRATEGY=preferred requires TEMPORA_DOMAIN_PREFERRED"))
	}
	for _, raw := range splitList(l.String("TEMPORA_DOMAIN_EXPECTED_MX", "")) {
		name, err := domain.NormalizeName(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("TEMPORA_DOMAIN_EXPECTED_MX: %w", err))
			continue
		}
		c.ExpectedMX = append(c.ExpectedMX, name)
	}
	for _, raw := range splitList(l.String("TEMPORA_DOMAIN_PUBLIC_IPS", "")) {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("TEMPORA_DOMAIN_PUBLIC_IPS: invalid IP %q", raw))
			continue
		}
		c.PublicIPs = append(c.PublicIPs, ip.Unmap())
	}
	if c.PreviousMailboxKey != "" && (c.PreviousKeyVersion < 1 || c.PreviousKeyVersion >= c.MailboxKeyVersion) {
		errs = append(errs, fmt.Errorf("TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION must be between 1 and TEMPORA_MAILBOX_KEY_VERSION-1"))
	}
	if c.MailboxMaxLifetime < c.MailboxLifetime {
		errs = append(errs, fmt.Errorf("TEMPORA_MAILBOX_MAX_LIFETIME (%s) must be >= TEMPORA_MAILBOX_LIFETIME (%s)",
			c.MailboxMaxLifetime, c.MailboxLifetime))
	}
	errs = append(errs, validatePreviewOrigins(c.PreviewOrigin, c.AppOrigin)...)
	for _, raw := range splitList(l.String("TEMPORA_ADMIN_ALLOWED_NETWORKS", "")) {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			a, aerr := netip.ParseAddr(raw)
			if aerr != nil {
				errs = append(errs, fmt.Errorf("TEMPORA_ADMIN_ALLOWED_NETWORKS: invalid network %q", raw))
				continue
			}
			p = netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
		}
		c.AdminNetworks = append(c.AdminNetworks, p.Masked())
	}
	if c.AdminSessionLifetime < c.AdminIdleTimeout {
		errs = append(errs, fmt.Errorf("TEMPORA_ADMIN_SESSION_LIFETIME must be >= TEMPORA_ADMIN_IDLE_TIMEOUT"))
	}
	for key, v := range map[string]string{"TEMPORA_MAILER_STATUS_URL": c.MailerStatusURL, "TEMPORA_ALERT_WEBHOOK_URL": c.AlertWebhookURL} {
		if v == "" {
			continue
		}
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			errs = append(errs, fmt.Errorf("%s must be an http(s) URL without credentials", key))
		}
	}
	if c.BackupInterval != 0 && c.BackupInterval < time.Hour {
		errs = append(errs, fmt.Errorf("TEMPORA_BACKUP_INTERVAL must be 0 (disabled) or at least 1h"))
	}
	if _, err := clientip.New(c.TrustedProxies); err != nil {
		errs = append(errs, fmt.Errorf("TEMPORA_TRUSTED_PROXIES: %w", err))
	}
	if err := l.Err(); err != nil {
		errs = append([]error{err}, errs...)
	}
	return c, joinErrs(errs)
}

// validatePreviewOrigins checks the preview and application origins. The
// preview origin must be a different host from the application: cookies
// are scoped by host (not port), so a shared host would expose mailbox
// cookies to email content.
func validatePreviewOrigins(previewOrigin, appOrigin string) []error {
	if previewOrigin == "" {
		return nil
	}
	p, err := parseOrigin(previewOrigin)
	if err != nil {
		return []error{fmt.Errorf("TEMPORA_PREVIEW_ORIGIN: %w", err)}
	}
	if appOrigin == "" {
		return []error{fmt.Errorf("TEMPORA_APP_ORIGIN is required when TEMPORA_PREVIEW_ORIGIN is set")}
	}
	a, err := parseOrigin(appOrigin)
	if err != nil {
		return []error{fmt.Errorf("TEMPORA_APP_ORIGIN: %w", err)}
	}
	if strings.EqualFold(p.Hostname(), a.Hostname()) {
		return []error{fmt.Errorf("TEMPORA_PREVIEW_ORIGIN must use a different host from TEMPORA_APP_ORIGIN (cookies are shared across ports)")}
	}
	return nil
}

func parseOrigin(v string) (*url.URL, error) {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%q is not an origin like https://preview.example", v)
	}
	return u, nil
}

// splitList splits a comma-separated value, dropping empty items.
func splitList(v string) []string {
	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// maxCookieMailboxesHint mirrors the HTTP layer's cookie scan bound.
const maxCookieMailboxesHint = 20

func joinErrs(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(errs))
	for _, e := range errs {
		msgs = append(msgs, e.Error())
	}
	return fmt.Errorf("%s", strings.Join(msgs, "\n"))
}
