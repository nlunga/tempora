package domainhealth_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/domainhealth"
)

// fakeDNS answers from maps; names absent from a map are NXDOMAIN, and
// names in temp fail with a temporary error.
type fakeDNS struct {
	mx   map[string][]*net.MX
	ip   map[string][]string
	txt  map[string][]string
	temp map[string]bool
}

func notFound(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func tempErr(name string) error {
	return &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
}

func (f *fakeDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if f.temp[name] {
		return nil, tempErr(name)
	}
	if v, ok := f.mx[name]; ok {
		return v, nil
	}
	return nil, notFound(name)
}

func (f *fakeDNS) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if f.temp[host] {
		return nil, tempErr(host)
	}
	v, ok := f.ip[host]
	if !ok {
		return nil, notFound(host)
	}
	out := make([]net.IPAddr, len(v))
	for i, s := range v {
		out[i] = net.IPAddr{IP: net.ParseIP(s)}
	}
	return out, nil
}

func (f *fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f.txt[name]; ok {
		return v, nil
	}
	return nil, notFound(name)
}

func goodDNS() *fakeDNS {
	return &fakeDNS{
		mx:  map[string][]*net.MX{"mail.example": {{Host: "mx.tempora.example.", Pref: 10}}},
		ip:  map[string][]string{"mx.tempora.example": {"203.0.113.10", "2001:db8::10"}},
		txt: map[string][]string{"mail.example": {"v=spf1 -all"}, "_dmarc.mail.example": {"v=DMARC1; p=reject"}},
	}
}

func checker(dns *fakeDNS, ips ...string) *domainhealth.Checker {
	cfg := domainhealth.Config{MXHosts: []string{"MX.Tempora.Example."}}
	for _, s := range ips {
		cfg.PublicIPs = append(cfg.PublicIPs, netip.MustParseAddr(s))
	}
	return domainhealth.NewChecker(dns, cfg)
}

func findings(r domainhealth.Report, level domainhealth.Level) string {
	var out []string
	for _, f := range r.Findings {
		if f.Level == level {
			out = append(out, f.Message)
		}
	}
	return strings.Join(out, " | ")
}

func TestHealthyDomain(t *testing.T) {
	rep := checker(goodDNS(), "203.0.113.10").Check(context.Background(), "mail.example")
	if rep.Status != domain.HealthHealthy {
		t.Fatalf("status = %s; findings %+v", rep.Status, rep.Findings)
	}
	if rep.Summary() != "All receiving checks passed." {
		t.Fatalf("summary = %q", rep.Summary())
	}
}

func TestHealthFailures(t *testing.T) {
	cases := map[string]struct {
		mutate func(*fakeDNS)
		ips    []string
		want   string // substring of the failure message
	}{
		"no MX": {
			mutate: func(f *fakeDNS) { delete(f.mx, "mail.example") },
			want:   "has no MX record (or does not exist). Add: mail.example. MX 10 mx.tempora.example.",
		},
		"null MX": {
			mutate: func(f *fakeDNS) { f.mx["mail.example"] = []*net.MX{{Host: ".", Pref: 0}} },
			want:   "null MX",
		},
		"MX elsewhere": {
			mutate: func(f *fakeDNS) { f.mx["mail.example"] = []*net.MX{{Host: "mx.other.example.", Pref: 10}} },
			want:   "MX points to mx.other.example (priority 10), not this server (mx.tempora.example)",
		},
		"MX host without address": {
			mutate: func(f *fakeDNS) { delete(f.ip, "mx.tempora.example") },
			want:   "MX host mx.tempora.example has no A or AAAA record",
		},
		"MX host at wrong IP": {
			ips:  []string{"198.51.100.7"},
			want: "resolves to 203.0.113.10, 2001:db8::10, not this server (198.51.100.7)",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dns := goodDNS()
			if c.mutate != nil {
				c.mutate(dns)
			}
			rep := checker(dns, c.ips...).Check(context.Background(), "mail.example")
			if rep.Status != domain.HealthFailing {
				t.Fatalf("status = %s; findings %+v", rep.Status, rep.Findings)
			}
			if got := findings(rep, domainhealth.LevelFail); !strings.Contains(got, c.want) {
				t.Fatalf("failure message %q does not contain %q", got, c.want)
			}
			if !strings.Contains(rep.Summary(), c.want) {
				t.Fatalf("summary %q missing failure", rep.Summary())
			}
		})
	}
}

func TestHealthDegraded(t *testing.T) {
	t.Run("extra MX not ours, preferred", func(t *testing.T) {
		dns := goodDNS()
		dns.mx["mail.example"] = []*net.MX{
			{Host: "mx.tempora.example.", Pref: 20},
			{Host: "backup.isp.example.", Pref: 5},
		}
		rep := checker(dns).Check(context.Background(), "mail.example")
		w := findings(rep, domainhealth.LevelWarn)
		if rep.Status != domain.HealthDegraded || !strings.Contains(w, "backup.isp.example (priority 5)") ||
			!strings.Contains(w, "senders try it first") {
			t.Fatalf("status %s, warnings %q", rep.Status, w)
		}
	})
	t.Run("temporary DNS failure never fails a domain", func(t *testing.T) {
		dns := goodDNS()
		dns.temp = map[string]bool{"mail.example": true}
		rep := checker(dns).Check(context.Background(), "mail.example")
		if rep.Status != domain.HealthDegraded {
			t.Fatalf("status = %s; findings %+v", rep.Status, rep.Findings)
		}
		dns.temp = map[string]bool{"mx.tempora.example": true}
		if rep := checker(dns).Check(context.Background(), "mail.example"); rep.Status != domain.HealthDegraded {
			t.Fatalf("address temp failure status = %s", rep.Status)
		}
	})
}

func TestSPFAndDMARCNeverAffectHealth(t *testing.T) {
	dns := goodDNS()
	dns.txt = nil
	rep := checker(dns).Check(context.Background(), "mail.example")
	if rep.Status != domain.HealthHealthy {
		t.Fatalf("missing SPF/DMARC changed health to %s", rep.Status)
	}
	info := findings(rep, domainhealth.LevelInfo)
	if !strings.Contains(info, "SPF is not needed to receive mail") || !strings.Contains(info, "DMARC is not needed to receive mail") {
		t.Fatalf("info findings = %q", info)
	}
}

func TestWithoutExpectedMXOnlyChecksResolution(t *testing.T) {
	rep := domainhealth.NewChecker(goodDNS(), domainhealth.Config{}).Check(context.Background(), "mail.example")
	if rep.Status != domain.HealthHealthy || !strings.Contains(findings(rep, domainhealth.LevelInfo), "TEMPORA_DOMAIN_EXPECTED_MX is not set") {
		t.Fatalf("status %s findings %+v", rep.Status, rep.Findings)
	}
}

func TestWorkerRecordsChangesAndSkipsDisabledChecks(t *testing.T) {
	env := apitest.New(t, "mail.example", "manual.test")
	ctx := context.Background()
	env.Exec(t, `UPDATE email_domains SET health_check_enabled = 0 WHERE name = 'manual.test'`)
	dns := goodDNS()
	w := domainhealth.NewWorker(checker(dns), env.Store, slog.New(slog.NewTextHandler(io.Discard, nil)),
		time.Minute, 24*time.Hour).WithClock(env.Clock.Now)

	if err := w.CheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	d, _ := env.Store.GetDomainByName(ctx, "mail.example")
	if d.HealthStatus != domain.HealthHealthy || d.HealthCheckedAt == nil {
		t.Fatalf("after first check: %+v", d)
	}
	m, _ := env.Store.GetDomainByName(ctx, "manual.test")
	if m.HealthStatus != domain.HealthUnknown || m.HealthCheckedAt != nil {
		t.Fatalf("domain with checks disabled was checked: %+v", m)
	}

	// Same status again: no new history event.
	env.Clock.Advance(time.Minute)
	if err := w.CheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	// MX removed: becomes failing and is no longer assigned.
	delete(dns.mx, "mail.example")
	env.Clock.Advance(time.Minute)
	if err := w.CheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	h, _ := env.Store.DomainHealthEvents(ctx, d.ID, 10)
	if len(h) != 2 || h[0].Status != domain.HealthFailing || h[1].Status != domain.HealthHealthy {
		t.Fatalf("history = %+v", h)
	}
	for i := 0; i < 3; i++ {
		mb, _ := env.CreateMailbox(t)
		if mb.Domain == "mail.example" {
			t.Fatal("failing domain assigned")
		}
	}

	// History beyond retention is purged.
	env.Clock.Advance(48 * time.Hour)
	if err := w.CheckAll(ctx); err != nil {
		t.Fatal(err)
	}
	if h, _ := env.Store.DomainHealthEvents(ctx, d.ID, 10); len(h) != 0 {
		t.Fatalf("old history not purged: %+v", h)
	}
}
