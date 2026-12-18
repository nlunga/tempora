package mailbox_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/platform/ids"
)

var ctx = context.Background()

func TestCreateProducesUnpredictableAddressesAndSecretTokens(t *testing.T) {
	env := apitest.New(t)
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		m, tok := env.CreateMailbox(t)
		if !ids.Valid(m.ID) || !ids.ValidToken(tok) {
			t.Fatalf("bad id/token %q %q", m.ID, tok)
		}
		if len(m.LocalPart) != 12 || m.Address != m.LocalPart+"@"+m.Domain {
			t.Fatalf("bad address %+v", m)
		}
		if seen[m.Address] || seen[m.ID] {
			t.Fatal("duplicate address or id")
		}
		seen[m.Address], seen[m.ID] = true, true
		if strings.Contains(tok, m.ID) || strings.Contains(tok, m.LocalPart) {
			t.Fatal("token derived from public identifiers")
		}
		if got := m.ExpiresAt.Sub(m.CreatedAt); got != 2*time.Hour {
			t.Fatalf("lifetime = %s", got)
		}
	}
	// The plaintext token must not be stored anywhere.
	m, tok := env.CreateMailbox(t)
	var n int
	if err := env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM mailbox_credentials
		WHERE CAST(token_hash AS TEXT) LIKE '%' || ? || '%'`, tok).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("plaintext token found in credentials table")
	}
	_ = m
}

func TestCreateRotatesAcrossDomains(t *testing.T) {
	env := apitest.New(t, "alpha.test", "beta.test", "gamma.test")
	counts := map[string]int{}
	for i := 0; i < 9; i++ {
		env.Clock.Advance(time.Millisecond)
		m, _ := env.CreateMailbox(t)
		counts[m.Domain]++
	}
	for _, d := range []string{"alpha.test", "beta.test", "gamma.test"} {
		if counts[d] != 3 {
			t.Fatalf("uneven rotation %v", counts)
		}
	}
}

func TestAuthorize(t *testing.T) {
	env := apitest.New(t)
	a, tokA := env.CreateMailbox(t)
	b, tokB := env.CreateMailbox(t)

	if got, err := env.Mailboxes.Authorize(ctx, a.ID, tokA); err != nil || got.ID != a.ID {
		t.Fatalf("valid credential rejected: %v", err)
	}
	notFound := []struct{ name, id, tok string }{
		{"other mailbox's token", a.ID, tokB},
		{"token for B used on A swapped", b.ID, tokA},
		{"empty token", a.ID, ""},
		{"malformed token", a.ID, "not-a-token"},
		{"altered last char", a.ID, alter(tokA)},
		{"unknown mailbox", ids.New(), tokA},
		{"malformed id", "../" + a.ID, tokA},
		{"sql-ish id", "' OR 1=1 --", tokA},
	}
	for _, tc := range notFound {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := env.Mailboxes.Authorize(ctx, tc.id, tc.tok); !errors.Is(err, mailbox.ErrNotFound) {
				t.Fatalf("err = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestExpiryDeniesAccessImmediately(t *testing.T) {
	env := apitest.New(t)
	m, tok := env.CreateMailbox(t)
	env.Clock.Advance(2*time.Hour - time.Millisecond)
	if _, err := env.Mailboxes.Authorize(ctx, m.ID, tok); err != nil {
		t.Fatalf("should still be valid: %v", err)
	}
	env.Clock.Advance(time.Millisecond)
	if _, err := env.Mailboxes.Authorize(ctx, m.ID, tok); !errors.Is(err, mailbox.ErrExpired) {
		t.Fatalf("err = %v, want ErrExpired (no sweep has run)", err)
	}
	// Someone without the token still learns nothing.
	if _, err := env.Mailboxes.Authorize(ctx, m.ID, ids.Token()); !errors.Is(err, mailbox.ErrNotFound) {
		t.Fatalf("wrong token on expired mailbox: %v", err)
	}
}

func TestDeleteInvalidatesCredential(t *testing.T) {
	env := apitest.New(t)
	m, tok := env.CreateMailbox(t)
	env.AddMessage(t, m.ID, "hello")
	if err := env.Mailboxes.Delete(ctx, m); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Mailboxes.Authorize(ctx, m.ID, tok); !errors.Is(err, mailbox.ErrNotFound) {
		t.Fatalf("deleted mailbox still accessible: %v", err)
	}
	var msgs int
	_ = env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM email_messages WHERE address_id = ?`, m.ID).Scan(&msgs)
	if msgs != 0 {
		t.Fatalf("%d messages survived deletion", msgs)
	}
	if err := env.Mailboxes.Delete(ctx, m); !errors.Is(err, mailbox.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestExtensionLimits(t *testing.T) {
	env := apitest.New(t)
	m, _ := env.CreateMailbox(t)
	created := m.CreatedAt
	for i := 1; i <= 3; i++ {
		var err error
		m, err = env.Mailboxes.Extend(ctx, m)
		if err != nil {
			t.Fatalf("extension %d: %v", i, err)
		}
		if want := created.Add(time.Duration(i+1) * 2 * time.Hour); !m.ExpiresAt.Equal(want) {
			t.Fatalf("expiry after %d = %s, want %s", i, m.ExpiresAt, want)
		}
	}
	if p, _ := env.Mailboxes.Policy(context.Background()); p.ExtensionsRemaining(m) != 0 {
		t.Fatal("expected no extensions remaining")
	}
	if _, err := env.Mailboxes.Extend(ctx, m); !errors.Is(err, mailbox.ErrExtensionLimit) {
		t.Fatalf("4th extension: %v", err)
	}
}

func TestExtensionCappedByMaxLifetime(t *testing.T) {
	env := apitest.New(t)
	env.Mailboxes = mailbox.NewService(env.Store, env.Domains, mustKeys(t), mailbox.Config{
		Lifetime: 2 * time.Hour, MaxLifetime: 3 * time.Hour, MaxExtensions: 10, LocalPartLength: 12,
	}).WithClock(env.Clock.Now)
	m, _ := env.CreateMailbox(t)
	m, err := env.Mailboxes.Extend(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if !m.ExpiresAt.Equal(m.CreatedAt.Add(3 * time.Hour)) {
		t.Fatalf("expiry %s not capped", m.ExpiresAt)
	}
	if _, err := env.Mailboxes.Extend(ctx, m); !errors.Is(err, mailbox.ErrExtensionLimit) {
		t.Fatalf("extension beyond cap: %v", err)
	}
}

func TestConcurrentExtensionsNeverExceedLimit(t *testing.T) {
	env := apitest.New(t)
	m, _ := env.CreateMailbox(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := env.Mailboxes.Extend(ctx, m); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var count int
	_ = env.DB.R.QueryRowContext(ctx, `SELECT extension_count FROM temporary_addresses WHERE id = ?`, m.ID).Scan(&count)
	// Every goroutine used the same stale snapshot, so the conditional
	// UPDATE lets exactly one succeed.
	if ok != 1 || count != 1 {
		t.Fatalf("successful=%d stored=%d, want 1/1", ok, count)
	}
}

func TestKeyRotationKeepsOldCredentialsValid(t *testing.T) {
	env := apitest.New(t)
	m, tok := env.CreateMailbox(t) // hashed with version 1

	newKeys, err := mailbox.NewKeyring(2, []byte(strings.Repeat("n", 32)))
	if err != nil {
		t.Fatal(err)
	}
	rotated := mailbox.NewService(env.Store, env.Domains, newKeys, apitest.DefaultMailboxConfig).WithClock(env.Clock.Now)
	if _, err := rotated.Authorize(ctx, m.ID, tok); !errors.Is(err, mailbox.ErrNotFound) {
		t.Fatalf("old key missing: want ErrNotFound, got %v", err)
	}
	if err := newKeys.AddPrevious(1, []byte(strings.Repeat("k", 32))); err != nil {
		t.Fatal(err)
	}
	if _, err := rotated.Authorize(ctx, m.ID, tok); err != nil {
		t.Fatalf("credential from previous key rejected: %v", err)
	}
	m2, tok2, err := rotated.Create(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var v int
	_ = env.DB.R.QueryRowContext(ctx, `SELECT key_version FROM mailbox_credentials WHERE address_id = ?`, m2.ID).Scan(&v)
	if v != 2 {
		t.Fatalf("new credential key_version = %d, want 2", v)
	}
	if _, err := rotated.Authorize(ctx, m2.ID, tok2); err != nil {
		t.Fatal(err)
	}
}

func TestKeyringValidation(t *testing.T) {
	if _, err := mailbox.NewKeyring(1, []byte("short")); err == nil {
		t.Error("short key accepted")
	}
	if _, err := mailbox.NewKeyring(0, []byte(strings.Repeat("k", 32))); err == nil {
		t.Error("version 0 accepted")
	}
	k := mustKeys(t)
	if err := k.AddPrevious(1, []byte(strings.Repeat("p", 32))); err == nil {
		t.Error("previous version >= current accepted")
	}
}

// alter changes the final character of a token to a different valid one.
func alter(tok string) string {
	if tok[42] == 'A' {
		return tok[:42] + "B"
	}
	return tok[:42] + "A"
}

func mustKeys(t *testing.T) *mailbox.Keyring {
	t.Helper()
	k, err := mailbox.NewKeyring(1, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return k
}
