package settings_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/settings"
)

func ptr[T any](v T) *T { return &v }

func newSvc(env *apitest.Env) (*settings.Service, *audit.Log) {
	log := audit.New(env.Store)
	return settings.New(env.Store, log, env.Store, domain.Settings{
		UserSelection: true, Strategy: domain.StrategyLeastRecentlyUsed,
	}), log
}

func TestDefaultsThenOverridesThenReset(t *testing.T) {
	env := apitest.New(t, "alpha.test", "beta.test")
	ctx := context.Background()
	s, log := newSvc(env)

	got, _ := s.DomainSettings(ctx)
	if !got.UserSelection || got.Strategy != domain.StrategyLeastRecentlyUsed {
		t.Fatalf("defaults = %+v", got)
	}
	if _, err := s.UpdateDomainSettings(ctx, "ops", settings.DomainUpdate{
		UserSelection: ptr(false), Strategy: ptr(domain.StrategyPreferred), Preferred: ptr("Beta.Test"),
	}); err != nil {
		t.Fatal(err)
	}

	// A separate service instance (as in the CLI process) sees the change:
	// settings are read from the database, not cached.
	other, _ := newSvc(env)
	got, _ = other.DomainSettings(ctx)
	if got.UserSelection || got.Strategy != domain.StrategyPreferred || got.Preferred != "beta.test" {
		t.Fatalf("overrides = %+v", got)
	}
	events, _ := log.Recent(ctx, 5)
	if len(events) != 1 || events[0].Action != "settings.domains.update" || events[0].Details["preferred"] != "beta.test" {
		t.Fatalf("audit = %+v", events)
	}

	if _, err := s.ResetDomainSettings(ctx, "ops"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.DomainSettings(ctx)
	if !got.UserSelection || got.Strategy != domain.StrategyLeastRecentlyUsed || got.Preferred != "" {
		t.Fatalf("after reset = %+v", got)
	}
}

func TestSettingsAffectSelection(t *testing.T) {
	env := apitest.New(t, "alpha.test", "beta.test")
	ctx := context.Background()
	if _, err := env.Settings.UpdateDomainSettings(ctx, "ops", settings.DomainUpdate{
		Strategy: ptr(domain.StrategyPreferred), Preferred: ptr("beta.test"),
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if mb, _ := env.CreateMailbox(t); mb.Domain != "beta.test" {
			t.Fatalf("preferred strategy ignored: %s", mb.Domain)
		}
	}
	if _, err := env.Settings.UpdateDomainSettings(ctx, "ops", settings.DomainUpdate{UserSelection: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.Mailboxes.Create(ctx, "alpha.test"); !errors.Is(err, domain.ErrDomainUnavailable) {
		t.Fatalf("user selection disabled but honoured: %v", err)
	}
}

func TestSettingsValidation(t *testing.T) {
	env := apitest.New(t, "alpha.test")
	ctx := context.Background()
	s, log := newSvc(env)
	bad := map[string]settings.DomainUpdate{
		"unknown strategy":       {Strategy: ptr("round_robin_please")},
		"preferred not existing": {Preferred: ptr("missing.test")},
		"preferred invalid name": {Preferred: ptr("not a domain")},
		"preferred w/o domain":   {Strategy: ptr(domain.StrategyPreferred)},
	}
	for name, u := range bad {
		if _, err := s.UpdateDomainSettings(ctx, "ops", u); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if events, _ := log.Recent(ctx, 5); len(events) != 0 {
		t.Fatalf("rejected changes were audited: %+v", events)
	}
}

func TestCorruptStoredValueFallsBackToDefault(t *testing.T) {
	env := apitest.New(t, "alpha.test")
	env.Exec(t, `INSERT INTO system_settings (key, value, updated_at) VALUES ('domains.strategy', '"bogus"', 0),
		('domains.user_selection', '"yes"', 0)`)
	s, _ := newSvc(env)
	got, err := s.DomainSettings(context.Background())
	if err != nil || got.Strategy != domain.StrategyLeastRecentlyUsed || !got.UserSelection {
		t.Fatalf("got %+v %v", got, err)
	}
}
