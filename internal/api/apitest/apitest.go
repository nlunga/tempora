// Package apitest provides test fixtures for the core backend: a migrated
// temporary database, a controllable clock and helpers for seeding data.
// It is imported only by tests.
package apitest

import (
	"context"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/api/settings"
	"github.com/nlunga/tempora/internal/api/store/sqlite"
	"github.com/nlunga/tempora/internal/platform/ids"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

// Clock is a manually advanced, concurrency-safe time source.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a clock set to a fixed instant.
func NewClock() *Clock { return &Clock{t: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)} }

// Now returns the current fake time.
func (c *Clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

// Advance moves the clock forward.
func (c *Clock) Advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// Env bundles a store and services wired like production.
type Env struct {
	DB        *sqlitedb.DB
	Store     *sqlite.Store
	Domains   *domain.Service
	Settings  *settings.Service
	Mailboxes *mailbox.Service
	Clock     *Clock
}

// DefaultMailboxConfig mirrors production defaults.
var DefaultMailboxConfig = mailbox.Config{
	Lifetime: 2 * time.Hour, MaxLifetime: 24 * time.Hour, MaxExtensions: 3, LocalPartLength: 12,
}

// New creates a migrated database with the given domains bootstrapped.
func New(t testing.TB, domains ...string) *Env {
	t.Helper()
	ctx := context.Background()
	db, err := sqlitedb.Open(ctx, filepath.Join(t.TempDir(), "core.db"), sqlitedb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, sqlite.Migrations()); err != nil {
		t.Fatal(err)
	}
	store := sqlite.New(db)
	settingsSvc := settings.New(store, audit.New(store), store, domain.Settings{
		UserSelection: true, Strategy: domain.StrategyLeastRecentlyUsed,
	})
	clock := NewClock()
	ds := domain.NewService(store, settingsSvc, rand.IntN).WithClock(clock.Now)
	if len(domains) == 0 {
		domains = []string{"alpha.test", "beta.test"}
	}
	if _, err := ds.Bootstrap(ctx, domains); err != nil {
		t.Fatal(err)
	}
	keys, err := mailbox.NewKeyring(1, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	ms := mailbox.NewService(store, ds, keys, DefaultMailboxConfig).WithPolicy(settingsSvc).WithClock(clock.Now)
	return &Env{DB: db, Store: store, Domains: ds, Settings: settingsSvc, Mailboxes: ms, Clock: clock}
}

// Exec runs raw SQL against the writer (for arranging edge cases).
func (e *Env) Exec(t testing.TB, query string, args ...any) {
	t.Helper()
	if _, err := e.DB.W.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// CreateMailbox creates a mailbox and returns it with its token.
func (e *Env) CreateMailbox(t testing.TB) (mailbox.Mailbox, string) {
	t.Helper()
	m, tok, err := e.Mailboxes.Create(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return m, tok
}

// AddMessage stores a message in the mailbox at the clock's current time.
func (e *Env) AddMessage(t testing.TB, mailboxID, subject string) string {
	t.Helper()
	id, err := e.insertMessage(mailboxID, subject)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TryAddMessage is AddMessage returning the error instead of failing.
func (e *Env) TryAddMessage(mailboxID, subject string) error {
	_, err := e.insertMessage(mailboxID, subject)
	return err
}

func (e *Env) insertMessage(mailboxID, subject string) (string, error) {
	now := e.Clock.Now()
	text := "Body of " + subject
	id, _, err := e.Store.InsertMessage(context.Background(), message.New{
		ID: ids.NewTimeOrdered(now), MailboxID: mailboxID, IngestKey: ids.New(),
		FromAddress: "sender@example.org", FromName: "Sender", ToAddress: "to@alpha.test",
		Subject: subject, Snippet: text, TextBody: &text, ReceivedAt: now, SizeBytes: int64(len(text)),
	})
	return id, err
}
