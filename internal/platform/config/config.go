// Package config provides small, explicit helpers for loading service
// configuration from environment variables. Each service defines its own
// typed Config struct and uses a Loader to populate it, collecting every
// problem so operators see all misconfigurations at once.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Lookup abstracts environment access so tests can supply values.
type Lookup func(key string) (string, bool)

// Loader reads typed values and accumulates validation errors.
type Loader struct {
	lookup Lookup
	errs   []error
}

// New returns a Loader backed by the process environment.
func New() *Loader { return &Loader{lookup: os.LookupEnv} }

// NewWithLookup returns a Loader backed by a custom lookup (used in tests).
func NewWithLookup(l Lookup) *Loader { return &Loader{lookup: l} }

func (l *Loader) raw(key string) (string, bool) {
	v, ok := l.lookup(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	return v, v != ""
}

// String returns the value of key or def when unset.
func (l *Loader) String(key, def string) string {
	if v, ok := l.raw(key); ok {
		return v
	}
	return def
}

// Int returns the integer value of key, or def when unset. Values outside
// [min, max] are reported as errors.
func (l *Loader) Int(key string, def, min, max int) int {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: %q is not an integer", key, v))
		return def
	}
	if n < min || n > max {
		l.errs = append(l.errs, fmt.Errorf("%s: %d is outside the allowed range [%d, %d]", key, n, min, max))
		return def
	}
	return n
}

// Duration returns the duration value of key (Go syntax, e.g. "2h"), or def.
func (l *Loader) Duration(key string, def, min, max time.Duration) time.Duration {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: %q is not a valid duration", key, v))
		return def
	}
	if d < min || d > max {
		l.errs = append(l.errs, fmt.Errorf("%s: %s is outside the allowed range [%s, %s]", key, d, min, max))
		return def
	}
	return d
}

// Bool returns the boolean value of key, or def.
func (l *Loader) Bool(key string, def bool) bool {
	v, ok := l.raw(key)
	if !ok {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.errs = append(l.errs, fmt.Errorf("%s: %q is not a boolean", key, v))
		return def
	}
	return b
}

// OneOf returns the value of key, which must be one of allowed.
func (l *Loader) OneOf(key, def string, allowed ...string) string {
	v := l.String(key, def)
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	l.errs = append(l.errs, fmt.Errorf("%s: %q must be one of %s", key, v, strings.Join(allowed, ", ")))
	return def
}

// OptionalSecret is like Secret but returns "" without error when unset.
// An empty secret file also counts as unset, so a deployment can always
// mount the file (Docker secrets must exist) and fill it only when needed.
func (l *Loader) OptionalSecret(key string, minLen int) string {
	path, hasFile := l.raw(key + "_FILE")
	_, hasVal := l.raw(key)
	if !hasFile && !hasVal {
		return ""
	}
	if hasFile {
		b, err := os.ReadFile(filepath.Clean(path)) //nolint:gosec // G304: trusted operator config
		if err == nil && strings.TrimSpace(string(b)) == "" {
			return ""
		}
	}
	return l.Secret(key, minLen)
}

// Secret returns a required secret. It is read from the file named by
// KEY_FILE (preferred; works with Docker secrets) or from KEY directly.
// Secrets shorter than minLen are rejected.
func (l *Loader) Secret(key string, minLen int) string {
	var v string
	if path, ok := l.raw(key + "_FILE"); ok {
		// The path is operator-supplied configuration, not user input.
		b, err := os.ReadFile(filepath.Clean(path)) //nolint:gosec // G304: trusted operator config
		if err != nil {
			l.errs = append(l.errs, fmt.Errorf("%s_FILE: cannot read secret file: %w", key, err))
			return ""
		}
		v = strings.TrimSpace(string(b))
	} else if s, ok := l.raw(key); ok {
		v = s
	}
	if v == "" {
		l.errs = append(l.errs, fmt.Errorf("%s (or %s_FILE) is required", key, key))
		return ""
	}
	if len(v) < minLen {
		l.errs = append(l.errs, fmt.Errorf("%s must be at least %d characters", key, minLen))
		return ""
	}
	return v
}

// Err returns all accumulated errors joined, or nil.
func (l *Loader) Err() error { return errors.Join(l.errs...) }
