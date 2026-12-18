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
type Config struct {
	HTTPAddr       string
	DataDir        string
	DBPath         string
	SpoolDir       string
	APIInternalURL string
	InternalToken  string
	LogFormat      string
	LogLevel       string
	ShutdownGrace  time.Duration
	APICheckEvery  time.Duration
}

// LoadConfig reads configuration from the given loader.
func LoadConfig(l *config.Loader) (Config, error) {
	c := Config{
		HTTPAddr:       l.String("TEMPORA_MAILER_HTTP_ADDR", ":8082"),
		DataDir:        l.String("TEMPORA_MAILER_DATA_DIR", "./data/mailer"),
		APIInternalURL: l.String("TEMPORA_API_INTERNAL_URL", "http://127.0.0.1:8081"),
		InternalToken:  l.Secret("TEMPORA_INTERNAL_TOKEN", 32),
		LogFormat:      l.OneOf("TEMPORA_LOG_FORMAT", "json", "json", "text"),
		LogLevel:       l.OneOf("TEMPORA_LOG_LEVEL", "info", "debug", "info", "warn", "error"),
		ShutdownGrace:  l.Duration("TEMPORA_SHUTDOWN_GRACE", 15*time.Second, time.Second, 2*time.Minute),
		APICheckEvery:  l.Duration("TEMPORA_MAILER_API_CHECK_INTERVAL", 30*time.Second, time.Second, 10*time.Minute),
	}
	c.DBPath = l.String("TEMPORA_MAILER_DB_PATH", filepath.Join(c.DataDir, "mailer.db"))
	c.SpoolDir = l.String("TEMPORA_MAILER_SPOOL_DIR", filepath.Join(c.DataDir, "spool"))
	return c, l.Err()
}
