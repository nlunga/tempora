// Package domain manages receiving email domains: configuration, health,
// and the choice of domain for each new mailbox.
//
// Invariant: a domain that is disabled, not accepting mail, or failing its
// health checks is never selected for a new mailbox.
package domain

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/platform/ids"
)

// Status values.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// Health values.
const (
	HealthUnknown  = "unknown"
	HealthHealthy  = "healthy"
	HealthDegraded = "degraded"
	HealthFailing  = "failing"
)

// Domain is a receiving email domain.
type Domain struct {
	ID                 string
	Name               string
	Status             string
	UserSelectable     bool
	AcceptsMail        bool
	HealthCheckEnabled bool
	Weight             int
	HealthStatus       string
	HealthDetail       string
	HealthCheckedAt    *time.Time
	MaxMessageBytes    *int64
	LastAssignedAt     *time.Time
	LastReceivedAt     *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Eligible reports whether new mailboxes may be created on d. Domains whose
// health has not been checked ("unknown") are eligible so a fresh install
// works before the first check; "failing" never is.
func (d Domain) Eligible() bool {
	return d.Status == StatusActive && d.AcceptsMail && d.HealthStatus != HealthFailing
}

// HealthEvent is one recorded health status change.
type HealthEvent struct {
	Status    string
	Detail    string
	CreatedAt time.Time
}

// Errors.
var (
	ErrNoDomainAvailable = errors.New("no receiving domain is available")
	ErrDomainUnavailable = errors.New("requested domain is not available")
	ErrNotFound          = errors.New("domain not found")
	ErrExists            = errors.New("domain already exists")
	ErrInUse             = errors.New("domain still has addresses")
	// ErrInvalid matches (errors.Is) every input validation error.
	ErrInvalid = errors.New("invalid domain input")
)

// invalidError is a validation error whose message is shown as-is.
type invalidError struct{ msg string }

func (e *invalidError) Error() string        { return e.msg }
func (e *invalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error { return &invalidError{fmt.Sprintf(format, args...)} }

// Rotation strategies for automatic domain assignment.
const (
	// StrategyLeastRecentlyUsed cycles through eligible domains in turn.
	StrategyLeastRecentlyUsed = "least_recently_used"
	// StrategyWeightedRandom picks randomly in proportion to each weight.
	StrategyWeightedRandom = "weighted_random"
	// StrategyPreferred always uses Settings.Preferred while it is
	// eligible, falling back to least-recently-used otherwise.
	StrategyPreferred = "preferred"
)

// Strategies lists the valid strategy names.
var Strategies = []string{StrategyLeastRecentlyUsed, StrategyWeightedRandom, StrategyPreferred}

// ValidStrategy reports whether s names a strategy.
func ValidStrategy(s string) bool {
	for _, x := range Strategies {
		if x == s {
			return true
		}
	}
	return false
}

// Settings are the administrator-controlled selection settings.
type Settings struct {
	UserSelection bool
	Strategy      string
	Preferred     string
}

// SettingsSource supplies current settings (read on every selection so
// changes made by another process take effect immediately).
type SettingsSource interface {
	DomainSettings(ctx context.Context) (Settings, error)
}

// StaticSettings is a fixed SettingsSource.
type StaticSettings Settings

// DomainSettings implements SettingsSource.
func (s StaticSettings) DomainSettings(context.Context) (Settings, error) { return Settings(s), nil }

// Store is the persistence the domain module needs.
type Store interface {
	ListDomains(ctx context.Context) ([]Domain, error)
	GetDomainByName(ctx context.Context, name string) (Domain, error)
	// EnsureDomain inserts d if no domain with its name exists. Existing
	// rows are left untouched so administrative changes survive restarts.
	EnsureDomain(ctx context.Context, d Domain) (created bool, err error)
	CreateDomain(ctx context.Context, d Domain) error
	// UpdateDomain saves the configuration fields of d.
	UpdateDomain(ctx context.Context, d Domain) error
	// DeleteDomain removes a domain with no addresses (else ErrInUse).
	DeleteDomain(ctx context.Context, id string) error
	// RecordHealth stores a check result and appends a history event when
	// the status changed.
	RecordHealth(ctx context.Context, id, status, detail string, at time.Time) (changed bool, err error)
	DomainHealthEvents(ctx context.Context, id string, limit int) ([]HealthEvent, error)
	// ActiveAddressCounts maps domain ID to its number of active mailboxes.
	ActiveAddressCounts(ctx context.Context) (map[string]int, error)
}

// Service implements domain queries and selection.
type Service struct {
	store    Store
	settings SettingsSource
	now      func() time.Time
	randIntN func(n int) int
}

// NewService returns a domain service. randIntN supplies non-security
// randomness for weighted selection (math/rand/v2 IntN in production).
func NewService(store Store, settings SettingsSource, randIntN func(int) int) *Service {
	return &Service{store: store, settings: settings, now: time.Now, randIntN: randIntN}
}

// WithClock overrides the time source (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// Store returns the underlying store (for the admin and health modules).
func (s *Service) Store() Store { return s.store }

// Settings returns the current selection settings.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	return s.settings.DomainSettings(ctx)
}

var hostnameRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// NormalizeName lowercases and validates a domain name.
func NormalizeName(name string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if len(n) < 3 || len(n) > 253 || !hostnameRE.MatchString(n) {
		return "", invalid("invalid domain name %q", name)
	}
	return n, nil
}

// newDomain returns a domain with defaults for the given name.
func newDomain(name string, now time.Time) Domain {
	return Domain{
		ID: ids.New(), Name: name, Status: StatusActive, UserSelectable: true, AcceptsMail: true,
		HealthCheckEnabled: true, Weight: 100, HealthStatus: HealthUnknown, CreatedAt: now, UpdatedAt: now,
	}
}

// Bootstrap ensures every configured domain exists.
func (s *Service) Bootstrap(ctx context.Context, names []string) (created []string, err error) {
	for _, raw := range names {
		name, err := NormalizeName(raw)
		if err != nil {
			return created, err
		}
		ok, err := s.store.EnsureDomain(ctx, newDomain(name, s.now()))
		if err != nil {
			return created, err
		}
		if ok {
			created = append(created, name)
		}
	}
	return created, nil
}

// PublicDomains reports whether visitors may choose a domain and, if so,
// the names they may choose from. No health or infrastructure detail is
// exposed.
func (s *Service) PublicDomains(ctx context.Context) (selectionEnabled bool, names []string, err error) {
	set, err := s.settings.DomainSettings(ctx)
	if err != nil {
		return false, nil, err
	}
	names = []string{}
	if !set.UserSelection {
		return false, names, nil
	}
	all, err := s.store.ListDomains(ctx)
	if err != nil {
		return false, nil, err
	}
	for _, d := range all {
		if d.Eligible() && d.UserSelectable {
			names = append(names, d.Name)
		}
	}
	sort.Strings(names)
	return true, names, nil
}

// Pick chooses the domain for a new mailbox.
//
// A non-empty requested name is honoured only when user selection is
// enabled and that domain is eligible and selectable; otherwise
// ErrDomainUnavailable is returned (never silently another domain).
//
// Automatic selection considers eligible domains with weight > 0 (weight 0
// drains a domain from rotation while keeping it user-selectable). It is
// health-aware: degraded domains are used only when no healthy or
// not-yet-checked domain is available. Within that tier the configured
// strategy decides.
func (s *Service) Pick(ctx context.Context, requested string) (Domain, error) {
	set, err := s.settings.DomainSettings(ctx)
	if err != nil {
		return Domain{}, err
	}
	all, err := s.store.ListDomains(ctx)
	if err != nil {
		return Domain{}, err
	}
	if requested != "" {
		name, err := NormalizeName(requested)
		if err != nil || !set.UserSelection {
			return Domain{}, ErrDomainUnavailable
		}
		for _, d := range all {
			if d.Name == name && d.Eligible() && d.UserSelectable {
				return d, nil
			}
		}
		return Domain{}, ErrDomainUnavailable
	}

	var good, degraded []Domain
	for _, d := range all {
		if !d.Eligible() || d.Weight <= 0 {
			continue
		}
		if d.HealthStatus == HealthDegraded {
			degraded = append(degraded, d)
		} else {
			good = append(good, d)
		}
	}
	candidates := good
	if len(candidates) == 0 {
		candidates = degraded
	}
	if len(candidates) == 0 {
		return Domain{}, ErrNoDomainAvailable
	}

	switch set.Strategy {
	case StrategyPreferred:
		for _, d := range candidates {
			if d.Name == set.Preferred {
				return d, nil
			}
		}
	case StrategyWeightedRandom:
		return s.weighted(candidates), nil
	}
	return leastRecentlyUsed(candidates), nil
}

func (s *Service) weighted(c []Domain) Domain {
	total := 0
	for _, d := range c {
		total += d.Weight
	}
	r := s.randIntN(total)
	for _, d := range c {
		if r < d.Weight {
			return d
		}
		r -= d.Weight
	}
	return c[len(c)-1]
}

func leastRecentlyUsed(c []Domain) Domain {
	best := c[0]
	for _, d := range c[1:] {
		if assignedBefore(d, best) {
			best = d
		}
	}
	return best
}

func assignedBefore(a, b Domain) bool {
	switch {
	case a.LastAssignedAt == nil && b.LastAssignedAt != nil:
		return true
	case a.LastAssignedAt != nil && b.LastAssignedAt == nil:
		return false
	case a.LastAssignedAt != nil && !a.LastAssignedAt.Equal(*b.LastAssignedAt):
		return a.LastAssignedAt.Before(*b.LastAssignedAt)
	}
	return a.Name < b.Name
}
