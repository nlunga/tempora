package domain

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeStore implements the read paths used by selection; admin paths are
// tested against the real SQLite store in admin_test.go.
type fakeStore struct {
	Store
	domains []Domain
}

func (f *fakeStore) ListDomains(context.Context) ([]Domain, error) { return f.domains, nil }
func (f *fakeStore) EnsureDomain(_ context.Context, d Domain) (bool, error) {
	for _, x := range f.domains {
		if x.Name == d.Name {
			return false, nil
		}
	}
	f.domains = append(f.domains, d)
	return true, nil
}

func at(min int) *time.Time { t := time.Unix(int64(min)*60, 0); return &t }

// dom returns a healthy, active, receiving, selectable domain; mutate for
// the case under test.
func dom(name string, mut ...func(*Domain)) Domain {
	d := Domain{ID: name, Name: name, Status: StatusActive, AcceptsMail: true, UserSelectable: true,
		HealthCheckEnabled: true, Weight: 100, HealthStatus: HealthHealthy}
	for _, m := range mut {
		m(&d)
	}
	return d
}

func lru() StaticSettings {
	return StaticSettings{UserSelection: true, Strategy: StrategyLeastRecentlyUsed}
}

func svc(domains []Domain, set StaticSettings) *Service {
	return NewService(&fakeStore{domains: domains}, set, func(n int) int { return 0 })
}

func TestEligible(t *testing.T) {
	cases := map[string]struct {
		d    Domain
		want bool
	}{
		"healthy":       {dom("a.test"), true},
		"unknown":       {dom("a.test", func(d *Domain) { d.HealthStatus = HealthUnknown }), true},
		"degraded":      {dom("a.test", func(d *Domain) { d.HealthStatus = HealthDegraded }), true},
		"failing":       {dom("a.test", func(d *Domain) { d.HealthStatus = HealthFailing }), false},
		"disabled":      {dom("a.test", func(d *Domain) { d.Status = StatusDisabled }), false},
		"not receiving": {dom("a.test", func(d *Domain) { d.AcceptsMail = false }), false},
	}
	for name, c := range cases {
		if got := c.d.Eligible(); got != c.want {
			t.Errorf("%s: Eligible() = %v", name, got)
		}
	}
}

func TestPickNeverSelectsIneligible(t *testing.T) {
	s := svc([]Domain{
		dom("disabled.test", func(d *Domain) { d.Status = StatusDisabled }),
		dom("failing.test", func(d *Domain) { d.HealthStatus = HealthFailing }),
		dom("stopped.test", func(d *Domain) { d.AcceptsMail = false }),
		dom("ok.test", func(d *Domain) { d.LastAssignedAt = at(5) }),
	}, lru())
	for _, strategy := range Strategies {
		s.settings = StaticSettings{Strategy: strategy, Preferred: "failing.test"}
		for i := 0; i < 5; i++ {
			d, err := s.Pick(context.Background(), "")
			if err != nil || d.Name != "ok.test" {
				t.Fatalf("%s: Pick = %q, %v", strategy, d.Name, err)
			}
		}
	}
}

func TestPickLeastRecentlyUsed(t *testing.T) {
	s := svc([]Domain{
		dom("a.test", func(d *Domain) { d.LastAssignedAt = at(3) }),
		dom("b.test", func(d *Domain) { d.LastAssignedAt = at(1) }),
		dom("c.test", func(d *Domain) { d.HealthStatus = HealthUnknown }),
	}, lru())
	if d, _ := s.Pick(context.Background(), ""); d.Name != "c.test" {
		t.Fatalf("never-assigned domain should win, got %s", d.Name)
	}
	s.store.(*fakeStore).domains[2].LastAssignedAt = at(9)
	if d, _ := s.Pick(context.Background(), ""); d.Name != "b.test" {
		t.Fatalf("least recently assigned should win, got %s", d.Name)
	}
}

func TestPickPrefersHealthyOverDegraded(t *testing.T) {
	domains := []Domain{
		dom("degraded.test", func(d *Domain) { d.HealthStatus = HealthDegraded }),
		dom("healthy.test", func(d *Domain) { d.LastAssignedAt = at(100) }),
	}
	s := svc(domains, lru())
	if d, _ := s.Pick(context.Background(), ""); d.Name != "healthy.test" {
		t.Fatalf("degraded chosen while a healthy domain exists: %s", d.Name)
	}
	// With no healthy domain left, degraded is still better than nothing.
	s.store.(*fakeStore).domains[1].Status = StatusDisabled
	if d, err := s.Pick(context.Background(), ""); err != nil || d.Name != "degraded.test" {
		t.Fatalf("degraded fallback: %q %v", d.Name, err)
	}
}

func TestPickWeightZeroDrainsFromRotation(t *testing.T) {
	s := svc([]Domain{
		dom("drained.test", func(d *Domain) { d.Weight = 0 }),
		dom("main.test", func(d *Domain) { d.LastAssignedAt = at(50) }),
	}, lru())
	if d, _ := s.Pick(context.Background(), ""); d.Name != "main.test" {
		t.Fatalf("weight-0 domain auto-selected: %s", d.Name)
	}
	if d, err := s.Pick(context.Background(), "drained.test"); err != nil || d.Name != "drained.test" {
		t.Fatalf("weight-0 domain must remain user-selectable: %q %v", d.Name, err)
	}
	s.store.(*fakeStore).domains[1].Weight = 0
	if _, err := s.Pick(context.Background(), ""); !errors.Is(err, ErrNoDomainAvailable) {
		t.Fatalf("all drained: %v", err)
	}
}

func TestPickWeightedRandomFollowsWeights(t *testing.T) {
	s := svc([]Domain{
		dom("a.test", func(d *Domain) { d.Weight = 1 }),
		dom("b.test", func(d *Domain) { d.Weight = 3 }),
	}, StaticSettings{Strategy: StrategyWeightedRandom})
	counts := map[string]int{}
	// Drive every possible random draw once: weights 1:3 => 1 a, 3 b.
	for r := 0; r < 4; r++ {
		s.randIntN = func(n int) int {
			if n != 4 {
				t.Fatalf("total weight = %d, want 4", n)
			}
			return r
		}
		d, _ := s.Pick(context.Background(), "")
		counts[d.Name]++
	}
	if counts["a.test"] != 1 || counts["b.test"] != 3 {
		t.Fatalf("weighted distribution = %v", counts)
	}
}

func TestPickPreferredWithFallback(t *testing.T) {
	s := svc([]Domain{
		dom("main.test"),
		dom("other.test"),
	}, StaticSettings{Strategy: StrategyPreferred, Preferred: "other.test"})
	for i := 0; i < 3; i++ {
		if d, _ := s.Pick(context.Background(), ""); d.Name != "other.test" {
			t.Fatalf("preferred not used: %s", d.Name)
		}
	}
	s.store.(*fakeStore).domains[1].HealthStatus = HealthFailing
	if d, err := s.Pick(context.Background(), ""); err != nil || d.Name != "main.test" {
		t.Fatalf("no fallback when preferred is failing: %q %v", d.Name, err)
	}
}

func TestPickNoneAvailable(t *testing.T) {
	s := svc([]Domain{dom("x.test", func(d *Domain) { d.Status = StatusDisabled })}, lru())
	if _, err := s.Pick(context.Background(), ""); !errors.Is(err, ErrNoDomainAvailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestPickRequested(t *testing.T) {
	domains := []Domain{
		dom("pick.test"),
		dom("hidden.test", func(d *Domain) { d.UserSelectable = false }),
		dom("down.test", func(d *Domain) { d.HealthStatus = HealthFailing }),
		dom("stopped.test", func(d *Domain) { d.AcceptsMail = false }),
	}
	s := svc(domains, lru())
	if d, err := s.Pick(context.Background(), " PICK.test. "); err != nil || d.Name != "pick.test" {
		t.Fatalf("Pick requested = %q, %v", d.Name, err)
	}
	for _, req := range []string{"hidden.test", "down.test", "stopped.test", "nope.test", "bad domain!"} {
		if _, err := s.Pick(context.Background(), req); !errors.Is(err, ErrDomainUnavailable) {
			t.Errorf("Pick(%q) err = %v, want ErrDomainUnavailable", req, err)
		}
	}
	locked := svc(domains, StaticSettings{UserSelection: false, Strategy: StrategyLeastRecentlyUsed})
	if _, err := locked.Pick(context.Background(), "pick.test"); !errors.Is(err, ErrDomainUnavailable) {
		t.Fatalf("selection disabled but request honoured: %v", err)
	}
}

func TestPublicDomains(t *testing.T) {
	domains := []Domain{
		dom("b.test"),
		dom("a.test", func(d *Domain) { d.HealthStatus = HealthUnknown }),
		dom("hidden.test", func(d *Domain) { d.UserSelectable = false }),
		dom("down.test", func(d *Domain) { d.HealthStatus = HealthFailing }),
		dom("off.test", func(d *Domain) { d.Status = StatusDisabled }),
		dom("stopped.test", func(d *Domain) { d.AcceptsMail = false }),
	}
	enabled, got, _ := svc(domains, lru()).PublicDomains(context.Background())
	if !enabled || len(got) != 2 || got[0] != "a.test" || got[1] != "b.test" {
		t.Fatalf("PublicDomains = %v %v", enabled, got)
	}
	enabled, got, _ = svc(domains, StaticSettings{}).PublicDomains(context.Background())
	if enabled || len(got) != 0 {
		t.Fatalf("selection disabled should list nothing, got %v %v", enabled, got)
	}
}

func TestNormalizeName(t *testing.T) {
	good := map[string]string{"Example.COM": "example.com", "mail.example.co.uk.": "mail.example.co.uk", "xn--bcher-kva.example": "xn--bcher-kva.example"}
	for in, want := range good {
		if got, err := NormalizeName(in); err != nil || got != want {
			t.Errorf("NormalizeName(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "localhost", "-bad.com", "bad-.com", "a..b", "exa mple.com", "evil.com/path", "a.123", "x@y.com"} {
		if _, err := NormalizeName(bad); err == nil {
			t.Errorf("NormalizeName(%q) accepted", bad)
		}
	}
}

func TestBootstrapIsIdempotent(t *testing.T) {
	store := &fakeStore{}
	s := NewService(store, lru(), nil)
	created, err := s.Bootstrap(context.Background(), []string{"one.test", "two.test"})
	if err != nil || len(created) != 2 {
		t.Fatalf("first bootstrap: %v %v", created, err)
	}
	if !store.domains[0].Eligible() || store.domains[0].Weight != 100 {
		t.Fatalf("bootstrapped domain defaults: %+v", store.domains[0])
	}
	store.domains[0].Status = StatusDisabled // admin change
	created, _ = s.Bootstrap(context.Background(), []string{"one.test", "two.test"})
	if len(created) != 0 || store.domains[0].Status != StatusDisabled {
		t.Fatal("bootstrap must not recreate or modify existing domains")
	}
	if _, err := s.Bootstrap(context.Background(), []string{"not a domain"}); err == nil {
		t.Fatal("invalid name accepted")
	}
}
