package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"
	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/platform/ids"
)

var ctx = context.Background()

func TestInsertMessageIdempotentUnderConcurrency(t *testing.T) {
	env := apitest.New(t)
	m, _ := env.CreateMailbox(t)
	text := "hi"
	base := message.New{MailboxID: m.ID, IngestKey: "queue-123:rcpt:sha", ToAddress: m.Address,
		TextBody: &text, ReceivedAt: env.Clock.Now(), SizeBytes: 2}

	var wg sync.WaitGroup
	results := make(chan string, 10)
	dups := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := base
			n.ID = ids.NewTimeOrdered(env.Clock.Now())
			id, dup, err := env.Store.InsertMessage(ctx, n)
			if err != nil {
				t.Error(err)
				return
			}
			results <- id
			dups <- dup
		}()
	}
	wg.Wait()
	close(results)
	close(dups)
	first := ""
	for id := range results {
		if first == "" {
			first = id
		} else if id != first {
			t.Fatalf("duplicate deliveries produced different ids %s vs %s", first, id)
		}
	}
	nonDup := 0
	for d := range dups {
		if !d {
			nonDup++
		}
	}
	var count int
	_ = env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM email_messages`).Scan(&count)
	if count != 1 || nonDup != 1 {
		t.Fatalf("rows=%d firstInserts=%d, want 1/1", count, nonDup)
	}
}

func TestInsertMessageRejectsInactiveMailboxes(t *testing.T) {
	env := apitest.New(t)
	expired, _ := env.CreateMailbox(t)
	deleted, _ := env.CreateMailbox(t)
	if err := env.Mailboxes.Delete(ctx, deleted); err != nil {
		t.Fatal(err)
	}
	insert := func(mailboxID string, at time.Time) error {
		_, _, err := env.Store.InsertMessage(ctx, message.New{ID: ids.NewTimeOrdered(at), MailboxID: mailboxID,
			IngestKey: ids.New(), ToAddress: "x@alpha.test", ReceivedAt: at})
		return err
	}
	if err := insert(expired.ID, expired.ExpiresAt); !errors.Is(err, message.ErrMailboxInactive) {
		t.Fatalf("insert at expiry: %v", err)
	}
	if err := insert(deleted.ID, env.Clock.Now()); !errors.Is(err, message.ErrMailboxInactive) {
		t.Fatalf("insert into deleted: %v", err)
	}
	if err := insert(ids.New(), env.Clock.Now()); !errors.Is(err, message.ErrMailboxInactive) {
		t.Fatalf("insert into unknown: %v", err)
	}
}

func TestListMessagesPaginationSortAndSearch(t *testing.T) {
	env := apitest.New(t)
	m, _ := env.CreateMailbox(t)
	other, _ := env.CreateMailbox(t)
	var created []string
	for i := 0; i < 7; i++ {
		env.Clock.Advance(time.Second)
		created = append(created, env.AddMessage(t, m.ID, fmt.Sprintf("Subject %d", i)))
	}
	env.Clock.Advance(time.Second)
	env.AddMessage(t, m.ID, "100% off_sale")
	env.AddMessage(t, other.ID, "Subject in other mailbox")

	var got []string
	cursor := ""
	for {
		p, err := env.Store.ListMessages(ctx, message.ListQuery{MailboxID: m.ID, Limit: 3, Cursor: cursor, Sort: message.SortOldest})
		if err != nil {
			t.Fatal(err)
		}
		if p.Total != 8 || p.Unread != 8 {
			t.Fatalf("total=%d unread=%d", p.Total, p.Unread)
		}
		for _, s := range p.Messages {
			got = append(got, s.ID)
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if len(got) != 8 {
		t.Fatalf("paged %d messages, want 8", len(got))
	}
	for i, id := range created {
		if got[i] != id {
			t.Fatalf("oldest-first order wrong at %d", i)
		}
	}
	newest, _ := env.Store.ListMessages(ctx, message.ListQuery{MailboxID: m.ID, Limit: 1, Sort: message.SortNewest})
	if newest.Messages[0].Subject != "100% off_sale" {
		t.Fatalf("newest = %q", newest.Messages[0].Subject)
	}

	search := func(q string) int {
		p, err := env.Store.ListMessages(ctx, message.ListQuery{MailboxID: m.ID, Limit: 50, Search: q})
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Messages)
	}
	if n := search("subject 3"); n != 1 {
		t.Errorf("case-insensitive search found %d", n)
	}
	if n := search("%"); n != 1 {
		t.Errorf("'%%' must match literally, found %d", n)
	}
	if n := search("_"); n != 1 {
		t.Errorf("'_' must match literally, found %d", n)
	}
	if n := search("other mailbox"); n != 0 {
		t.Errorf("search leaked across mailboxes: %d", n)
	}
	if n := search("' OR '1'='1"); n != 0 {
		t.Errorf("injection-shaped search matched %d", n)
	}
	if _, err := env.Store.ListMessages(ctx, message.ListQuery{MailboxID: m.ID, Limit: 5, Cursor: "!!garbage"}); !errors.Is(err, message.ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestMessageOperationsAreScopedToMailbox(t *testing.T) {
	env := apitest.New(t)
	a, _ := env.CreateMailbox(t)
	b, _ := env.CreateMailbox(t)
	msgA := env.AddMessage(t, a.ID, "for A")
	msgB := env.AddMessage(t, b.ID, "for B")

	if _, err := env.Store.GetMessage(ctx, b.ID, msgA); !errors.Is(err, message.ErrNotFound) {
		t.Fatalf("read across mailboxes: %v", err)
	}
	if n, _ := env.Store.DeleteMessages(ctx, b.ID, []string{msgA, msgB}); n != 1 {
		t.Fatalf("bulk delete via B removed %d (must only remove B's)", n)
	}
	if _, err := env.Store.GetMessage(ctx, a.ID, msgA); err != nil {
		t.Fatalf("A's message was deleted through B: %v", err)
	}
	if err := env.Store.MarkRead(ctx, b.ID, msgA); err != nil {
		t.Fatal(err)
	}
	got, _ := env.Store.GetMessage(ctx, a.ID, msgA)
	if got.IsRead {
		t.Fatal("MarkRead through another mailbox changed the message")
	}
	owner, err := env.Store.MessageMailbox(ctx, msgA)
	if err != nil || owner != a.ID {
		t.Fatalf("owner = %q, %v", owner, err)
	}
	if n, _ := env.Store.ClearMailbox(ctx, a.ID); n != 1 {
		t.Fatalf("clear removed %d", n)
	}
}

func TestCreateMailboxUniqueAddress(t *testing.T) {
	env := apitest.New(t)
	m, _ := env.CreateMailbox(t)
	dup := m
	dup.ID = ids.New()
	err := env.Store.CreateMailbox(ctx, dup, mailbox.Credential{TokenHash: make([]byte, 32), KeyVersion: 1})
	if !errors.Is(err, mailbox.ErrAddressTaken) {
		t.Fatalf("duplicate address: %v", err)
	}
}

func TestExpireAndPurgeAreIdempotent(t *testing.T) {
	env := apitest.New(t)
	m1, _ := env.CreateMailbox(t)
	m2, _ := env.CreateMailbox(t)
	env.AddMessage(t, m1.ID, "x")
	env.Clock.Advance(time.Hour)
	live, _ := env.CreateMailbox(t)

	now := m1.ExpiresAt
	n, err := env.Store.ExpireMailboxes(ctx, now, 1)
	if err != nil || n != 1 {
		t.Fatalf("first batch expired %d, %v", n, err)
	}
	n, _ = env.Store.ExpireMailboxes(ctx, now, 10)
	if n != 1 {
		t.Fatalf("second batch expired %d", n)
	}
	n, _ = env.Store.ExpireMailboxes(ctx, now, 10)
	if n != 0 {
		t.Fatalf("re-run expired %d (must be idempotent)", n)
	}
	var status string
	var msgs, revoked int
	_ = env.DB.R.QueryRowContext(ctx, `SELECT status FROM temporary_addresses WHERE id = ?`, m1.ID).Scan(&status)
	_ = env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM email_messages`).Scan(&msgs)
	_ = env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM mailbox_credentials WHERE revoked_at IS NOT NULL`).Scan(&revoked)
	if status != "expired" || msgs != 0 || revoked != 2 {
		t.Fatalf("status=%s msgs=%d revoked=%d", status, msgs, revoked)
	}

	// Tombstones are retained until the cutoff, then purged (with credentials).
	if n, _ := env.Store.PurgeTombstones(ctx, now, 10); n != 0 {
		t.Fatalf("purged %d before retention elapsed", n)
	}
	if n, _ := env.Store.PurgeTombstones(ctx, now.Add(time.Millisecond), 10); n != 2 {
		t.Fatalf("purged %d, want 2", n)
	}
	var remaining, creds int
	_ = env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM temporary_addresses`).Scan(&remaining)
	_ = env.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM mailbox_credentials`).Scan(&creds)
	if remaining != 1 || creds != 1 {
		t.Fatalf("remaining=%d creds=%d; live mailbox %s must survive", remaining, creds, live.ID)
	}
	_ = m2
}

func TestIntegrityConstraints(t *testing.T) {
	env := apitest.New(t)
	m, _ := env.CreateMailbox(t)
	bad := []string{
		`UPDATE temporary_addresses SET status = 'bogus' WHERE id = '` + m.ID + `'`,
		`UPDATE temporary_addresses SET status = 'expired' WHERE id = '` + m.ID + `'`, // ended_at must be set
		`UPDATE temporary_addresses SET expires_at = created_at WHERE id = '` + m.ID + `'`,
		`INSERT INTO email_domains (id, name, created_at, updated_at) VALUES ('x', 'UPPER.test', 0, 0)`,
		`UPDATE mailbox_credentials SET token_hash = x'00' WHERE address_id = '` + m.ID + `'`,
		`INSERT INTO email_messages (id, address_id, ingest_key, to_address, received_at, size_bytes) VALUES ('m', 'missing', 'k', 't', 0, 0)`,
	}
	for _, q := range bad {
		if _, err := env.DB.W.ExecContext(ctx, q); err == nil {
			t.Errorf("constraint not enforced: %s", q)
		}
	}
	var fk string
	if err := env.DB.R.QueryRowContext(ctx, `PRAGMA foreign_key_check`).Scan(&fk); err == nil {
		t.Errorf("foreign key violations present: %s", fk)
	}
	var ok string
	if err := env.DB.R.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ok); err != nil || ok != "ok" {
		t.Errorf("integrity_check = %q, %v", ok, err)
	}
}

func TestDomainAvailabilityAndSettingsPersistence(t *testing.T) {
	env := apitest.New(t, "alpha.test")
	ctx := context.Background()
	mb, _ := env.CreateMailbox(t)
	d, _ := env.Store.GetDomainByName(ctx, "alpha.test")
	if d.LastAssignedAt == nil || d.LastReceivedAt != nil {
		t.Fatalf("before delivery: %+v", d)
	}
	env.AddMessage(t, mb.ID, "hello")
	d, _ = env.Store.GetDomainByName(ctx, "alpha.test")
	if d.LastReceivedAt == nil || !d.LastReceivedAt.Equal(env.Clock.Now()) {
		t.Fatalf("last_received_at not tracked: %+v", d.LastReceivedAt)
	}

	if err := env.Store.PutSettings(ctx, map[string]string{"a.b": `true`, "c.d": `"x"`}, "ops", env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.PutSettings(ctx, map[string]string{"a.b": `false`}, "ops", env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	got, _ := env.Store.GetSettings(ctx, []string{"a.b", "c.d", "missing"})
	if len(got) != 2 || got["a.b"] != "false" || got["c.d"] != `"x"` {
		t.Fatalf("settings = %v", got)
	}
	if err := env.Store.PutSettings(ctx, map[string]string{"bad": `not json`}, "ops", env.Clock.Now()); err == nil {
		t.Fatal("non-JSON setting accepted")
	}
	if err := env.Store.DeleteSettings(ctx, []string{"a.b"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := env.Store.GetSettings(ctx, []string{"a.b"}); len(got) != 0 {
		t.Fatalf("deleted setting still present: %v", got)
	}

	var n int
	if err := env.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("foreign key violations: %d %v", n, err)
	}
}

func TestConsumeAdminTOTPStep(t *testing.T) {
	env := apitest.New(t)
	now := env.Clock.Now()
	u := admin.StoredUser{User: admin.User{ID: ids.NewTimeOrdered(now), Username: "alice", Role: admin.RoleAdmin, CreatedAt: now},
		PasswordHash: "$argon2id$v=19$m=1,t=1,p=1$c2FsdA$aGFzaA"}
	if err := env.Store.CreateAdminUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		step uint64
		want bool
	}{
		{100, true},  // first use
		{100, false}, // replay
		{99, false},  // older
		{101, true},  // later
	} {
		got, err := env.Store.ConsumeAdminTOTPStep(ctx, u.ID, tc.step)
		if err != nil || got != tc.want {
			t.Fatalf("step %d: got %v, %v; want %v", tc.step, got, err, tc.want)
		}
	}
	// Changing the secret resets the record.
	if err := env.Store.UpdateAdminTOTP(ctx, u.ID, []byte("sealed"), now); err != nil {
		t.Fatal(err)
	}
	if got, err := env.Store.ConsumeAdminTOTPStep(ctx, u.ID, 50); err != nil || !got {
		t.Fatalf("after a new secret: %v, %v", got, err)
	}
	if _, err := env.Store.ConsumeAdminTOTPStep(ctx, "missing", 1); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}
