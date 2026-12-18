package domain

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct{ domains []Domain }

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

func TestPickSkipsDisabledAndFailing(t *testing.T) {
	s := NewService(&fakeStore{domains: []Domain{
		{ID: "1", Name: "disabled.test", Status: StatusDisabled, HealthStatus: HealthHealthy},
		{ID: "2", Name: "failing.test", Status: StatusActive, HealthStatus: HealthFailing},
		{ID: "3", Name: "ok.test", Status: StatusActive, HealthStatus: HealthDegraded, LastAssignedAt: at(5)},
	}}, true)
	for i := 0; i < 5; i++ {
		d, err := s.Pick(context.Background(), "")
		if err != nil || d.Name != "ok.test" {
			t.Fatalf("Pick = %q, %v", d.Name, err)
		}
	}
}

func TestPickLeastRecentlyAssigned(t *testing.T) {
	s := NewService(&fakeStore{domains: []Domain{
		{Name: "a.test", Status: StatusActive, HealthStatus: HealthHealthy, LastAssignedAt: at(3)},
		{Name: "b.test", Status: StatusActive, HealthStatus: HealthHealthy, LastAssignedAt: at(1)},
		{Name: "c.test", Status: StatusActive, HealthStatus: HealthUnknown},
	}}, true)
	d, _ := s.Pick(context.Background(), "")
	if d.Name != "c.test" {
		t.Fatalf("never-assigned domain should win, got %s", d.Name)
	}
}

func TestPickNoneAvailable(t *testing.T) {
	s := NewService(&fakeStore{domains: []Domain{
		{Name: "x.test", Status: StatusDisabled, HealthStatus: HealthHealthy},
	}}, true)
	if _, err := s.Pick(context.Background(), ""); !errors.Is(err, ErrNoDomainAvailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestPickRequested(t *testing.T) {
	store := &fakeStore{domains: []Domain{
		{Name: "pick.test", Status: StatusActive, HealthStatus: HealthHealthy, UserSelectable: true},
		{Name: "hidden.test", Status: StatusActive, HealthStatus: HealthHealthy, UserSelectable: false},
		{Name: "down.test", Status: StatusActive, HealthStatus: HealthFailing, UserSelectable: true},
	}}
	s := NewService(store, true)
	if d, err := s.Pick(context.Background(), " PICK.test. "); err != nil || d.Name != "pick.test" {
		t.Fatalf("Pick requested = %q, %v", d.Name, err)
	}
	for _, req := range []string{"hidden.test", "down.test", "nope.test", "bad domain!"} {
		if _, err := s.Pick(context.Background(), req); !errors.Is(err, ErrDomainUnavailable) {
			t.Errorf("Pick(%q) err = %v, want ErrDomainUnavailable", req, err)
		}
	}
	locked := NewService(store, false)
	if _, err := locked.Pick(context.Background(), "pick.test"); !errors.Is(err, ErrDomainUnavailable) {
		t.Fatalf("selection disabled but request honoured: %v", err)
	}
}

func TestPublicDomains(t *testing.T) {
	store := &fakeStore{domains: []Domain{
		{Name: "b.test", Status: StatusActive, HealthStatus: HealthHealthy, UserSelectable: true},
		{Name: "a.test", Status: StatusActive, HealthStatus: HealthUnknown, UserSelectable: true},
		{Name: "hidden.test", Status: StatusActive, HealthStatus: HealthHealthy},
		{Name: "down.test", Status: StatusActive, HealthStatus: HealthFailing, UserSelectable: true},
		{Name: "off.test", Status: StatusDisabled, HealthStatus: HealthHealthy, UserSelectable: true},
	}}
	got, _ := NewService(store, true).PublicDomains(context.Background())
	if len(got) != 2 || got[0] != "a.test" || got[1] != "b.test" {
		t.Fatalf("PublicDomains = %v", got)
	}
	got, _ = NewService(store, false).PublicDomains(context.Background())
	if len(got) != 0 {
		t.Fatalf("selection disabled should list nothing, got %v", got)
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
	s := NewService(store, true)
	created, err := s.Bootstrap(context.Background(), []string{"one.test", "two.test"})
	if err != nil || len(created) != 2 {
		t.Fatalf("first bootstrap: %v %v", created, err)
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
