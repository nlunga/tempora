// Package api wires together the core backend (Component B): the public
// REST API, the internal API used by the email engine, and the database.
package api

import (
	"fmt"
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

	// Domains
	Domains             []string
	DomainUserSelection bool

	// HTTP / abuse prevention
	SecureCookies         bool
	TrustedProxies        string
	GenerationEnabled     bool
	CreatePerHour         int
	CreateBurst           int
	APIPerMinute          int
	AuthFailuresPerMinute int
	MaxMailboxesPerClient int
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

		SecureCookies:         l.Bool("TEMPORA_COOKIE_SECURE", true),
		TrustedProxies:        l.String("TEMPORA_TRUSTED_PROXIES", clientip.DefaultTrusted),
		GenerationEnabled:     l.Bool("TEMPORA_GENERATION_ENABLED", true),
		CreatePerHour:         l.Int("TEMPORA_RATE_CREATE_PER_HOUR", 10, 1, 10000),
		CreateBurst:           l.Int("TEMPORA_RATE_CREATE_BURST", 5, 1, 1000),
		APIPerMinute:          l.Int("TEMPORA_RATE_API_PER_MINUTE", 300, 10, 100000),
		AuthFailuresPerMinute: l.Int("TEMPORA_RATE_AUTH_FAILURES_PER_MINUTE", 30, 1, 10000),
		MaxMailboxesPerClient: l.Int("TEMPORA_MAILBOX_MAX_PER_CLIENT", 5, 1, maxCookieMailboxesHint),
	}
	c.DBPath = l.String("TEMPORA_API_DB_PATH", filepath.Join(c.DataDir, "tempora.db"))

	var errs []error
	for _, raw := range strings.Split(l.String("TEMPORA_DOMAINS", ""), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		name, err := domain.NormalizeName(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("TEMPORA_DOMAINS: %w", err))
			continue
		}
		c.Domains = append(c.Domains, name)
	}
	if c.PreviousMailboxKey != "" && (c.PreviousKeyVersion < 1 || c.PreviousKeyVersion >= c.MailboxKeyVersion) {
		errs = append(errs, fmt.Errorf("TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION must be between 1 and TEMPORA_MAILBOX_KEY_VERSION-1"))
	}
	if c.MailboxMaxLifetime < c.MailboxLifetime {
		errs = append(errs, fmt.Errorf("TEMPORA_MAILBOX_MAX_LIFETIME (%s) must be >= TEMPORA_MAILBOX_LIFETIME (%s)",
			c.MailboxMaxLifetime, c.MailboxLifetime))
	}
	if _, err := clientip.New(c.TrustedProxies); err != nil {
		errs = append(errs, fmt.Errorf("TEMPORA_TRUSTED_PROXIES: %w", err))
	}
	if err := l.Err(); err != nil {
		errs = append([]error{err}, errs...)
	}
	return c, joinErrs(errs)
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
