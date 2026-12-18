// Package domain manages receiving email domains and chooses which domain a
// new mailbox is created on. It never selects a disabled or failing domain.
//
// Phase 3 provides the data model, bootstrap from configuration and
// least-recently-assigned selection. Phase 4 adds administration, health
// checks and configurable rotation strategies on top of this package.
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
	ID              string
	Name            string
	Status          string
	UserSelectable  bool
	Weight          int
	HealthStatus    string
	HealthDetail    string
	HealthCheckedAt *time.Time
	MaxMessageBytes *int64
	LastAssignedAt  *time.Time
	LastReceivedAt  *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Eligible reports whether new mailboxes may be created on d. Domains whose
// health has not been checked yet ("unknown") are eligible so a fresh
// install works before the first health check; "failing" never is.
func (d Domain) Eligible() bool {
	return d.Status == StatusActive && d.HealthStatus != HealthFailing
}

// Errors.
var (
	ErrNoDomainAvailable = errors.New("no receiving domain is available")
	ErrDomainUnavailable = errors.New("requested domain is not available")
)

// Store is the persistence the domain module needs.
type Store interface {
	ListDomains(ctx context.Context) ([]Domain, error)
	// EnsureDomain inserts d if no domain with its name exists. Existing
	// rows are left untouched so administrative changes survive restarts.
	EnsureDomain(ctx context.Context, d Domain) (created bool, err error)
}

// Service implements domain selection.
type Service struct {
	store              Store
	allowUserSelection bool
	now                func() time.Time
}

// NewService returns a domain service.
func NewService(store Store, allowUserSelection bool) *Service {
	return &Service{store: store, allowUserSelection: allowUserSelection, now: time.Now}
}

// UserSelectionAllowed reports whether visitors may choose a domain.
func (s *Service) UserSelectionAllowed() bool { return s.allowUserSelection }

var hostnameRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// NormalizeName lowercases and validates a domain name.
func NormalizeName(name string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if len(n) < 3 || len(n) > 253 || !hostnameRE.MatchString(n) {
		return "", fmt.Errorf("invalid domain name %q", name)
	}
	return n, nil
}

// Bootstrap ensures every configured domain exists.
func (s *Service) Bootstrap(ctx context.Context, names []string) (created []string, err error) {
	for _, raw := range names {
		name, err := NormalizeName(raw)
		if err != nil {
			return created, err
		}
		now := s.now()
		ok, err := s.store.EnsureDomain(ctx, Domain{
			ID: ids.New(), Name: name, Status: StatusActive, UserSelectable: true,
			Weight: 100, HealthStatus: HealthUnknown, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return created, err
		}
		if ok {
			created = append(created, name)
		}
	}
	return created, nil
}

// PublicDomains returns the names visitors may choose from (empty when user
// selection is disabled). No health or infrastructure detail is exposed.
func (s *Service) PublicDomains(ctx context.Context) ([]string, error) {
	if !s.allowUserSelection {
		return []string{}, nil
	}
	all, err := s.store.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, d := range all {
		if d.Eligible() && d.UserSelectable {
			names = append(names, d.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// Pick chooses the domain for a new mailbox. A non-empty requested name is
// honoured only when user selection is enabled and that domain is eligible
// and selectable; otherwise ErrDomainUnavailable is returned (the request
// is never silently moved to another domain). Without a request, the
// eligible domain assigned least recently is chosen.
func (s *Service) Pick(ctx context.Context, requested string) (Domain, error) {
	all, err := s.store.ListDomains(ctx)
	if err != nil {
		return Domain{}, err
	}
	if requested != "" {
		name, err := NormalizeName(requested)
		if err != nil || !s.allowUserSelection {
			return Domain{}, ErrDomainUnavailable
		}
		for _, d := range all {
			if d.Name == name && d.Eligible() && d.UserSelectable {
				return d, nil
			}
		}
		return Domain{}, ErrDomainUnavailable
	}
	var best *Domain
	for i := range all {
		d := &all[i]
		if !d.Eligible() {
			continue
		}
		if best == nil || assignedBefore(d, best) {
			best = d
		}
	}
	if best == nil {
		return Domain{}, ErrNoDomainAvailable
	}
	return *best, nil
}

func assignedBefore(a, b *Domain) bool {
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
