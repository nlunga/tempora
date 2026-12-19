package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/attachments"
	"github.com/nlunga/tempora/internal/api/events"
	"github.com/nlunga/tempora/internal/api/ingest"
	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/api/preview"
	"github.com/nlunga/tempora/internal/api/settings"
	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/clientip"
	"github.com/nlunga/tempora/internal/platform/ids"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

var token = strings.Repeat("t", 40)

type fakeCheck struct {
	name string
	err  error
}

func (f fakeCheck) Name() string                  { return f.name }
func (f fakeCheck) Check(_ context.Context) error { return f.err }

func testLimits() Limits {
	return Limits{CreatePerHour: 1000, CreateBurst: 1000, APIPerMinute: 10000,
		AuthFailuresPerMinute: 1000, MaxTrackedClients: 1000}
}

type server struct {
	env      *apitest.Env
	handler  http.Handler
	internal http.Handler
	files    *attachments.Store
	filesDir string
	events   *events.Broker
	deps     Deps
}

// testIngestLimits are small so limit tests stay fast.
var testIngestLimits = ingest.Limits{MaxMessageBytes: 1 << 20, MaxAttachmentBytes: 64 << 10, MaxAttachments: 3,
	MaxTextBytes: contract.MaxTextBodyBytes, MaxHTMLBytes: contract.MaxHTMLBodyBytes}

func newServer(t *testing.T, secure bool, limits Limits, checks ...ReadinessChecker) *server {
	t.Helper()
	env := apitest.New(t)
	resolver, _ := clientip.New(clientip.DefaultTrusted)
	filesDir := t.TempDir()
	files, err := attachments.New(filesDir)
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), InternalToken: token, Checks: checks,
		Mailboxes: env.Mailboxes, Domains: env.Domains, Messages: env.Store, ClientIP: resolver,
		SecureCookie: secure, Limits: limits, Runtime: env.Settings, Now: env.Clock.Now,
		Attachments: files, Ingest: ingest.New(env.Store, files, testIngestLimits).WithClock(env.Clock.Now),
		Events:   events.New(events.Limits{MaxSubscribers: 10, MaxPerClient: 2, MailboxesPerSub: 10, SubscriberBacklog: 8}),
		Previews: preview.NewTickets(100, env.Clock.Now), PreviewOrigin: "https://preview.test",
	}
	return &server{env: env, handler: Public(deps), internal: Internal(deps), files: files, filesDir: filesDir,
		events: deps.Events, deps: deps}
}

// browser simulates a user agent: it stores cookies from Set-Cookie and
// sends them back, and always adds the CSRF header like the real frontend.
type browser struct {
	s       *server
	ip      string
	cookies map[string]*http.Cookie
}

func (s *server) browser(ip string) *browser {
	return &browser{s: s, ip: ip, cookies: map[string]*http.Cookie{}}
}

type resp struct {
	*httptest.ResponseRecorder
	t *testing.T
}

func (r resp) json() map[string]any {
	r.t.Helper()
	var v map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &v); err != nil {
		r.t.Fatalf("invalid JSON %q: %v", r.Body.String(), err)
	}
	return v
}

func (r resp) data() map[string]any {
	r.t.Helper()
	d, _ := r.json()["data"].(map[string]any)
	return d
}

func (r resp) errCode() string {
	r.t.Helper()
	e, _ := r.json()["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func (b *browser) do(t *testing.T, method, path string, body any, mutate ...func(*http.Request)) resp {
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		buf, _ := json.Marshal(body)
		rd = bytes.NewReader(buf)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = b.ip + ":4444"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set(CSRFHeader, "1")
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	for _, m := range mutate {
		m(r)
	}
	rr := httptest.NewRecorder()
	b.s.handler.ServeHTTP(rr, r)
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = &http.Cookie{Name: c.Name, Value: c.Value}
		}
	}
	return resp{rr, t}
}

func (b *browser) create(t *testing.T) string {
	t.Helper()
	r := b.do(t, "POST", "/api/v1/addresses", nil)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Body.String())
	}
	return r.data()["id"].(string)
}

func expect(t *testing.T, r resp, status int, code string) {
	t.Helper()
	if r.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", r.Code, status, r.Body.String())
	}
	if code != "" && r.errCode() != code {
		t.Fatalf("error code = %q, want %q", r.errCode(), code)
	}
}

// ---- health / readiness / internal --------------------------------------

func TestHealthAndReadiness(t *testing.T) {
	s := newServer(t, false, testLimits(), fakeCheck{"database", nil}, fakeCheck{"migrations", errors.New("secret internal detail")})
	b := s.browser("203.0.113.1")
	expect(t, b.do(t, "GET", "/api/v1/health", nil), 200, "")
	r := b.do(t, "GET", "/api/v1/ready", nil)
	expect(t, r, 503, "")
	if strings.Contains(r.Body.String(), "secret internal detail") {
		t.Error("readiness leaked error details")
	}
	checks := r.data()["checks"].(map[string]any)
	if checks["database"] != "ok" || checks["migrations"] != "fail" {
		t.Errorf("checks = %v", checks)
	}
	expect(t, b.do(t, "GET", "/api/v1/nope", nil), 404, "not_found")
}

func TestInternalAPI(t *testing.T) {
	d := Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), InternalToken: token}
	h := Internal(d)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", contract.PathHealth, nil))
	if rr.Code != 401 {
		t.Fatalf("unauthenticated internal = %d", rr.Code)
	}
	r := httptest.NewRequest("GET", contract.PathHealth, nil)
	svcauth.Sign(r, token, "test")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	if rr.Code != 200 {
		t.Fatalf("authenticated internal = %d", rr.Code)
	}
	// And internal paths are not served by the public handler.
	s := newServer(t, false, testLimits())
	pr := httptest.NewRequest("GET", contract.PathHealth, nil)
	svcauth.Sign(pr, token, "test")
	rr = httptest.NewRecorder()
	s.handler.ServeHTTP(rr, pr)
	if rr.Code != 404 {
		t.Fatalf("internal path on public handler = %d", rr.Code)
	}
}

// ---- mailbox lifecycle ----------------------------------------------------

func TestAddressLifecycle(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")

	r := b.do(t, "POST", "/api/v1/addresses", nil)
	expect(t, r, 201, "")
	d := r.data()
	id := d["id"].(string)
	if !strings.HasSuffix(d["address"].(string), "@"+d["domain"].(string)) {
		t.Fatalf("address %v", d)
	}
	if d["extensions_remaining"].(float64) != 3 {
		t.Fatalf("extensions_remaining = %v", d["extensions_remaining"])
	}
	if b.cookies["tm_"+id] == nil {
		t.Fatal("credential cookie not set")
	}
	if strings.Contains(r.Body.String(), b.cookies["tm_"+id].Value) {
		t.Fatal("access token leaked in response body")
	}

	expect(t, b.do(t, "GET", "/api/v1/addresses/"+id, nil), 200, "")
	list := b.do(t, "GET", "/api/v1/addresses", nil).data()
	if n := len(list["addresses"].([]any)); n != 1 {
		t.Fatalf("list has %d addresses", n)
	}

	before := d["expires_at"].(string)
	r = b.do(t, "POST", "/api/v1/addresses/"+id+"/refresh", nil)
	expect(t, r, 200, "")
	if r.data()["expires_at"].(string) <= before {
		t.Fatal("refresh did not extend expiry")
	}

	inbox := b.do(t, "GET", "/api/v1/inbox/"+id, nil)
	expect(t, inbox, 200, "")
	if inbox.data()["total"].(float64) != 0 || len(inbox.data()["messages"].([]any)) != 0 {
		t.Fatalf("new inbox not empty: %v", inbox.data())
	}

	expect(t, b.do(t, "DELETE", "/api/v1/addresses/"+id, nil), 204, "")
	if b.cookies["tm_"+id] != nil {
		t.Fatal("cookie not cleared on delete")
	}
	expect(t, b.do(t, "GET", "/api/v1/addresses/"+id, nil), 404, "mailbox_not_found")
}

func TestSecureCookieAttributes(t *testing.T) {
	s := newServer(t, true, testLimits())
	r := s.browser("203.0.113.1").do(t, "POST", "/api/v1/addresses", nil)
	expect(t, r, 201, "")
	raw := r.Header().Get("Set-Cookie")
	for _, want := range []string{"__Host-tm_" + r.data()["id"].(string) + "=", "Path=/", "HttpOnly", "Secure", "SameSite=Strict", "Max-Age=7200"} {
		if !strings.Contains(raw, want) {
			t.Errorf("Set-Cookie %q missing %q", raw, want)
		}
	}
	if strings.Contains(strings.ToLower(raw), "domain=") {
		t.Errorf("__Host- cookie must not set Domain: %q", raw)
	}
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Error("credential-bearing response must not be cached")
	}
}

// ---- authorization: the critical isolation tests --------------------------

func TestCrossMailboxAccessIsDenied(t *testing.T) {
	s := newServer(t, false, testLimits())
	alice, bob := s.browser("203.0.113.1"), s.browser("198.51.100.2")
	aliceBox := alice.create(t)
	bobBox := bob.create(t)
	bobMsg := s.env.AddMessage(t, bobBox, "Bob's secret")
	aliceMsg := s.env.AddMessage(t, aliceBox, "Alice's own")

	cases := []struct{ method, path string }{
		{"GET", "/api/v1/addresses/" + bobBox},
		{"POST", "/api/v1/addresses/" + bobBox + "/refresh"},
		{"DELETE", "/api/v1/addresses/" + bobBox},
		{"GET", "/api/v1/inbox/" + bobBox},
		{"DELETE", "/api/v1/inbox/" + bobBox},
		{"GET", "/api/v1/messages/" + bobMsg},
		{"DELETE", "/api/v1/messages/" + bobMsg},
	}
	attacks := map[string]func(*http.Request){
		"alice's own cookies": func(*http.Request) {},
		"no cookies": func(r *http.Request) {
			r.Header.Del("Cookie")
		},
		"alice's token under bob's cookie name": func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "tm_" + bobBox, Value: alice.cookies["tm_"+aliceBox].Value})
		},
		"forged random token": func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "tm_" + bobBox, Value: ids.Token()})
		},
	}
	for attackName, mutate := range attacks {
		for _, c := range cases {
			t.Run(attackName+" "+c.method+" "+c.path, func(t *testing.T) {
				var body any
				if c.method == "POST" {
					body = map[string]any{}
				}
				r := alice.do(t, c.method, c.path, body, mutate)
				if r.Code != 404 {
					t.Fatalf("status = %d, want 404 (body %s)", r.Code, r.Body.String())
				}
				if strings.Contains(r.Body.String(), "Bob's secret") {
					t.Fatal("leaked Bob's message")
				}
			})
		}
	}

	// Bulk delete through Alice's own mailbox must not touch Bob's message.
	r := alice.do(t, "POST", "/api/v1/inbox/"+aliceBox+"/delete", map[string]any{"message_ids": []string{bobMsg}})
	expect(t, r, 200, "")
	if r.data()["deleted"].(float64) != 0 {
		t.Fatal("bulk delete removed another mailbox's message")
	}

	// Bob's data is intact and Bob still has access.
	expect(t, bob.do(t, "GET", "/api/v1/messages/"+bobMsg, nil), 200, "")
	if n := bob.do(t, "GET", "/api/v1/inbox/"+bobBox, nil).data()["total"].(float64); n != 1 {
		t.Fatalf("bob's inbox has %v messages", n)
	}
	// Bob cannot read Alice's message either.
	expect(t, bob.do(t, "GET", "/api/v1/messages/"+aliceMsg, nil), 404, "message_not_found")
}

func TestMessageNotFoundIsIndistinguishable(t *testing.T) {
	s := newServer(t, false, testLimits())
	alice, bob := s.browser("203.0.113.1"), s.browser("198.51.100.2")
	alice.create(t)
	bobBox := bob.create(t)
	bobMsg := s.env.AddMessage(t, bobBox, "x")
	exists := alice.do(t, "GET", "/api/v1/messages/"+bobMsg, nil)
	missing := alice.do(t, "GET", "/api/v1/messages/"+ids.New(), nil)
	garbage := alice.do(t, "GET", "/api/v1/messages/..%2f..%2fetc", nil)
	for _, r := range []resp{exists, missing} {
		expect(t, r, 404, "message_not_found")
	}
	if garbage.Code != 404 {
		t.Fatalf("garbage id = %d", garbage.Code)
	}
}

func TestExpiredMailboxAccess(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	msg := s.env.AddMessage(t, id, "hello")
	held := *b.cookies["tm_"+id]
	s.env.Clock.Advance(2 * time.Hour)

	expect(t, b.do(t, "GET", "/api/v1/messages/"+msg, nil), 410, "mailbox_expired")
	b.cookies["tm_"+id] = &held
	expect(t, b.do(t, "GET", "/api/v1/inbox/"+id, nil), 410, "mailbox_expired")
	b.cookies["tm_"+id] = &held
	expect(t, b.do(t, "POST", "/api/v1/addresses/"+id+"/refresh", nil), 410, "mailbox_expired")
	b.cookies["tm_"+id] = &held
	r := b.do(t, "GET", "/api/v1/addresses/"+id, nil)
	expect(t, r, 410, "mailbox_expired")
	if b.cookies["tm_"+id] != nil {
		t.Fatal("expired credential cookie not cleared")
	}
	// Expired mailboxes do not count towards the per-client limit.
	b.cookies["tm_"+id] = &held
	if list := b.do(t, "GET", "/api/v1/addresses", nil).data(); len(list["addresses"].([]any)) != 0 {
		t.Fatal("expired mailbox listed as active")
	}
}

// ---- abuse prevention -----------------------------------------------------

func TestCSRFProtection(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)

	noHeader := func(r *http.Request) { r.Header.Del(CSRFHeader) }
	foreign := func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }
	crossSite := func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }
	sameOrigin := func(r *http.Request) {
		r.Header.Set("Origin", "http://example.com")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	for name, m := range map[string]func(*http.Request){"missing header": noHeader, "foreign origin": foreign, "cross-site fetch": crossSite} {
		t.Run(name, func(t *testing.T) {
			expect(t, b.do(t, "DELETE", "/api/v1/addresses/"+id, nil, m), 403, "csrf_rejected")
			expect(t, b.do(t, "POST", "/api/v1/addresses", nil, m), 403, "csrf_rejected")
		})
	}
	// Safe methods are unaffected; same-origin unsafe requests pass.
	expect(t, b.do(t, "GET", "/api/v1/addresses/"+id, nil, noHeader), 200, "")
	expect(t, b.do(t, "POST", "/api/v1/addresses/"+id+"/refresh", nil, sameOrigin), 200, "")
}

func TestCreateRateLimit(t *testing.T) {
	l := testLimits()
	l.CreatePerHour, l.CreateBurst = 2, 2
	s := newServer(t, false, l)
	s.setMailboxes(t, settings.MailboxUpdate{MaxPerClient: ptr(20)})
	b := s.browser("203.0.113.1")
	b.create(t)
	b.create(t)
	r := b.do(t, "POST", "/api/v1/addresses", nil)
	expect(t, r, 429, "rate_limited")
	if r.Header().Get("Retry-After") == "" {
		t.Fatal("Retry-After missing")
	}
	// Spoofed X-Forwarded-For from an untrusted peer does not bypass the limit.
	spoof := func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.0.2.77") }
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil, spoof), 429, "rate_limited")
	// A different client is unaffected.
	s.browser("198.51.100.9").create(t)
}

func TestRateLimitBehindTrustedProxy(t *testing.T) {
	l := testLimits()
	l.CreatePerHour, l.CreateBurst = 1, 1
	s := newServer(t, false, l)
	proxy := s.browser("172.18.0.5") // Caddy on the Docker network
	via := func(ip string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("X-Forwarded-For", ip) }
	}
	expect(t, proxy.do(t, "POST", "/api/v1/addresses", nil, via("203.0.113.1")), 201, "")
	expect(t, proxy.do(t, "POST", "/api/v1/addresses", nil, via("203.0.113.1")), 429, "rate_limited")
	expect(t, proxy.do(t, "POST", "/api/v1/addresses", nil, via("203.0.113.2")), 201, "")
}

func TestIPv6PrefixRotationDoesNotBypassCreateLimit(t *testing.T) {
	l := testLimits()
	l.CreatePerHour, l.CreateBurst = 1, 1
	s := newServer(t, false, l)
	created := 0
	// One subscriber rotating through /64s of the same /48.
	for i := 0; i < 64; i++ {
		b := s.browser(fmt.Sprintf("[2001:db8:7:%x::1]", i))
		if r := b.do(t, "POST", "/api/v1/addresses", nil); r.Code == 201 {
			created++
		}
	}
	if created != networkFactor {
		t.Fatalf("created %d addresses from one /48, want the network allowance %d", created, networkFactor)
	}
	// Another network is unaffected.
	s.browser("[2001:db8:8::1]").create(t)
}

func TestPerClientMailboxLimit(t *testing.T) {
	s := newServer(t, false, testLimits())
	s.setMailboxes(t, settings.MailboxUpdate{MaxPerClient: ptr(2)})
	b := s.browser("203.0.113.1")
	first := b.create(t)
	b.create(t)
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil), 409, "mailbox_limit_reached")
	if got := b.do(t, "GET", "/api/v1/addresses", nil).data()["max_allowed"]; got != float64(2) {
		t.Errorf("max_allowed = %v", got)
	}
	expect(t, b.do(t, "DELETE", "/api/v1/addresses/"+first, nil), 204, "")
	b.create(t)
	// Raising the limit at runtime applies to the next request.
	s.setMailboxes(t, settings.MailboxUpdate{MaxPerClient: ptr(3)})
	b.create(t)
}

func TestRuntimeLifetimePolicy(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	s.setMailboxes(t, settings.MailboxUpdate{Lifetime: ptr(30 * time.Minute), MaxLifetime: ptr(3 * time.Hour), MaxExtensions: ptr(1)})
	d := b.do(t, "POST", "/api/v1/addresses/"+id+"/refresh", nil).data()
	// Existing mailbox: 2h default + one 30 min step; cap now 3h; no extensions left.
	created, _ := time.Parse(time.RFC3339, d["created_at"].(string))
	expires, _ := time.Parse(time.RFC3339, d["expires_at"].(string))
	if expires.Sub(created) != 150*time.Minute || d["extensions_remaining"] != float64(0) {
		t.Fatalf("after extend: %v", d)
	}
	fresh := b.do(t, "POST", "/api/v1/addresses", nil).data()
	created, _ = time.Parse(time.RFC3339, fresh["created_at"].(string))
	expires, _ = time.Parse(time.RFC3339, fresh["expires_at"].(string))
	if expires.Sub(created) != 30*time.Minute {
		t.Fatalf("new mailbox lifetime = %v", expires.Sub(created))
	}
}

func TestAuthFailureLockout(t *testing.T) {
	l := testLimits()
	l.AuthFailuresPerMinute = 3
	s := newServer(t, false, l)
	attacker := s.browser("203.0.113.66")
	for i := 0; i < 3; i++ {
		expect(t, attacker.do(t, "GET", "/api/v1/inbox/"+ids.New(), nil), 404, "mailbox_not_found")
	}
	expect(t, attacker.do(t, "GET", "/api/v1/inbox/"+ids.New(), nil), 429, "rate_limited")
	expect(t, attacker.do(t, "GET", "/api/v1/messages/"+ids.New(), nil), 429, "rate_limited")
	// Other clients are unaffected.
	other := s.browser("198.51.100.1")
	id := other.create(t)
	expect(t, other.do(t, "GET", "/api/v1/inbox/"+id, nil), 200, "")
}

func TestGenerationKillSwitch(t *testing.T) {
	s := newServer(t, false, testLimits())
	s.setMailboxes(t, settings.MailboxUpdate{GenerationEnabled: ptr(false)})
	b := s.browser("203.0.113.1")
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil), 503, "generation_disabled")
	s.setMailboxes(t, settings.MailboxUpdate{GenerationEnabled: ptr(true)})
	b.create(t)
}

// ---- domains --------------------------------------------------------------

func TestDomainSelection(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	d := b.do(t, "GET", "/api/v1/domains", nil).data()
	if d["selection_enabled"] != true || len(d["domains"].([]any)) != 2 {
		t.Fatalf("domains = %v", d)
	}
	r := b.do(t, "POST", "/api/v1/addresses", map[string]string{"domain": "beta.test"})
	expect(t, r, 201, "")
	if r.data()["domain"] != "beta.test" {
		t.Fatalf("requested domain ignored: %v", r.data())
	}
	expect(t, b.do(t, "POST", "/api/v1/addresses", map[string]string{"domain": "unknown.test"}), 422, "domain_unavailable")

	s.env.Exec(t, `UPDATE email_domains SET status = 'disabled' WHERE name = 'beta.test'`)
	s.env.Exec(t, `UPDATE email_domains SET health_status = 'failing' WHERE name = 'alpha.test'`)
	expect(t, b.do(t, "POST", "/api/v1/addresses", map[string]string{"domain": "beta.test"}), 422, "domain_unavailable")
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil), 503, "no_domain_available")
	if d := b.do(t, "GET", "/api/v1/domains", nil).data(); len(d["domains"].([]any)) != 0 {
		t.Fatalf("unhealthy/disabled domains exposed: %v", d)
	}
	if strings.Contains(b.do(t, "GET", "/api/v1/domains", nil).Body.String(), "failing") {
		t.Fatal("public domain list exposes health details")
	}
}

// An administrator turning off user selection takes effect on the next
// request, without restarting the server.
func TestDomainSelectionSettingAppliesLive(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	off := false
	if _, err := s.env.Settings.UpdateDomainSettings(context.Background(), "ops",
		settings.DomainUpdate{UserSelection: &off}); err != nil {
		t.Fatal(err)
	}
	d := b.do(t, "GET", "/api/v1/domains", nil).data()
	if d["selection_enabled"] != false || len(d["domains"].([]any)) != 0 {
		t.Fatalf("domains = %v", d)
	}
	expect(t, b.do(t, "POST", "/api/v1/addresses", map[string]string{"domain": "beta.test"}), 422, "domain_unavailable")
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil), 201, "")
}

// ---- inbox and messages ---------------------------------------------------

func TestInboxAndMessages(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	var msgs []string
	for i := 0; i < 5; i++ {
		s.env.Clock.Advance(time.Second)
		msgs = append(msgs, s.env.AddMessage(t, id, "Message "+string(rune('A'+i))))
	}
	html := "<script>alert(1)</script><b>hi</b>"
	s.env.Clock.Advance(time.Second)
	htmlMsg, _, err := s.env.Store.InsertMessage(context.Background(), message.New{
		ID: ids.NewTimeOrdered(s.env.Clock.Now()), MailboxID: id, IngestKey: "html", ToAddress: "x@alpha.test",
		Subject: "HTML", HTMLBody: &html, ReceivedAt: s.env.Clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	page := b.do(t, "GET", "/api/v1/inbox/"+id+"?limit=4", nil).data()
	if len(page["messages"].([]any)) != 4 || page["next_cursor"] == nil || page["unread"].(float64) != 6 {
		t.Fatalf("page 1 = %v", page)
	}
	page2 := b.do(t, "GET", "/api/v1/inbox/"+id+"?limit=4&cursor="+page["next_cursor"].(string), nil).data()
	if len(page2["messages"].([]any)) != 2 || page2["next_cursor"] != nil {
		t.Fatalf("page 2 = %v", page2)
	}
	found := b.do(t, "GET", "/api/v1/inbox/"+id+"?q=message+c&sort=oldest", nil).data()["messages"].([]any)
	if len(found) != 1 {
		t.Fatalf("search found %d", len(found))
	}
	for _, bad := range []string{"limit=0", "limit=101", "limit=x", "sort=random", "cursor=***", "q=" + strings.Repeat("a", 201)} {
		expect(t, b.do(t, "GET", "/api/v1/inbox/"+id+"?"+bad, nil), 400, "invalid_parameter")
	}

	r := b.do(t, "GET", "/api/v1/messages/"+htmlMsg, nil)
	expect(t, r, 200, "")
	if r.data()["has_html"] != true || r.data()["is_read"] != true {
		t.Fatalf("message = %v", r.data())
	}
	if strings.Contains(r.Body.String(), "<script>") || strings.Contains(r.Body.String(), "<b>hi</b>") {
		t.Fatal("raw HTML body returned to the application origin")
	}
	if u := b.do(t, "GET", "/api/v1/inbox/"+id, nil).data()["unread"].(float64); u != 5 {
		t.Fatalf("unread after open = %v", u)
	}

	expect(t, b.do(t, "DELETE", "/api/v1/messages/"+msgs[0], nil), 204, "")
	expect(t, b.do(t, "GET", "/api/v1/messages/"+msgs[0], nil), 404, "message_not_found")
	r = b.do(t, "POST", "/api/v1/inbox/"+id+"/delete", map[string]any{"message_ids": msgs[1:3]})
	if r.data()["deleted"].(float64) != 2 {
		t.Fatalf("bulk deleted %v", r.data())
	}
	expect(t, b.do(t, "POST", "/api/v1/inbox/"+id+"/delete", map[string]any{"message_ids": []string{"bad"}}), 400, "invalid_parameter")
	expect(t, b.do(t, "POST", "/api/v1/inbox/"+id+"/delete", map[string]any{"message_ids": []string{}}), 400, "invalid_parameter")
	r = b.do(t, "DELETE", "/api/v1/inbox/"+id, nil)
	if r.data()["deleted"].(float64) != 3 {
		t.Fatalf("clear deleted %v", r.data())
	}
	expect(t, b.do(t, "GET", "/api/v1/addresses/"+id, nil), 200, "") // mailbox survives clearing
}

// ---- input validation -----------------------------------------------------

func TestMalformedRequests(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	raw := func(body, ctype string) func(*http.Request) {
		return func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(body))
			r.ContentLength = int64(len(body))
			r.Header.Set("Content-Type", ctype)
		}
	}
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil, raw("{not json", "application/json")), 400, "invalid_json")
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil, raw(`{"domain":"alpha.test","admin":true}`, "application/json")), 400, "invalid_json")
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil, raw(`{"domain":"a"}{"x":1}`, "application/json")), 400, "invalid_json")
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil, raw(`{"domain":"alpha.test"}`, "text/plain")), 415, "unsupported_media_type")
	big := `{"domain":"` + strings.Repeat("a", 20000) + `"}`
	expect(t, b.do(t, "POST", "/api/v1/addresses", nil, raw(big, "application/json")), 413, "body_too_large")
	for _, p := range []string{"/api/v1/addresses/short", "/api/v1/inbox/" + strings.Repeat("A", 26), "/api/v1/addresses/%27%20OR%201%3D1"} {
		expect(t, b.do(t, "GET", p, nil), 404, "mailbox_not_found")
	}
}

// TestRoutesAreDocumented fails when an endpoint is added without being
// described in api/openapi.yaml.
func TestRoutesAreDocumented(t *testing.T) {
	spec, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Split the spec into path blocks: "  /path:" followed by its methods.
	paths := map[string]string{}
	var current string
	for _, line := range strings.Split(string(spec), "\n") {
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":") {
			current = strings.TrimSuffix(strings.TrimSpace(line), ":")
			paths[current] = "\n"
			continue
		}
		if !strings.HasPrefix(line, "  ") && line != "" {
			current = ""
		}
		if current != "" {
			paths[current] += line + "\n"
		}
	}
	a := &api{}
	for _, rt := range append(a.routes(), (&adminAPI{api: a}).routes()...) {
		method, path, _ := strings.Cut(rt.pattern, " ")
		rel := strings.TrimPrefix(path, "/api/v1")
		block, ok := paths[rel]
		if !ok || !strings.Contains(block, "\n    "+strings.ToLower(method)+":") {
			t.Errorf("%s %s is not documented in api/openapi.yaml", method, rel)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func (s *server) setMailboxes(t *testing.T, u settings.MailboxUpdate) {
	t.Helper()
	if _, err := s.env.Settings.UpdateMailboxSettings(context.Background(), "test", u); err != nil {
		t.Fatal(err)
	}
}
