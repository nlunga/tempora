package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // G505: TOTP (RFC 6238) is defined over HMAC-SHA1
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"
	"github.com/nlunga/tempora/internal/api/alerts"
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/backup"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/domainhealth"
	"github.com/nlunga/tempora/internal/api/monitor"
	"github.com/nlunga/tempora/internal/platform/logring"
	"github.com/nlunga/tempora/internal/platform/metrics"
)

// totp computes an RFC 6238 code independently of the admin package.
func totp(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(now.Unix()/30)) //nolint:gosec // G115: positive test time
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

type fakeHealth struct{}

func (fakeHealth) Check(_ context.Context, name string) domainhealth.Report {
	return domainhealth.Report{Domain: name, Status: domain.HealthDegraded,
		Findings: []domainhealth.Finding{{Level: domainhealth.LevelWarn, Check: "spf", Message: "No SPF record"}}}
}

type adminServer struct {
	*server
	accounts *admin.Service
	logs     *logring.Ring
}

func newAdminServer(t *testing.T, networks ...netip.Prefix) *adminServer {
	t.Helper()
	s := newServer(t, true, testLimits())
	log := audit.New(s.env.Store).WithClock(s.env.Clock.Now)
	accounts, err := admin.New(s.env.Store, log, admin.DefaultConfig, strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	accounts.WithClock(s.env.Clock.Now)
	ctx := context.Background()
	for _, u := range []struct{ name, role string }{{"root", admin.RoleAdmin}, {"watcher", admin.RoleViewer}} {
		if _, err := accounts.CreateUser(ctx, "test", u.name, "correct horse battery", u.role); err != nil {
			t.Fatal(err)
		}
	}
	domains := domain.NewAdmin(s.env.Domains, log)
	metricsReg := NewMetrics(metrics.New())
	backups := backup.New(s.env.DB, s.env.Store, log, backup.Config{Dir: filepath.Join(t.TempDir(), "b"), Interval: 24 * time.Hour, Keep: 3},
		slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(s.env.Clock.Now)
	mon := monitor.New(monitor.Sources{Version: "test", Counts: s.env.Store.OperationalCounts, DB: s.env.DB,
		DataDir: t.TempDir(), Traffic: metricsReg.Snapshot, Domains: domains.List, Backup: backups.Status,
		Generation: s.env.Settings.GenerationEnabled, Now: s.env.Clock.Now})
	ring := logring.New(10)
	s.deps.Metrics = metricsReg
	s.deps.Admin = &AdminDeps{Accounts: accounts, Domains: domains, Health: fakeHealth{}, HealthStore: s.env.Store,
		Settings: s.env.Settings, Audit: log, Monitor: mon,
		Alerts:  alerts.New(alerts.Thresholds{QueueDepth: 10, DiskFreePercent: 1, ErrorRatePercent: 50, SMTPRejectRatio: 90, BackupMaxAge: time.Hour, AuthFailures: 1000}, "", slog.New(slog.NewTextHandler(io.Discard, nil))),
		Backups: backups, Logs: ring, Networks: networks, LoginPerMinute: 5,
		Fixed: map[string]any{"max_message_bytes": 1 << 20}}
	s.handler = Public(s.deps)
	return &adminServer{server: s, accounts: accounts, logs: ring}
}

func (s *adminServer) signIn(t *testing.T, ip, user string) *browser {
	t.Helper()
	b := s.browser(ip)
	expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": user, "password": "correct horse battery"}), 200, "")
	return b
}

func TestAdminAuthentication(t *testing.T) {
	s := newAdminServer(t)
	b := s.browser("203.0.113.1")
	expect(t, b.do(t, "GET", "/api/v1/admin/overview", nil), 401, "unauthenticated")
	expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "wrong password!!"}), 401, "invalid_credentials")
	expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "nobody", "password": "wrong password!!"}), 401, "invalid_credentials")

	r := b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "correct horse battery"})
	expect(t, r, 200, "")
	var cookie *http.Cookie
	for _, c := range r.Result().Cookies() {
		if c.Name == "__Host-tmadmin" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("session cookie = %+v", cookie)
	}
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Error("admin responses must not be cached")
	}
	if d := b.do(t, "GET", "/api/v1/admin/session", nil).data(); d["username"] != "root" || d["role"] != "admin" {
		t.Fatalf("me = %v", d)
	}
	// The admin cookie is never mistaken for a mailbox credential.
	if d := b.do(t, "GET", "/api/v1/addresses", nil).data(); len(d["addresses"].([]any)) != 0 {
		t.Fatalf("addresses = %v", d)
	}
	// CSRF protection applies to admin mutations.
	noHeader := func(r *http.Request) { r.Header.Del(CSRFHeader) }
	expect(t, b.do(t, "DELETE", "/api/v1/admin/session", nil, noHeader), 403, "csrf_rejected")
	crossSite := func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/mailbox", map[string]bool{"generation_enabled": false}, crossSite), 403, "csrf_rejected")

	expect(t, b.do(t, "DELETE", "/api/v1/admin/session", nil), 204, "")
	expect(t, b.do(t, "GET", "/api/v1/admin/overview", nil), 401, "unauthenticated")

	// Idle sessions expire.
	b = s.signIn(t, "203.0.113.1", "root")
	s.env.Clock.Advance(admin.DefaultConfig.IdleTimeout + time.Minute)
	expect(t, b.do(t, "GET", "/api/v1/admin/overview", nil), 401, "unauthenticated")
}

func TestAdminLoginRateLimitAndLockout(t *testing.T) {
	s := newAdminServer(t)
	b := s.browser("203.0.113.7")
	for range 5 {
		expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "wrong password!!"}), 401, "invalid_credentials")
	}
	// Per-client limit (5/min in the test configuration).
	expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "correct horse battery"}), 429, "rate_limited")
	// From another client the account is now locked, with the same answer.
	other := s.browser("198.51.100.7")
	expect(t, other.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "correct horse battery"}), 401, "invalid_credentials")
	if d := s.deps.Metrics.Snapshot(); d.AdminLogins["failure"].Total != 6 || d.RateLimited[limiterAdmin].Total != 1 {
		t.Fatalf("metrics = %+v", d)
	}
}

func TestAdminMFA(t *testing.T) {
	s := newAdminServer(t)
	secret, _, err := s.accounts.EnableMFA(context.Background(), "test", "root", "Tempora")
	if err != nil {
		t.Fatal(err)
	}
	b := s.browser("203.0.113.1")
	expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "correct horse battery"}), 401, "mfa_required")
	code := totp(t, secret, s.env.Clock.Now())
	expect(t, b.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "correct horse battery", "code": code}), 200, "")
	if d := b.do(t, "GET", "/api/v1/admin/session", nil).data(); d["mfa_enabled"] != true {
		t.Fatalf("me = %v", d)
	}
}

func TestAdminNetworkAllowlist(t *testing.T) {
	s := newAdminServer(t, netip.MustParsePrefix("192.0.2.0/24"))
	outside := s.browser("203.0.113.1")
	expect(t, outside.do(t, "POST", "/api/v1/admin/session", map[string]string{"username": "root", "password": "correct horse battery"}), 404, "not_found")
	expect(t, outside.do(t, "GET", "/api/v1/admin/overview", nil), 404, "not_found")
	s.signIn(t, "192.0.2.10", "root")
	// The public API is unaffected.
	outside.create(t)
}

func TestAdminViewerIsReadOnly(t *testing.T) {
	s := newAdminServer(t)
	b := s.signIn(t, "203.0.113.1", "watcher")
	expect(t, b.do(t, "GET", "/api/v1/admin/overview", nil), 200, "")
	expect(t, b.do(t, "GET", "/api/v1/admin/domains", nil), 200, "")
	expect(t, b.do(t, "GET", "/api/v1/admin/settings", nil), 200, "")
	expect(t, b.do(t, "GET", "/api/v1/admin/audit", nil), 200, "")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/mailbox", map[string]bool{"generation_enabled": false}), 403, "forbidden")
	expect(t, b.do(t, "POST", "/api/v1/admin/domains", map[string]string{"name": "new.test"}), 403, "forbidden")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/domains/alpha.test", map[string]string{"status": "disabled"}), 403, "forbidden")
	expect(t, b.do(t, "POST", "/api/v1/admin/backups", nil), 403, "forbidden")
}

func TestAdminDomainsSettingsAndAudit(t *testing.T) {
	s := newAdminServer(t)
	b := s.signIn(t, "203.0.113.1", "root")
	visitor := s.browser("198.51.100.1")

	r := b.do(t, "POST", "/api/v1/admin/domains", map[string]any{"name": "New.Test", "weight": 5, "user_selectable": false})
	expect(t, r, 201, "")
	if d := r.data(); d["name"] != "new.test" || d["weight"] != float64(5) || d["user_selectable"] != false {
		t.Fatalf("added = %v", d)
	}
	expect(t, b.do(t, "POST", "/api/v1/admin/domains", map[string]any{"name": "new.test"}), 409, "domain_exists")
	expect(t, b.do(t, "POST", "/api/v1/admin/domains", map[string]any{"name": "not a domain"}), 422, "invalid_domain")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/domains/new.test", map[string]any{"weight": 99999}), 422, "invalid_domain")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/domains/missing.test", map[string]any{"weight": 1}), 404, "domain_not_found")

	// Disabling a domain takes effect for visitors immediately.
	expect(t, b.do(t, "PATCH", "/api/v1/admin/domains/beta.test", map[string]any{"status": "disabled"}), 200, "")
	expect(t, visitor.do(t, "POST", "/api/v1/addresses", map[string]string{"domain": "beta.test"}), 422, "domain_unavailable")

	chk := b.do(t, "POST", "/api/v1/admin/domains/alpha.test/check", nil)
	expect(t, chk, 200, "")
	if chk.data()["status"] != domain.HealthDegraded {
		t.Fatalf("check = %v", chk.data())
	}
	detail := b.do(t, "GET", "/api/v1/admin/domains/alpha.test", nil).data()
	if detail["domain"].(map[string]any)["health"] != domain.HealthDegraded || len(detail["history"].([]any)) != 1 {
		t.Fatalf("detail = %v", detail)
	}
	expect(t, b.do(t, "DELETE", "/api/v1/admin/domains/new.test", nil), 204, "")

	// Generation switch and limits apply to the public API at once.
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/mailbox", map[string]any{"generation_enabled": false}), 200, "")
	expect(t, visitor.do(t, "POST", "/api/v1/addresses", nil), 503, "generation_disabled")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/mailbox", map[string]any{"lifetime_seconds": 10}), 422, "invalid_settings")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/mailbox", map[string]any{"lifetime_seconds": int64(1) << 62}), 422, "invalid_settings")
	r = b.do(t, "PATCH", "/api/v1/admin/settings/mailbox", map[string]any{"generation_enabled": true, "lifetime_seconds": 3600, "max_per_client": 2})
	expect(t, r, 200, "")
	if r.data()["lifetime_seconds"] != float64(3600) {
		t.Fatalf("settings = %v", r.data())
	}
	visitor.create(t)
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/domains", map[string]any{"strategy": "bogus"}), 422, "invalid_settings")
	expect(t, b.do(t, "PATCH", "/api/v1/admin/settings/domains", map[string]any{"user_selection": false}), 200, "")
	got := b.do(t, "GET", "/api/v1/admin/settings", nil).data()
	if got["mailbox"].(map[string]any)["max_per_client"] != float64(2) || got["domains"].(map[string]any)["user_selection"] != false ||
		got["mailbox_defaults"].(map[string]any)["lifetime_seconds"] != float64(7200) {
		t.Fatalf("settings = %v", got)
	}
	expect(t, b.do(t, "DELETE", "/api/v1/admin/settings/mailbox", nil), 200, "")

	// Every change above is in the audit log under the admin's name, newest
	// first, and pages with a cursor.
	page := b.do(t, "GET", "/api/v1/admin/audit?actor=root&limit=3", nil).data()
	events := page["events"].([]any)
	if len(events) != 3 || page["next_cursor"] == "" {
		t.Fatalf("page = %v", page)
	}
	for i := 1; i < len(events); i++ {
		if events[i-1].(map[string]any)["created_at"].(string) < events[i].(map[string]any)["created_at"].(string) {
			t.Fatalf("not newest first: %v", events)
		}
	}
	actions := map[string]bool{}
	cursor := ""
	for {
		q := "/api/v1/admin/audit?actor=root&limit=3"
		if cursor != "" {
			q += "&before=" + cursor
		}
		p := b.do(t, "GET", q, nil).data()
		for _, e := range p["events"].([]any) {
			actions[e.(map[string]any)["action"].(string)] = true
		}
		if cursor, _ = p["next_cursor"].(string); cursor == "" {
			break
		}
	}
	for _, want := range []string{"admin.login", "domain.add", "domain.disable", "domain.remove", "settings.generation.disable",
		"settings.mailbox.update", "settings.domains.update", "settings.mailbox.reset"} {
		if !actions[want] {
			t.Errorf("audit missing %s (have %v)", want, actions)
		}
	}
	expect(t, b.do(t, "GET", "/api/v1/admin/audit?before=nope", nil), 400, "invalid_cursor")
	expect(t, b.do(t, "GET", "/api/v1/admin/audit?limit=0", nil), 400, "invalid_limit")
	if d := b.do(t, "GET", "/api/v1/admin/audit?action=domain.", nil).data(); len(d["events"].([]any)) != 3 {
		t.Fatalf("action filter = %v", d)
	}
}

func TestAdminOverviewLogsAndBackup(t *testing.T) {
	s := newAdminServer(t)
	b := s.signIn(t, "203.0.113.1", "root")
	visitor := s.browser("198.51.100.1")
	id := visitor.create(t)
	s.env.AddMessage(t, id, "Top secret subject")
	expect(t, s.browser("198.51.100.2").do(t, "GET", "/api/v1/inbox/"+id, nil), 404, "mailbox_not_found")
	slog.New(logring.Wrap(slog.NewTextHandler(io.Discard, nil), s.logs, slog.LevelWarn)).Warn("disk is getting full", "free_percent", 9)

	r := b.do(t, "POST", "/api/v1/admin/backups", nil)
	expect(t, r, 200, "")
	if r.data()["last_success"] == nil || r.data()["files"] != float64(1) {
		t.Fatalf("backup = %v", r.data())
	}

	ov := b.do(t, "GET", "/api/v1/admin/overview", nil)
	expect(t, ov, 200, "")
	o := ov.data()["overview"].(map[string]any)
	vol := o["volume"].(map[string]any)
	traffic := o["traffic"].(map[string]any)
	if vol["active_mailboxes"] != float64(1) || vol["messages"] != float64(1) ||
		traffic["mailbox_auth_failures"].(map[string]any)["total"] != float64(1) ||
		traffic["mailboxes_created"].(map[string]any)["total"] != float64(1) ||
		o["backup"].(map[string]any)["last_file"] == "" {
		t.Fatalf("overview = %v", o)
	}
	body := ov.Body.String() + b.do(t, "GET", "/api/v1/admin/logs", nil).Body.String()
	for _, leak := range []string{"Top secret subject", id, "198.51.100", "correct horse"} {
		if strings.Contains(body, leak) {
			t.Errorf("admin output leaks %q", leak)
		}
	}
	logs := b.do(t, "GET", "/api/v1/admin/logs", nil).data()
	if api := logs["api"].([]any); len(api) != 1 || api[0].(map[string]any)["message"] != "disk is getting full" {
		t.Fatalf("logs = %v", logs)
	}
}
