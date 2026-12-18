// Package mailer wires together the independent email receiving and
// processing engine (Component C, Go side). Postfix terminates SMTP; this
// service validates recipients, durably queues accepted messages, parses
// them and hands them to the core backend over the internal API.
package mailer

import (
	"path/filepath"
	"time"

	"github.com/nlunga/tempora/internal/platform/config"
)

// Config is the complete runtime configuration of tempora-mailer.
// See docs/ENVIRONMENT_VARIABLES.md for descriptions and defaults.
type Config struct {
	HTTPAddr      string
	LMTPAddr      string
	SocketmapAddr string
	PolicyAddr    string
	// SMTPProbeAddr is Postfix's SMTP listener, probed for availability
	// (empty disables the probe).
	SMTPProbeAddr  string
	DataDir        string
	DBPath         string
	SpoolDir       string
	WorkDir        string
	APIInternalURL string
	InternalToken  string
	LogFormat      string
	LogLevel       string
	ShutdownGrace  time.Duration
	APICheckEvery  time.Duration

	MaxMessageBytes    int64
	MaxAttachmentBytes int64
	MaxAttachments     int
	MaxRecipients      int

	Workers         int
	MaxPending      int
	MaxAttempts     int
	JobRetention    time.Duration
	FailedRetention time.Duration
}

// LoadConfig reads configuration from the given loader.
func LoadConfig(l *config.Loader) (Config, error) {
	c := Config{
		HTTPAddr:       l.String("TEMPORA_MAILER_HTTP_ADDR", ":8082"),
		LMTPAddr:       l.String("TEMPORA_MAILER_LMTP_ADDR", ":10024"),
		SocketmapAddr:  l.String("TEMPORA_MAILER_SOCKETMAP_ADDR", ":10025"),
		PolicyAddr:     l.String("TEMPORA_MAILER_POLICY_ADDR", ":10026"),
		SMTPProbeAddr:  l.String("TEMPORA_MAILER_SMTP_PROBE_ADDR", ""),
		DataDir:        l.String("TEMPORA_MAILER_DATA_DIR", "./data/mailer"),
		APIInternalURL: l.String("TEMPORA_API_INTERNAL_URL", "http://127.0.0.1:8081"),
		InternalToken:  l.Secret("TEMPORA_INTERNAL_TOKEN", 32),
		LogFormat:      l.OneOf("TEMPORA_LOG_FORMAT", "json", "json", "text"),
		LogLevel:       l.OneOf("TEMPORA_LOG_LEVEL", "info", "debug", "info", "warn", "error"),
		ShutdownGrace:  l.Duration("TEMPORA_SHUTDOWN_GRACE", 15*time.Second, time.Second, 2*time.Minute),
		APICheckEvery:  l.Duration("TEMPORA_MAILER_API_CHECK_INTERVAL", 30*time.Second, time.Second, 10*time.Minute),

		MaxMessageBytes:    int64(l.Int("TEMPORA_SMTP_MESSAGE_SIZE_LIMIT", 10<<20, 64<<10, 100<<20)),
		MaxAttachmentBytes: int64(l.Int("TEMPORA_MAX_ATTACHMENT_BYTES", 10<<20, 1<<10, 100<<20)),
		MaxAttachments:     l.Int("TEMPORA_MAX_ATTACHMENTS", 20, 0, 200),
		MaxRecipients:      l.Int("TEMPORA_SMTP_MAX_RECIPIENTS", 20, 1, 1000),

		Workers:         l.Int("TEMPORA_MAILER_WORKERS", 2, 1, 32),
		MaxPending:      l.Int("TEMPORA_MAILER_MAX_PENDING", 5000, 10, 1_000_000),
		MaxAttempts:     l.Int("TEMPORA_MAILER_MAX_ATTEMPTS", 12, 1, 100),
		JobRetention:    l.Duration("TEMPORA_MAILER_JOB_RETENTION", 24*time.Hour, time.Hour, 30*24*time.Hour),
		FailedRetention: l.Duration("TEMPORA_MAILER_FAILED_RETENTION", 72*time.Hour, time.Hour, 30*24*time.Hour),
	}
	c.DBPath = l.String("TEMPORA_MAILER_DB_PATH", filepath.Join(c.DataDir, "mailer.db"))
	c.SpoolDir = l.String("TEMPORA_MAILER_SPOOL_DIR", filepath.Join(c.DataDir, "spool"))
	c.WorkDir = filepath.Join(c.DataDir, "work")
	return c, l.Err()
}
