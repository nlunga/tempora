// Package domainhealth verifies that receiving domains are set up to deliver
// mail to this server, and keeps each domain's health status current.
//
// What decides health (receiving only):
//   - The domain has MX records, not a null MX.
//   - The MX records point at this server's MX hostname, when configured.
//   - The MX hostname resolves (A/AAAA), to the configured public IPs when
//     those are set.
//
// SPF and DMARC are reported for information only. They matter for sending
// mail, not receiving it, and never change a domain's health.
//
// A temporary DNS failure makes a domain "degraded", never "failing", so an
// outage of the resolver cannot take every domain out of service.
package domainhealth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
)

// Resolver is the DNS interface used (satisfied by *net.Resolver).
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Level is a finding's severity.
type Level string

// Finding levels.
const (
	LevelOK   Level = "ok"
	LevelInfo Level = "info"
	LevelWarn Level = "warn"
	LevelFail Level = "fail"
)

// Finding is one check result with an administrator-facing message.
type Finding struct {
	Level   Level
	Check   string
	Message string
}

// Report is the result of checking one domain.
type Report struct {
	Domain   string
	Status   string
	Findings []Finding
}

// Summary is a one-line description stored with the domain's health.
func (r Report) Summary() string {
	var parts []string
	for _, f := range r.Findings {
		if f.Level == LevelFail || f.Level == LevelWarn {
			parts = append(parts, f.Message)
		}
	}
	if len(parts) == 0 {
		return "All receiving checks passed."
	}
	s := strings.Join(parts, " ")
	if len(s) > 1000 {
		s = s[:997] + "..."
	}
	return s
}

// Config describes what a correctly configured domain looks like.
type Config struct {
	// MXHosts are this server's MX hostnames (TEMPORA_DOMAIN_EXPECTED_MX).
	MXHosts []string
	// PublicIPs are the server's public addresses (optional).
	PublicIPs []netip.Addr
	// Timeout bounds the whole check of one domain.
	Timeout time.Duration
}

// Checker runs DNS checks.
type Checker struct {
	r   Resolver
	cfg Config
}

// NewChecker returns a checker.
func NewChecker(r Resolver, cfg Config) *Checker {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	for i, h := range cfg.MXHosts {
		cfg.MXHosts[i] = canon(h)
	}
	return &Checker{r: r, cfg: cfg}
}

func canon(host string) string { return strings.TrimSuffix(strings.ToLower(host), ".") }

func temporary(err error) bool {
	var de *net.DNSError
	return !errors.As(err, &de) || !de.IsNotFound
}

const maxHostsChecked = 5

// Check verifies one domain. name must already be normalised.
func (c *Checker) Check(ctx context.Context, name string) Report {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	rep := Report{Domain: name}
	add := func(l Level, check, format string, args ...any) {
		rep.Findings = append(rep.Findings, Finding{Level: l, Check: check, Message: fmt.Sprintf(format, args...)})
	}

	targets := c.checkMX(ctx, name, add)
	for _, host := range targets {
		c.checkAddresses(ctx, host, add)
	}
	c.checkPolicyRecord(ctx, name, "spf", "v=spf1",
		"No SPF record. SPF is not needed to receive mail; for a receive-only domain, publishing \"v=spf1 -all\" stops others sending mail that claims to come from it.",
		add)
	c.checkPolicyRecord(ctx, "_dmarc."+name, "dmarc", "v=dmarc1",
		"No DMARC record. DMARC is not needed to receive mail; for a receive-only domain, \"v=DMARC1; p=reject\" at _dmarc."+name+" tells receivers to reject spoofed mail from it.",
		add)

	rep.Status = domain.HealthHealthy
	for _, f := range rep.Findings {
		switch f.Level {
		case LevelFail:
			rep.Status = domain.HealthFailing
		case LevelWarn:
			if rep.Status != domain.HealthFailing {
				rep.Status = domain.HealthDegraded
			}
		}
	}
	return rep
}

type addFunc func(l Level, check, format string, args ...any)

// checkMX returns the MX hosts whose addresses should be checked.
func (c *Checker) checkMX(ctx context.Context, name string, add addFunc) []string {
	mxs, err := c.r.LookupMX(ctx, name)
	if err != nil {
		if temporary(err) {
			add(LevelWarn, "mx", "MX lookup for %s failed temporarily; will retry.", name)
			return nil
		}
		want := "<your MX hostname>"
		if len(c.cfg.MXHosts) > 0 {
			want = c.cfg.MXHosts[0]
		}
		add(LevelFail, "mx", "%s has no MX record (or does not exist). Add: %s. MX 10 %s.", name, name, want)
		return nil
	}
	sort.Slice(mxs, func(i, j int) bool { return mxs[i].Pref < mxs[j].Pref })
	if len(mxs) == 1 && (mxs[0].Host == "." || mxs[0].Host == "") {
		add(LevelFail, "mx", "%s publishes a null MX (RFC 7505), which refuses all mail. Replace it with an MX record for this server.", name)
		return nil
	}
	var listed []string
	for _, mx := range mxs {
		listed = append(listed, fmt.Sprintf("%s (priority %d)", canon(mx.Host), mx.Pref))
	}

	if len(c.cfg.MXHosts) == 0 {
		add(LevelInfo, "mx", "MX: %s. TEMPORA_DOMAIN_EXPECTED_MX is not set, so it is not verified that these hosts are this server.", strings.Join(listed, ", "))
		var hosts []string
		for _, mx := range mxs {
			if len(hosts) < maxHostsChecked {
				hosts = append(hosts, canon(mx.Host))
			}
		}
		return hosts
	}

	var ours, others []string
	for _, mx := range mxs {
		h := canon(mx.Host)
		if slices.Contains(c.cfg.MXHosts, h) {
			ours = append(ours, h)
		} else {
			others = append(others, fmt.Sprintf("%s (priority %d)", h, mx.Pref))
		}
	}
	switch {
	case len(ours) == 0:
		add(LevelFail, "mx", "MX points to %s, not this server (%s). Mail for %s will not arrive here.",
			strings.Join(listed, ", "), strings.Join(c.cfg.MXHosts, ", "), name)
		return nil
	case len(others) > 0:
		add(LevelWarn, "mx", "MX also lists %s, which is not this server; senders may deliver some mail there.", strings.Join(others, ", "))
		if !slices.Contains(c.cfg.MXHosts, canon(mxs[0].Host)) {
			add(LevelWarn, "mx", "%s has a lower priority number than this server, so senders try it first.", canon(mxs[0].Host))
		}
	default:
		add(LevelOK, "mx", "MX: %s.", strings.Join(listed, ", "))
	}
	if len(ours) > maxHostsChecked {
		ours = ours[:maxHostsChecked]
	}
	return slices.Compact(ours)
}

func (c *Checker) checkAddresses(ctx context.Context, host string, add addFunc) {
	addrs, err := c.r.LookupIPAddr(ctx, host)
	if err != nil {
		if temporary(err) {
			add(LevelWarn, "address", "Address lookup for MX host %s failed temporarily; will retry.", host)
		} else {
			add(LevelFail, "address", "MX host %s has no A or AAAA record. Add one pointing at this server's public IP.", host)
		}
		return
	}
	var got []string
	match := len(c.cfg.PublicIPs) == 0
	for _, a := range addrs {
		ip, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		got = append(got, ip.String())
		if slices.Contains(c.cfg.PublicIPs, ip) {
			match = true
		}
	}
	if !match {
		want := make([]string, len(c.cfg.PublicIPs))
		for i, ip := range c.cfg.PublicIPs {
			want[i] = ip.String()
		}
		add(LevelFail, "address", "MX host %s resolves to %s, not this server (%s).", host, strings.Join(got, ", "), strings.Join(want, ", "))
		return
	}
	add(LevelOK, "address", "MX host %s resolves to %s.", host, strings.Join(got, ", "))
}

func (c *Checker) checkPolicyRecord(ctx context.Context, name, check, prefix, missing string, add addFunc) {
	txts, err := c.r.LookupTXT(ctx, name)
	if err != nil && temporary(err) {
		add(LevelInfo, check, "%s lookup failed temporarily.", strings.ToUpper(check))
		return
	}
	for _, t := range txts {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t)), prefix) {
			add(LevelInfo, check, "%s record: %q.", strings.ToUpper(check), t)
			return
		}
	}
	add(LevelInfo, check, "%s", missing)
}
