package settings_test

import (
	"context"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/settings"
)

func TestMailboxSettings(t *testing.T) {
	env := apitest.New(t)
	ctx := context.Background()
	s, log := newSvc(env)
	defaults := settings.Mailbox{Lifetime: time.Hour, MaxLifetime: 6 * time.Hour, MaxExtensions: 2, MaxPerClient: 4, GenerationEnabled: true}
	s.WithMailboxDefaults(defaults)

	if got, _ := s.MailboxSettings(ctx); got != defaults {
		t.Fatalf("defaults = %+v", got)
	}
	if _, err := s.UpdateMailboxSettings(ctx, "ops", settings.MailboxUpdate{GenerationEnabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.GenerationEnabled(ctx); on {
		t.Fatal("generation still enabled")
	}
	if _, err := s.UpdateMailboxSettings(ctx, "ops", settings.MailboxUpdate{Lifetime: ptr(3 * time.Hour), MaxLifetime: ptr(12 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	p, _ := s.MailboxPolicy(ctx)
	if p.Lifetime != 3*time.Hour || p.MaxLifetime != 12*time.Hour || p.MaxExtensions != 2 {
		t.Fatalf("policy = %+v", p)
	}

	// Invalid combinations are refused and change nothing.
	for _, bad := range []settings.MailboxUpdate{
		{Lifetime: ptr(time.Minute)},
		{Lifetime: ptr(13 * time.Hour)}, // above the stored max lifetime
		{MaxLifetime: ptr(60 * 24 * time.Hour)},
		{MaxExtensions: ptr(-1)},
		{MaxPerClient: ptr(0)},
		{MaxPerClient: ptr(settings.MaxPerClientCap + 1)},
	} {
		if _, err := s.UpdateMailboxSettings(ctx, "ops", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if p2, _ := s.MailboxPolicy(ctx); p2 != p {
		t.Fatalf("rejected update changed policy: %+v", p2)
	}

	// A corrupt stored value falls back to the defaults rather than failing.
	env.Exec(t, `UPDATE system_settings SET value = '"garbage"' WHERE key = ?`, settings.KeyMailboxLifetime)
	env.Exec(t, `INSERT INTO system_settings (key, value, updated_at, updated_by) VALUES (?, '999', 0, 'x')`, settings.KeyMailboxMaxPerClient)
	got, err := s.MailboxSettings(ctx)
	if err != nil || got.Lifetime != defaults.Lifetime || got.MaxPerClient != defaults.MaxPerClient || got.GenerationEnabled {
		t.Fatalf("after corruption = %+v %v", got, err)
	}

	if got, _ := s.ResetMailboxSettings(ctx, "ops"); got != defaults {
		t.Fatalf("reset = %+v", got)
	}
	evs, _ := log.Recent(ctx, 10)
	seen := map[string]bool{}
	for _, e := range evs {
		seen[e.Action] = true
	}
	for _, want := range []string{"settings.generation.disable", "settings.mailbox.update", "settings.mailbox.reset"} {
		if !seen[want] {
			t.Errorf("missing audit action %s in %v", want, seen)
		}
	}
}
