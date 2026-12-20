// Package admin manages administrator accounts and sessions: argon2id
// passwords, optional TOTP multi-factor authentication, account lockout,
// and server-side sessions with idle and absolute timeouts.
package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/platform/ids"
)

// Roles.
const (
	RoleAdmin  = "admin"  // full access
	RoleViewer = "viewer" // read-only
)

// Errors.
var (
	// ErrInvalidCredentials covers unknown users, wrong passwords and wrong
	// codes alike, so responses do not reveal which part failed.
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrMFARequired means the password was right and a TOTP code is needed.
	ErrMFARequired = errors.New("mfa code required")
	// ErrLocked means too many recent failures.
	ErrLocked = errors.New("account temporarily locked")
	// ErrNoSession means the session is missing, expired or revoked.
	ErrNoSession = errors.New("no valid session")
	ErrNotFound  = errors.New("admin user not found")
	ErrExists    = errors.New("admin user already exists")
	ErrNoMFAKey  = errors.New("TEMPORA_ADMIN_KEY is required to manage MFA")
)

// User is an administrator account (secrets excluded).
type User struct {
	ID          string
	Username    string
	Role        string
	MFAEnabled  bool
	LockedUntil *time.Time
	LastLoginAt *time.Time
	CreatedAt   time.Time
}

// StoredUser is a user with authentication secrets (store only).
type StoredUser struct {
	User
	PasswordHash   string
	TOTPSecret     []byte // sealed
	FailedAttempts int
}

// Session is an authenticated admin session.
type Session struct {
	ID        string // SHA-256 of the token
	UserID    string
	CreatedAt time.Time
	LastSeen  time.Time
	ExpiresAt time.Time
}

// Store persists accounts and sessions.
type Store interface {
	CreateAdminUser(ctx context.Context, u StoredUser) error
	AdminUserByName(ctx context.Context, username string) (StoredUser, error)
	AdminUserByID(ctx context.Context, id string) (StoredUser, error)
	ListAdminUsers(ctx context.Context) ([]User, error)
	UpdateAdminPassword(ctx context.Context, id, hash string, at time.Time) error
	// UpdateAdminTOTP sets or clears the sealed secret and forgets the last
	// accepted time step (codes from an old secret are invalid anyway).
	UpdateAdminTOTP(ctx context.Context, id string, sealed []byte, at time.Time) error
	// ConsumeAdminTOTPStep records step as the last accepted TOTP time step
	// and reports true, or reports false if that step or a later one was
	// already accepted. It must decide and record in one atomic operation.
	ConsumeAdminTOTPStep(ctx context.Context, id string, step uint64) (bool, error)
	UpdateAdminRole(ctx context.Context, id, role string, at time.Time) error
	// RecordAdminLoginFailure counts a failed login and, in the same atomic
	// update, locks the account until lockUntil once the count reaches
	// maxFailures (parallel attempts cannot all see a stale count).
	RecordAdminLoginFailure(ctx context.Context, id string, maxFailures int, lockUntil, at time.Time) (failures int, err error)
	RecordAdminLoginSuccess(ctx context.Context, id string, at time.Time) error
	DeleteAdminUser(ctx context.Context, id string) error

	CreateAdminSession(ctx context.Context, s Session) error
	AdminSession(ctx context.Context, id string) (Session, error)
	TouchAdminSession(ctx context.Context, id string, lastSeen, expires time.Time) error
	DeleteAdminSession(ctx context.Context, id string) error
	DeleteAdminSessionsForUser(ctx context.Context, userID string) (int, error)
	DeleteExpiredAdminSessions(ctx context.Context, now time.Time) (int, error)
}

// Auditor records privileged changes.
type Auditor interface {
	Record(ctx context.Context, actor, action, target string, details map[string]any) error
}

// Config holds session and lockout policy.
type Config struct {
	IdleTimeout     time.Duration // session ends after this much inactivity
	AbsoluteTimeout time.Duration // and never lasts longer than this
	MaxFailures     int           // failed logins before lockout
	LockoutDuration time.Duration
}

// DefaultConfig is the default policy.
var DefaultConfig = Config{IdleTimeout: 30 * time.Minute, AbsoluteTimeout: 12 * time.Hour, MaxFailures: 5, LockoutDuration: 15 * time.Minute}

// Service implements account and session operations.
type Service struct {
	store  Store
	audit  Auditor
	cfg    Config
	sealer *sealer // nil when TEMPORA_ADMIN_KEY is not configured
	hasher *hasher
	now    func() time.Time
}

// New returns a service. key (TEMPORA_ADMIN_KEY) seals TOTP secrets; it
// may be empty, in which case MFA cannot be enabled or verified.
func New(store Store, audit Auditor, cfg Config, key string) (*Service, error) {
	s := &Service{store: store, audit: audit, cfg: cfg, hasher: newHasher(), now: time.Now}
	if key != "" {
		sl, err := newSealer(key)
		if err != nil {
			return nil, err
		}
		s.sealer = sl
	}
	return s, nil
}

// WithClock overrides the time source (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)

// NormalizeUsername validates and lower-cases a username.
func NormalizeUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if !usernameRE.MatchString(u) {
		return "", errors.New("username must be 3-64 characters: letters, digits, '.', '_' or '-'")
	}
	return u, nil
}

// ValidatePassword enforces the password policy (length only, per NIST
// SP 800-63B: no composition rules, long passphrases welcome).
func ValidatePassword(p string) error {
	switch n := len([]rune(p)); {
	case n < 12:
		return errors.New("password must be at least 12 characters")
	case len(p) > 256:
		return errors.New("password must be at most 256 bytes")
	}
	return nil
}

func validRole(r string) bool { return r == RoleAdmin || r == RoleViewer }

// ---- account management (CLI) -------------------------------------------

// CreateUser adds an account.
func (s *Service) CreateUser(ctx context.Context, actor, username, password, role string) (User, error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if !validRole(role) {
		return User{}, fmt.Errorf("role must be %q or %q", RoleAdmin, RoleViewer)
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return User{}, err
	}
	now := s.now()
	u := StoredUser{User: User{ID: ids.NewTimeOrdered(now), Username: name, Role: role, CreatedAt: now}, PasswordHash: hash}
	if err := s.store.CreateAdminUser(ctx, u); err != nil {
		return User{}, err
	}
	return u.User, s.audit.Record(ctx, actor, "admin_user.create", name, map[string]any{"role": role})
}

// SetPassword changes a password and ends the user's sessions.
func (s *Service) SetPassword(ctx context.Context, actor, username, password string) error {
	u, err := s.user(ctx, username)
	if err != nil {
		return err
	}
	if err := ValidatePassword(password); err != nil {
		return err
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return err
	}
	if err := s.store.UpdateAdminPassword(ctx, u.ID, hash, s.now()); err != nil {
		return err
	}
	if _, err := s.store.DeleteAdminSessionsForUser(ctx, u.ID); err != nil {
		return err
	}
	return s.audit.Record(ctx, actor, "admin_user.password", u.Username, nil)
}

// SetRole changes a user's role.
func (s *Service) SetRole(ctx context.Context, actor, username, role string) error {
	if !validRole(role) {
		return fmt.Errorf("role must be %q or %q", RoleAdmin, RoleViewer)
	}
	u, err := s.user(ctx, username)
	if err != nil {
		return err
	}
	if err := s.store.UpdateAdminRole(ctx, u.ID, role, s.now()); err != nil {
		return err
	}
	return s.audit.Record(ctx, actor, "admin_user.role", u.Username, map[string]any{"role": role})
}

// EnableMFA generates a TOTP secret for the user and returns it with an
// otpauth:// URI for authenticator apps. Existing sessions are ended.
func (s *Service) EnableMFA(ctx context.Context, actor, username, issuer string) (secret, uri string, err error) {
	if s.sealer == nil {
		return "", "", ErrNoMFAKey
	}
	u, err := s.user(ctx, username)
	if err != nil {
		return "", "", err
	}
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	sealed, err := s.sealer.seal(raw, []byte(u.ID))
	if err != nil {
		return "", "", err
	}
	if err := s.store.UpdateAdminTOTP(ctx, u.ID, sealed, s.now()); err != nil {
		return "", "", err
	}
	if _, err := s.store.DeleteAdminSessionsForUser(ctx, u.ID); err != nil {
		return "", "", err
	}
	secret = totpEncode(raw)
	return secret, totpURI(issuer, u.Username, secret), s.audit.Record(ctx, actor, "admin_user.mfa_enable", u.Username, nil)
}

// DisableMFA removes the user's TOTP secret.
func (s *Service) DisableMFA(ctx context.Context, actor, username string) error {
	u, err := s.user(ctx, username)
	if err != nil {
		return err
	}
	if err := s.store.UpdateAdminTOTP(ctx, u.ID, nil, s.now()); err != nil {
		return err
	}
	return s.audit.Record(ctx, actor, "admin_user.mfa_disable", u.Username, nil)
}

// DeleteUser removes an account and its sessions.
func (s *Service) DeleteUser(ctx context.Context, actor, username string) error {
	u, err := s.user(ctx, username)
	if err != nil {
		return err
	}
	if err := s.store.DeleteAdminUser(ctx, u.ID); err != nil {
		return err
	}
	return s.audit.Record(ctx, actor, "admin_user.delete", u.Username, nil)
}

// RevokeSessions ends all sessions of a user.
func (s *Service) RevokeSessions(ctx context.Context, actor, username string) (int, error) {
	u, err := s.user(ctx, username)
	if err != nil {
		return 0, err
	}
	n, err := s.store.DeleteAdminSessionsForUser(ctx, u.ID)
	if err != nil {
		return 0, err
	}
	return n, s.audit.Record(ctx, actor, "admin_user.revoke_sessions", u.Username, map[string]any{"sessions": n})
}

// Unlock clears a lockout.
func (s *Service) Unlock(ctx context.Context, actor, username string) error {
	u, err := s.user(ctx, username)
	if err != nil {
		return err
	}
	if err := s.store.RecordAdminLoginSuccess(ctx, u.ID, s.now()); err != nil {
		return err
	}
	return s.audit.Record(ctx, actor, "admin_user.unlock", u.Username, nil)
}

// ListUsers returns all accounts.
func (s *Service) ListUsers(ctx context.Context) ([]User, error) { return s.store.ListAdminUsers(ctx) }

func (s *Service) user(ctx context.Context, username string) (StoredUser, error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return StoredUser{}, ErrNotFound
	}
	return s.store.AdminUserByName(ctx, name)
}

// ---- login and sessions ---------------------------------------------------

// Login verifies credentials and starts a session, returning its token.
// code is the TOTP code (required when MFA is enabled).
func (s *Service) Login(ctx context.Context, username, password, code string) (string, User, error) {
	now := s.now()
	name, nameErr := NormalizeUsername(username)
	u, err := s.store.AdminUserByName(ctx, name)
	if nameErr != nil || errors.Is(err, ErrNotFound) {
		// Spend the same work as a real check so timing does not reveal
		// whether the account exists.
		s.hasher.verifyDummy(ctx, password)
		return "", User{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", User{}, err
	}
	if u.LockedUntil != nil && now.Before(*u.LockedUntil) {
		// Same work as a real check: timing must not single out accounts
		// that exist (and are locked).
		s.hasher.verifyDummy(ctx, password)
		return "", User{}, ErrLocked
	}
	ok, err := s.hasher.verify(ctx, u.PasswordHash, password)
	if err != nil {
		return "", User{}, err
	}
	if !ok {
		return "", User{}, s.fail(ctx, u, now)
	}
	if u.TOTPSecret != nil {
		if strings.TrimSpace(code) == "" {
			return "", User{}, ErrMFARequired
		}
		if s.sealer == nil {
			return "", User{}, ErrNoMFAKey
		}
		secret, err := s.sealer.open(u.TOTPSecret, []byte(u.ID))
		if err != nil {
			return "", User{}, fmt.Errorf("open totp secret: %w", err)
		}
		step, ok := totpVerify(secret, code, now)
		if !ok {
			return "", User{}, s.fail(ctx, u, now)
		}
		// Each code works once: the matched step must be later than the
		// last one accepted (stored, so this holds across restarts).
		fresh, err := s.store.ConsumeAdminTOTPStep(ctx, u.ID, step)
		if err != nil {
			return "", User{}, err
		}
		if !fresh {
			return "", User{}, s.fail(ctx, u, now)
		}
	}
	if err := s.store.RecordAdminLoginSuccess(ctx, u.ID, now); err != nil {
		return "", User{}, err
	}
	token, sess, err := s.newSession(u.ID, now)
	if err != nil {
		return "", User{}, err
	}
	if err := s.store.CreateAdminSession(ctx, sess); err != nil {
		return "", User{}, err
	}
	_, _ = s.store.DeleteExpiredAdminSessions(ctx, now)
	u.LastLoginAt = &now
	return token, u.User, s.audit.Record(ctx, u.Username, "admin.login", "", map[string]any{"mfa": u.TOTPSecret != nil})
}

func (s *Service) fail(ctx context.Context, u StoredUser, now time.Time) error {
	lock := now.Add(s.cfg.LockoutDuration)
	failures, err := s.store.RecordAdminLoginFailure(ctx, u.ID, s.cfg.MaxFailures, lock, now)
	if err != nil {
		return err
	}
	details := map[string]any{}
	if failures >= s.cfg.MaxFailures {
		details["locked_until"] = lock.UTC().Format(time.RFC3339)
	}
	if err := s.audit.Record(ctx, u.Username, "admin.login_failed", "", details); err != nil {
		return err
	}
	return ErrInvalidCredentials
}

func (s *Service) newSession(userID string, now time.Time) (string, Session, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", Session{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, Session{
		ID: sessionID(token), UserID: userID, CreatedAt: now, LastSeen: now,
		ExpiresAt: s.expiry(now, now),
	}, nil
}

func (s *Service) expiry(created, lastSeen time.Time) time.Time {
	idle := lastSeen.Add(s.cfg.IdleTimeout)
	if abs := created.Add(s.cfg.AbsoluteTimeout); abs.Before(idle) {
		return abs
	}
	return idle
}

func sessionID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Authenticate resolves a session token to its user, extending the idle
// timeout (up to the absolute limit).
func (s *Service) Authenticate(ctx context.Context, token string) (User, error) {
	if len(token) != 43 {
		return User{}, ErrNoSession
	}
	now := s.now()
	id := sessionID(token)
	sess, err := s.store.AdminSession(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	if !now.Before(sess.ExpiresAt) {
		_ = s.store.DeleteAdminSession(ctx, id)
		return User{}, ErrNoSession
	}
	u, err := s.store.AdminUserByID(ctx, sess.UserID)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	// Write at most once a minute to keep reads cheap.
	if now.Sub(sess.LastSeen) >= time.Minute {
		if err := s.store.TouchAdminSession(ctx, id, now, s.expiry(sess.CreatedAt, now)); err != nil {
			return User{}, err
		}
	}
	return u.User, nil
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, token string, actor string) error {
	if len(token) != 43 {
		return nil
	}
	if err := s.store.DeleteAdminSession(ctx, sessionID(token)); err != nil {
		return err
	}
	return s.audit.Record(ctx, actor, "admin.logout", "", nil)
}
