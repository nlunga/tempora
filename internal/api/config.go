// Package api wires together the core backend (Component B): the public
// REST API, the internal API used by the email engine, and the database.
package api

import (
	"path/filepath"
	"time"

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
	}
	c.DBPath = l.String("TEMPORA_API_DB_PATH", filepath.Join(c.DataDir, "tempora.db"))
	return c, l.Err()
}
