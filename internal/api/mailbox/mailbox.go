// Package mailbox implements temporary mailboxes: address generation,
// access credentials, authorization, expiry, extension and deletion.
//
// Security model:
//   - The public email address and the mailbox ID are not secrets.
//   - Access requires a separate 256-bit token, issued once at creation and
//     delivered to the browser in an HttpOnly cookie by the HTTP layer.
//   - Only HMAC-SHA256(key, mailboxID || 0x00 || token) is stored; binding
//     the hash to the mailbox ID means a token cannot be replayed against a
//     different mailbox even if hashes were swapped in the database.
//   - Verification uses constant-time comparison.
//   - Every failure mode an attacker could probe (unknown ID, wrong token,
//     deleted mailbox) returns the same ErrNotFound. Only a caller holding
//     the correct token learns that a mailbox has expired (ErrExpired).
package mailbox

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/platform/ids"
)

// Status values.
const (
	StatusActive  = "active"
	StatusExpired = "expired"
	StatusDeleted = "deleted"
)

// Errors.
var (
	ErrNotFound       = errors.New("mailbox not found")
	ErrExpired        = errors.New("mailbox expired")
	ErrExtensionLimit = errors.New("mailbox cannot be extended further")
	ErrAddressTaken   = errors.New("address already exists")
)

// Mailbox is a temporary address and its lifecycle state.
type Mailbox struct {
	ID             string
	LocalPart      string
	DomainID       string
	Domain         string
	Address        string
	Status         string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	ExtensionCount int
}

// Credential is the stored, hashed form of a mailbox access token.
type Credential struct {
	TokenHash  []byte
	KeyVersion int
	Revoked    bool
}

// Store is the persistence the mailbox module needs.
type Store interface {
	// CreateMailbox atomically inserts the mailbox and its credential and
	// records the domain assignment. Returns ErrAddressTaken on collision.
	CreateMailbox(ctx context.Context, m Mailbox, c Credential) error
	// GetMailbox returns the mailbox (in any status) and its credential.
	GetMailbox(ctx context.Context, id string) (Mailbox, Credential, error)
	// ExtendMailbox sets a new expiry if the mailbox is active, unexpired
	// at `now` and has fewer than maxExtensions extensions.
	ExtendMailbox(ctx context.Context, id string, newExpiry, now time.Time, maxExtensions int) (Mailbox, error)
	// EndMailbox moves an active mailbox to status, purging its messages and
	// revoking its credential, in one transaction.
	EndMailbox(ctx context.Context, id, status string, now time.Time) error
}

// Config controls mailbox lifetimes. The lifetime fields are the policy
// used when no PolicySource is attached.
type Config struct {
	Lifetime        time.Duration // initial lifetime and extension step
	MaxLifetime     time.Duration // hard cap measured from creation
	MaxExtensions   int
	LocalPartLength int
}

// Policy is the lifetime policy in force. Administrators can change it at
// runtime: it applies to new mailboxes and to later extensions of existing
// ones (an existing mailbox's current expiry is never shortened).
type Policy struct {
	Lifetime      time.Duration // initial lifetime and extension step
	MaxLifetime   time.Duration // hard cap measured from creation
	MaxExtensions int
}

// PolicySource supplies the current policy (the settings service).
type PolicySource interface {
	MailboxPolicy(ctx context.Context) (Policy, error)
}

// MaxExpiry is the latest time the mailbox can be extended to.
func (p Policy) MaxExpiry(m Mailbox) time.Time { return m.CreatedAt.Add(p.MaxLifetime) }

// ExtensionsRemaining reports how many more extensions are possible.
func (p Policy) ExtensionsRemaining(m Mailbox) int {
	if !m.ExpiresAt.Before(p.MaxExpiry(m)) {
		return 0
	}
	return max(0, p.MaxExtensions-m.ExtensionCount)
}

// Keyring holds the HMAC keys used to hash tokens. New credentials use the
// current version; older versions remain verifiable during key rotation.
type Keyring struct {
	current int
	keys    map[int][]byte
}

// NewKeyring returns a keyring whose current key is `key` at `version`.
func NewKeyring(version int, key []byte) (*Keyring, error) {
	if version < 1 || len(key) < 32 {
		return nil, errors.New("mailbox key must be at least 32 bytes with version >= 1")
	}
	return &Keyring{current: version, keys: map[int][]byte{version: key}}, nil
}

// AddPrevious registers an older key so existing credentials keep working.
func (k *Keyring) AddPrevious(version int, key []byte) error {
	if version < 1 || version >= k.current || len(key) < 32 {
		return errors.New("previous mailbox key must be at least 32 bytes with a version below the current one")
	}
	k.keys[version] = key
	return nil
}

func (k *Keyring) hash(version int, mailboxID, token string) ([]byte, bool) {
	key, ok := k.keys[version]
	if !ok {
		return nil, false
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(mailboxID))
	m.Write([]byte{0})
	m.Write([]byte(token))
	return m.Sum(nil), true
}

// Service implements mailbox operations.
type Service struct {
	store   Store
	domains *domain.Service
	keys    *Keyring
	cfg     Config
	policy  PolicySource
	now     func() time.Time
}

// NewService returns a mailbox service.
func NewService(store Store, domains *domain.Service, keys *Keyring, cfg Config) *Service {
	return &Service{store: store, domains: domains, keys: keys, cfg: cfg, now: time.Now}
}

// WithClock overrides the time source (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// WithPolicy reads the lifetime policy from src on every operation.
func (s *Service) WithPolicy(src PolicySource) *Service { s.policy = src; return s }

// Policy returns the lifetime policy currently in force.
func (s *Service) Policy(ctx context.Context) (Policy, error) {
	if s.policy == nil {
		return Policy{Lifetime: s.cfg.Lifetime, MaxLifetime: s.cfg.MaxLifetime, MaxExtensions: s.cfg.MaxExtensions}, nil
	}
	return s.policy.MailboxPolicy(ctx)
}

// Create generates a new mailbox on the chosen (or requested) domain and
// returns it with its plaintext access token. The token is not stored and
// cannot be recovered later.
func (s *Service) Create(ctx context.Context, requestedDomain string) (Mailbox, string, error) {
	p, err := s.Policy(ctx)
	if err != nil {
		return Mailbox{}, "", err
	}
	d, err := s.domains.Pick(ctx, requestedDomain)
	if err != nil {
		return Mailbox{}, "", err
	}
	now := s.now().Truncate(time.Millisecond)
	// With 5 bits per character a collision is astronomically unlikely, but
	// the UNIQUE constraint is authoritative; retry a few times regardless.
	for attempt := 0; attempt < 5; attempt++ {
		local := ids.LocalPart(s.cfg.LocalPartLength)
		m := Mailbox{
			ID: ids.New(), LocalPart: local, DomainID: d.ID, Domain: d.Name,
			Address: local + "@" + d.Name, Status: StatusActive,
			CreatedAt: now, ExpiresAt: now.Add(p.Lifetime),
		}
		token := ids.Token()
		h, _ := s.keys.hash(s.keys.current, m.ID, token)
		err := s.store.CreateMailbox(ctx, m, Credential{TokenHash: h, KeyVersion: s.keys.current})
		if errors.Is(err, ErrAddressTaken) {
			continue
		}
		if err != nil {
			return Mailbox{}, "", err
		}
		return m, token, nil
	}
	return Mailbox{}, "", fmt.Errorf("could not allocate a unique address: %w", ErrAddressTaken)
}

// Authorize verifies token for mailbox id and returns the active mailbox.
func (s *Service) Authorize(ctx context.Context, id, token string) (Mailbox, error) {
	if !ids.Valid(id) || !ids.ValidToken(token) {
		return Mailbox{}, ErrNotFound
	}
	m, c, err := s.store.GetMailbox(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Mailbox{}, ErrNotFound
	}
	if err != nil {
		return Mailbox{}, err
	}
	want, ok := s.keys.hash(c.KeyVersion, m.ID, token)
	if !ok || subtle.ConstantTimeCompare(want, c.TokenHash) != 1 {
		return Mailbox{}, ErrNotFound
	}
	switch {
	case m.Status == StatusDeleted:
		return Mailbox{}, ErrNotFound
	case m.Status == StatusExpired || !s.now().Before(m.ExpiresAt):
		return Mailbox{}, ErrExpired
	case c.Revoked:
		return Mailbox{}, ErrNotFound
	}
	return m, nil
}

// Extend lengthens an authorized mailbox's lifetime by one Lifetime step,
// capped at MaxLifetime from creation.
func (s *Service) Extend(ctx context.Context, m Mailbox) (Mailbox, error) {
	p, err := s.Policy(ctx)
	if err != nil {
		return Mailbox{}, err
	}
	if p.ExtensionsRemaining(m) == 0 {
		return Mailbox{}, ErrExtensionLimit
	}
	now := s.now().Truncate(time.Millisecond)
	next := m.ExpiresAt.Add(p.Lifetime)
	if limit := p.MaxExpiry(m); next.After(limit) {
		next = limit
	}
	out, err := s.store.ExtendMailbox(ctx, m.ID, next, now, p.MaxExtensions)
	if errors.Is(err, ErrNotFound) {
		// Lost a race with expiry/deletion or another extension.
		return Mailbox{}, ErrExtensionLimit
	}
	return out, err
}

// Delete ends an authorized mailbox immediately, purging its messages and
// invalidating its credential.
func (s *Service) Delete(ctx context.Context, m Mailbox) error {
	return s.store.EndMailbox(ctx, m.ID, StatusDeleted, s.now())
}
