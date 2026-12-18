package admincli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/nlunga/tempora/internal/api"
	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/domainhealth"
)

// staticDNS resolves every domain to the expected MX.
type staticDNS struct{}

func (staticDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if strings.HasSuffix(name, ".broken") {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return []*net.MX{{Host: "mx.tempora.example.", Pref: 10}}, nil
}
func (staticDNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.ParseIP("203.0.113.10")}}, nil
}
func (staticDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

type harness struct {
	env *apitest.Env
	cli *CLI
	out *bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	env := apitest.New(t, "alpha.test")
	out := &bytes.Buffer{}
	svc := &api.Services{
		Store: env.Store, Audit: audit.New(env.Store), Settings: env.Settings, Domains: env.Domains,
		Health:       domainhealth.NewChecker(staticDNS{}, domainhealth.Config{MXHosts: []string{"mx.tempora.example"}}),
		HealthChecks: true,
	}
	svc.Admin = domain.NewAdmin(env.Domains, svc.Audit)
	c := New(svc, out)
	c.now = env.Clock.Now
	return &harness{env: env, cli: c, out: out}
}

func (h *harness) run(t *testing.T, args ...string) string {
	t.Helper()
	h.out.Reset()
	if err := h.cli.Run(context.Background(), args); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return h.out.String()
}

func (h *harness) fail(t *testing.T, args ...string) error {
	t.Helper()
	h.out.Reset()
	err := h.cli.Run(context.Background(), args)
	if err == nil {
		t.Fatalf("%v: expected an error, output %q", args, h.out.String())
	}
	return err
}

func contains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output missing %q:\n%s", w, out)
		}
	}
}

func TestDomainLifecycle(t *testing.T) {
	h := newHarness(t)
	out := h.run(t, "domains", "add", "New.Example", "--weight=5", "--selectable=false", "--actor=alice")
	contains(t, out, "new.example: saved.", "[ok  ] mx", "Result: healthy")

	out = h.run(t, "domains", "list")
	contains(t, out, "DOMAIN", "alpha.test", "new.example", "healthy")

	out = h.run(t, "domains", "show", "new.example")
	contains(t, out, "Rotation weight:", "5", "User selectable:   no", "Health:            healthy", "Recent health changes:")

	out = h.run(t, "domains", "disable", "new.example")
	contains(t, out, "disabled for new addresses; existing mailboxes keep receiving")
	out = h.run(t, "domains", "disable", "new.example", "--stop-receiving")
	contains(t, out, "all mail for it is now rejected")
	out = h.run(t, "domains", "enable", "new.example")
	contains(t, out, "enabled for new addresses", "receiving is stopped")
	h.run(t, "domains", "update", "new.example", "--accepts-mail=true", "--max-size=2048")
	d, _ := h.env.Store.GetDomainByName(context.Background(), "new.example")
	if !d.Eligible() || d.MaxMessageBytes == nil || *d.MaxMessageBytes != 2048 {
		t.Fatalf("domain after updates: %+v", d)
	}

	out = h.run(t, "domains", "remove", "new.example")
	contains(t, out, "new.example: removed.")

	out = h.run(t, "audit", "--limit=50")
	contains(t, out, "alice", "domain.add", "weight=5", "domain.disable", "domain.update", "accepts_mail=false",
		"domain.enable", "domain.remove")
}

func TestCheckReportsActionableErrors(t *testing.T) {
	h := newHarness(t)
	out := h.run(t, "domains", "check", "site.broken")
	contains(t, out, "[fail] mx", "Add: site.broken. MX 10 mx.tempora.example.", "Result: failing",
		"not configured in Tempora; result not saved")
	h.run(t, "domains", "add", "other.broken", "--skip-check")
	out = h.run(t, "domains", "check", "other.broken")
	contains(t, out, "Result: failing")
	d, _ := h.env.Store.GetDomainByName(context.Background(), "other.broken")
	if d.HealthStatus != domain.HealthFailing {
		t.Fatalf("check result not saved: %+v", d)
	}
}

func TestSetHealthAndRemoveInUse(t *testing.T) {
	h := newHarness(t)
	h.env.CreateMailbox(t)
	err := h.fail(t, "domains", "remove", "alpha.test")
	if !errors.Is(err, domain.ErrInUse) || !strings.Contains(err.Error(), "disable it instead") {
		t.Fatalf("err = %v", err)
	}
	out := h.run(t, "domains", "set-health", "alpha.test", "failing", "--detail=maintenance")
	contains(t, out, "health set to failing", "automatic checks are on")
	out = h.run(t, "domains", "list")
	contains(t, out, "failing")
}

func TestSettingsCommand(t *testing.T) {
	h := newHarness(t)
	h.run(t, "domains", "add", "beta.test", "--skip-check")
	out := h.run(t, "domains", "settings", "--strategy=preferred", "--preferred=beta.test", "--user-selection=false")
	contains(t, out, "User domain selection: no", "Rotation strategy:     preferred", "Preferred domain:      beta.test")
	out = h.run(t, "domains", "settings")
	contains(t, out, "preferred", "beta.test")
	out = h.run(t, "domains", "settings", "--reset")
	contains(t, out, "least_recently_used", "(none)")
	if err := h.fail(t, "domains", "settings", "--strategy=bogus"); !strings.Contains(err.Error(), "unknown strategy") {
		t.Fatalf("err = %v", err)
	}
}

func TestUsageErrors(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{
		{}, {"nope"}, {"domains"}, {"domains", "explode"}, {"domains", "show"},
		{"domains", "add", "--weight=5"}, {"domains", "list", "extra"}, {"domains", "update", "a.test", "--weight=x"},
		{"audit", "--limit=0"},
	} {
		if err := h.fail(t, args...); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: err = %v, want usage error", args, err)
		}
	}
	if err := h.fail(t, "domains", "show", "missing.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
