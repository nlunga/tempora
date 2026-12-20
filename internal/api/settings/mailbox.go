package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nlunga/tempora/internal/api/mailbox"
)

// Mailbox and generation setting keys. Durations are stored as seconds.
const (
	KeyMailboxLifetime     = "mailbox.lifetime_seconds"
	KeyMailboxMaxLifetime  = "mailbox.max_lifetime_seconds"
	KeyMailboxMaxExtension = "mailbox.max_extensions"
	KeyMailboxMaxPerClient = "mailbox.max_per_client"
	KeyGenerationEnabled   = "generation.enabled"
)

var mailboxKeys = []string{KeyMailboxLifetime, KeyMailboxMaxLifetime, KeyMailboxMaxExtension, KeyMailboxMaxPerClient, KeyGenerationEnabled}

// Bounds for mailbox settings; they match the configuration bounds.
const (
	MinLifetime     = 5 * time.Minute
	MaxLifetime     = 7 * 24 * time.Hour
	MaxMaxLifetime  = 30 * 24 * time.Hour
	MaxExtensions   = 100
	MaxPerClientCap = 20 // the HTTP layer scans at most 20 mailbox cookies
)

// Mailbox holds mailbox lifetime, per-client and generation settings.
type Mailbox struct {
	Lifetime          time.Duration `json:"-"`
	MaxLifetime       time.Duration `json:"-"`
	MaxExtensions     int           `json:"max_extensions"`
	MaxPerClient      int           `json:"max_per_client"`
	GenerationEnabled bool          `json:"generation_enabled"`
}

// DefaultMailbox mirrors the configuration defaults.
var DefaultMailbox = Mailbox{Lifetime: 2 * time.Hour, MaxLifetime: 24 * time.Hour, MaxExtensions: 3, MaxPerClient: 5, GenerationEnabled: true}

func (m Mailbox) validate() error {
	switch {
	case m.Lifetime < MinLifetime || m.Lifetime > MaxLifetime:
		return fmt.Errorf("lifetime must be between %s and %s", MinLifetime, MaxLifetime)
	case m.MaxLifetime < m.Lifetime || m.MaxLifetime > MaxMaxLifetime:
		return fmt.Errorf("maximum lifetime must be between the lifetime and %s", MaxMaxLifetime)
	case m.MaxExtensions < 0 || m.MaxExtensions > MaxExtensions:
		return fmt.Errorf("extensions must be between 0 and %d", MaxExtensions)
	case m.MaxPerClient < 1 || m.MaxPerClient > MaxPerClientCap:
		return fmt.Errorf("addresses per browser must be between 1 and %d", MaxPerClientCap)
	}
	return nil
}

// WithMailboxDefaults sets the configuration defaults for mailbox settings.
func (s *Service) WithMailboxDefaults(d Mailbox) *Service { s.mailboxDefaults = d; return s }

// MailboxDefaults returns the configured defaults (before overrides).
func (s *Service) MailboxDefaults() Mailbox { return s.mailboxDefaults }

// MailboxSettings returns the effective mailbox settings. Stored values
// that fail to decode or validate are ignored in favour of the defaults.
func (s *Service) MailboxSettings(ctx context.Context) (Mailbox, error) {
	m := s.mailboxDefaults
	raw, err := s.store.GetSettings(ctx, mailboxKeys)
	if err != nil {
		return m, err
	}
	next := m
	if v, ok := decodeInt(raw, KeyMailboxLifetime); ok {
		next.Lifetime = time.Duration(v) * time.Second
	}
	if v, ok := decodeInt(raw, KeyMailboxMaxLifetime); ok {
		next.MaxLifetime = time.Duration(v) * time.Second
	}
	if v, ok := decodeInt(raw, KeyMailboxMaxExtension); ok {
		next.MaxExtensions = v
	}
	if v, ok := decodeInt(raw, KeyMailboxMaxPerClient); ok {
		next.MaxPerClient = v
	}
	if v, ok := raw[KeyGenerationEnabled]; ok {
		var b bool
		if json.Unmarshal([]byte(v), &b) == nil {
			next.GenerationEnabled = b
		}
	}
	if next.validate() != nil {
		next.Lifetime, next.MaxLifetime, next.MaxExtensions, next.MaxPerClient = m.Lifetime, m.MaxLifetime, m.MaxExtensions, m.MaxPerClient
	}
	return next, nil
}

func decodeInt(raw map[string]string, key string) (int, bool) {
	v, ok := raw[key]
	if !ok {
		return 0, false
	}
	var n int
	return n, json.Unmarshal([]byte(v), &n) == nil
}

// MailboxPolicy implements mailbox.PolicySource.
func (s *Service) MailboxPolicy(ctx context.Context) (mailbox.Policy, error) {
	m, err := s.MailboxSettings(ctx)
	return mailbox.Policy{Lifetime: m.Lifetime, MaxLifetime: m.MaxLifetime, MaxExtensions: m.MaxExtensions}, err
}

// GenerationEnabled reports whether new addresses may be created.
func (s *Service) GenerationEnabled(ctx context.Context) (bool, error) {
	m, err := s.MailboxSettings(ctx)
	return m.GenerationEnabled, err
}

// MaxMailboxesPerClient is the simultaneous active addresses per browser.
func (s *Service) MaxMailboxesPerClient(ctx context.Context) (int, error) {
	m, err := s.MailboxSettings(ctx)
	return m.MaxPerClient, err
}

// MailboxUpdate holds optional changes; nil fields are unchanged.
type MailboxUpdate struct {
	Lifetime          *time.Duration
	MaxLifetime       *time.Duration
	MaxExtensions     *int
	MaxPerClient      *int
	GenerationEnabled *bool
}

// UpdateMailboxSettings validates and saves mailbox settings.
func (s *Service) UpdateMailboxSettings(ctx context.Context, actor string, u MailboxUpdate) (Mailbox, error) {
	current, err := s.MailboxSettings(ctx)
	if err != nil {
		return current, err
	}
	next := current
	values := map[string]string{}
	changes := map[string]any{}
	if u.Lifetime != nil {
		next.Lifetime = u.Lifetime.Truncate(time.Second)
		values[KeyMailboxLifetime] = jsonValue(int(next.Lifetime / time.Second))
		changes["lifetime"] = next.Lifetime.String()
	}
	if u.MaxLifetime != nil {
		next.MaxLifetime = u.MaxLifetime.Truncate(time.Second)
		values[KeyMailboxMaxLifetime] = jsonValue(int(next.MaxLifetime / time.Second))
		changes["max_lifetime"] = next.MaxLifetime.String()
	}
	if u.MaxExtensions != nil {
		next.MaxExtensions = *u.MaxExtensions
		values[KeyMailboxMaxExtension] = jsonValue(next.MaxExtensions)
		changes["max_extensions"] = next.MaxExtensions
	}
	if u.MaxPerClient != nil {
		next.MaxPerClient = *u.MaxPerClient
		values[KeyMailboxMaxPerClient] = jsonValue(next.MaxPerClient)
		changes["max_per_client"] = next.MaxPerClient
	}
	if u.GenerationEnabled != nil {
		next.GenerationEnabled = *u.GenerationEnabled
		values[KeyGenerationEnabled] = jsonValue(next.GenerationEnabled)
		changes["generation_enabled"] = next.GenerationEnabled
	}
	if err := next.validate(); err != nil {
		return current, err
	}
	if len(values) == 0 {
		return current, nil
	}
	if err := s.store.PutSettings(ctx, values, actor, s.now()); err != nil {
		return current, err
	}
	action := "settings.mailbox.update"
	if len(values) == 1 && u.GenerationEnabled != nil {
		action = "settings.generation." + map[bool]string{true: "enable", false: "disable"}[next.GenerationEnabled]
	}
	if err := s.audit.Record(ctx, actor, action, "mailbox", changes); err != nil {
		return next, fmt.Errorf("change applied but audit event could not be written: %w", err)
	}
	return next, nil
}

// ResetMailboxSettings removes stored overrides, reverting to configuration.
func (s *Service) ResetMailboxSettings(ctx context.Context, actor string) (Mailbox, error) {
	if err := s.store.DeleteSettings(ctx, mailboxKeys); err != nil {
		return Mailbox{}, err
	}
	if err := s.audit.Record(ctx, actor, "settings.mailbox.reset", "mailbox", nil); err != nil {
		return s.mailboxDefaults, errors.Join(errors.New("change applied but audit event could not be written"), err)
	}
	return s.mailboxDefaults, nil
}
