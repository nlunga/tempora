package domain_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/domain"
)

func admin(t *testing.T) (*apitest.Env, *domain.Admin, *audit.Log) {
	t.Helper()
	env := apitest.New(t, "alpha.test")
	log := audit.New(env.Store).WithClock(env.Clock.Now)
	return env, domain.NewAdmin(env.Domains, log), log
}

func ptr[T any](v T) *T { return &v }

func lastAudit(t *testing.T, log *audit.Log) audit.Event {
	t.Helper()
	events, err := log.Recent(context.Background(), 1)
	if err != nil || len(events) != 1 {
		t.Fatalf("audit events: %v %v", events, err)
	}
	return events[0]
}

func TestAdminAddValidatesAndAudits(t *testing.T) {
	_, a, log := admin(t)
	ctx := context.Background()
	d, err := a.Add(ctx, "ops", " New.Example. ", domain.Options{Weight: ptr(5), MaxMessageBytes: ptr(int64(1 << 20))})
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "new.example" || d.Weight != 5 || *d.MaxMessageBytes != 1<<20 || d.HealthStatus != domain.HealthUnknown {
		t.Fatalf("added domain: %+v", d)
	}
	e := lastAudit(t, log)
	if e.Actor != "ops" || e.Action != "domain.add" || e.Target != "new.example" || e.Details["weight"] != float64(5) {
		t.Fatalf("audit event: %+v", e)
	}
	if _, err := a.Add(ctx, "ops", "new.example", domain.Options{}); !errors.Is(err, domain.ErrExists) {
		t.Fatalf("duplicate add: %v", err)
	}
	for _, bad := range []domain.Options{{Weight: ptr(-1)}, {Weight: ptr(10001)}, {MaxMessageBytes: ptr(int64(-5))}} {
		if _, err := a.Add(ctx, "ops", "bad.example", bad); err == nil {
			t.Errorf("invalid options accepted: %+v", bad)
		}
	}
	if _, err := a.Add(ctx, "ops", "not a domain", domain.Options{}); err == nil {
		t.Fatal("invalid name accepted")
	}
}

func TestAdminDisableStopsNewAddressesOnly(t *testing.T) {
	env, a, log := admin(t)
	ctx := context.Background()
	if _, err := a.Add(ctx, "ops", "beta.test", domain.Options{}); err != nil {
		t.Fatal(err)
	}
	mb, _ := env.CreateMailbox(t)
	env.Clock.Advance(time.Second) // keep audit events in a deterministic order
	if _, err := a.SetStatus(ctx, "ops", mb.Domain, domain.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if e := lastAudit(t, log); e.Action != "domain.disable" || e.Details["previous_status"] != "active" {
		t.Fatalf("audit: %+v", e)
	}
	for i := 0; i < 5; i++ {
		m, _ := env.CreateMailbox(t)
		if m.Domain == mb.Domain {
			t.Fatal("disabled domain used for a new address")
		}
	}
	// Existing mailbox still receives.
	env.AddMessage(t, mb.ID, "still delivered")
	// Stopping receiving rejects mail for existing mailboxes too.
	if _, err := a.Update(ctx, "ops", mb.Domain, domain.Options{AcceptsMail: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if err := env.TryAddMessage(mb.ID, "rejected"); err == nil {
		t.Fatal("message accepted for a domain that stopped receiving")
	}
	// Re-enabling is audited and restores selection.
	env.Clock.Advance(time.Second)
	if _, err := a.SetStatus(ctx, "ops", mb.Domain, domain.StatusActive); err != nil {
		t.Fatal(err)
	}
	if e := lastAudit(t, log); e.Action != "domain.enable" {
		t.Fatalf("audit: %+v", e)
	}
}

func TestAdminUpdateNoChangeIsNotAudited(t *testing.T) {
	_, a, log := admin(t)
	ctx := context.Background()
	if _, err := a.Update(ctx, "ops", "alpha.test", domain.Options{Weight: ptr(100)}); err != nil {
		t.Fatal(err)
	}
	if events, _ := log.Recent(ctx, 10); len(events) != 0 {
		t.Fatalf("no-op update audited: %+v", events)
	}
	if _, err := a.Update(ctx, "ops", "missing.test", domain.Options{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing domain: %v", err)
	}
}

func TestAdminRemoveRefusesDomainInUse(t *testing.T) {
	env, a, _ := admin(t)
	ctx := context.Background()
	env.CreateMailbox(t) // on alpha.test
	if err := a.Remove(ctx, "ops", "alpha.test"); !errors.Is(err, domain.ErrInUse) {
		t.Fatalf("remove in-use domain: %v", err)
	}
	if _, err := a.Add(ctx, "ops", "unused.test", domain.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := a.Remove(ctx, "ops", "unused.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Get(ctx, "unused.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removed domain still present: %v", err)
	}
}

func TestAdminSetHealthRecordsHistory(t *testing.T) {
	env, a, _ := admin(t)
	ctx := context.Background()
	if _, err := a.SetHealth(ctx, "ops", "alpha.test", domain.HealthFailing, "MX removed"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.Mailboxes.Create(ctx, ""); !errors.Is(err, domain.ErrNoDomainAvailable) {
		t.Fatalf("failing domain still assigned: %v", err)
	}
	env.Clock.Advance(time.Second)
	if _, err := a.SetHealth(ctx, "ops", "alpha.test", domain.HealthHealthy, ""); err != nil {
		t.Fatal(err)
	}
	h, err := a.History(ctx, "alpha.test", 10)
	if err != nil || len(h) != 2 || h[0].Status != domain.HealthHealthy || h[1].Detail != "MX removed" {
		t.Fatalf("history: %+v %v", h, err)
	}
	if _, err := a.SetHealth(ctx, "ops", "alpha.test", "great", ""); err == nil {
		t.Fatal("invalid health accepted")
	}
	list, err := a.List(ctx)
	if err != nil || len(list) != 1 || list[0].HealthStatus != domain.HealthHealthy {
		t.Fatalf("list: %+v %v", list, err)
	}
}
