// Package settings holds administrator-changeable runtime settings.
//
// Environment variables provide defaults; values saved by an administrator
// (stored in system_settings) override them. Settings are read from the
// database on use, so a change made by the admin CLI — a separate process —
// takes effect on the running server immediately.
package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
)

// Setting keys.
const (
	KeyDomainUserSelection = "domains.user_selection"
	KeyDomainStrategy      = "domains.strategy"
	KeyDomainPreferred     = "domains.preferred"
)

var domainKeys = []string{KeyDomainUserSelection, KeyDomainStrategy, KeyDomainPreferred}

// Store persists settings as JSON values.
type Store interface {
	GetSettings(ctx context.Context, keys []string) (map[string]string, error)
	PutSettings(ctx context.Context, values map[string]string, actor string, at time.Time) error
	DeleteSettings(ctx context.Context, keys []string) error
}

// Auditor records privileged changes.
type Auditor interface {
	Record(ctx context.Context, actor, action, target string, details map[string]any) error
}

// Service reads and changes settings.
type Service struct {
	store    Store
	audit    Auditor
	defaults domain.Settings
	domains  domain.Store
	now      func() time.Time

	mailboxDefaults Mailbox
}

// New returns a settings service. defaults come from configuration.
func New(store Store, audit Auditor, domains domain.Store, defaults domain.Settings) *Service {
	return &Service{store: store, audit: audit, domains: domains, defaults: defaults, now: time.Now, mailboxDefaults: DefaultMailbox}
}

// DomainSettings implements domain.SettingsSource.
func (s *Service) DomainSettings(ctx context.Context) (domain.Settings, error) {
	set := s.defaults
	raw, err := s.store.GetSettings(ctx, domainKeys)
	if err != nil {
		return set, err
	}
	// A stored value that fails to decode is ignored in favour of the
	// default rather than breaking mailbox creation.
	if v, ok := raw[KeyDomainUserSelection]; ok {
		var b bool
		if json.Unmarshal([]byte(v), &b) == nil {
			set.UserSelection = b
		}
	}
	if v, ok := raw[KeyDomainStrategy]; ok {
		var str string
		if json.Unmarshal([]byte(v), &str) == nil && domain.ValidStrategy(str) {
			set.Strategy = str
		}
	}
	if v, ok := raw[KeyDomainPreferred]; ok {
		var str string
		if json.Unmarshal([]byte(v), &str) == nil {
			set.Preferred = str
		}
	}
	return set, nil
}

// DomainUpdate holds optional changes; nil fields are unchanged.
type DomainUpdate struct {
	UserSelection *bool
	Strategy      *string
	Preferred     *string
}

// UpdateDomainSettings validates and saves domain selection settings.
func (s *Service) UpdateDomainSettings(ctx context.Context, actor string, u DomainUpdate) (domain.Settings, error) {
	current, err := s.DomainSettings(ctx)
	if err != nil {
		return current, err
	}
	next := current
	values := map[string]string{}
	changes := map[string]any{}
	if u.UserSelection != nil {
		next.UserSelection = *u.UserSelection
		values[KeyDomainUserSelection] = jsonValue(*u.UserSelection)
		changes["user_selection"] = *u.UserSelection
	}
	if u.Strategy != nil {
		if !domain.ValidStrategy(*u.Strategy) {
			return current, fmt.Errorf("unknown strategy %q (valid: %s)", *u.Strategy, strings.Join(domain.Strategies, ", "))
		}
		next.Strategy = *u.Strategy
		values[KeyDomainStrategy] = jsonValue(*u.Strategy)
		changes["strategy"] = *u.Strategy
	}
	if u.Preferred != nil {
		name := ""
		if *u.Preferred != "" {
			if name, err = domain.NormalizeName(*u.Preferred); err != nil {
				return current, err
			}
			if _, err := s.domains.GetDomainByName(ctx, name); err != nil {
				return current, fmt.Errorf("preferred domain %q: %w", name, err)
			}
		}
		next.Preferred = name
		values[KeyDomainPreferred] = jsonValue(name)
		changes["preferred"] = name
	}
	if next.Strategy == domain.StrategyPreferred && next.Preferred == "" {
		return current, fmt.Errorf("strategy %q requires a preferred domain", domain.StrategyPreferred)
	}
	if len(values) == 0 {
		return current, nil
	}
	if err := s.store.PutSettings(ctx, values, actor, s.now()); err != nil {
		return current, err
	}
	if err := s.audit.Record(ctx, actor, "settings.domains.update", "domains", changes); err != nil {
		return next, fmt.Errorf("change applied but audit event could not be written: %w", err)
	}
	return next, nil
}

// ResetDomainSettings removes stored overrides, reverting to configuration.
func (s *Service) ResetDomainSettings(ctx context.Context, actor string) (domain.Settings, error) {
	if err := s.store.DeleteSettings(ctx, domainKeys); err != nil {
		return domain.Settings{}, err
	}
	if err := s.audit.Record(ctx, actor, "settings.domains.reset", "domains", nil); err != nil {
		return s.defaults, fmt.Errorf("change applied but audit event could not be written: %w", err)
	}
	return s.defaults, nil
}

func jsonValue(v any) string {
	b, _ := json.Marshal(v) // bool and string values always marshal
	return string(b)
}
