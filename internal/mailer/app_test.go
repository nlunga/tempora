package mailer

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/mailer/intake"
	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/stats"

	"github.com/nlunga/tempora/internal/api/httpapi"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

var token = strings.Repeat("m", 40)

func newService(t *testing.T, apiURL string) *Service {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		DBPath:         filepath.Join(dir, "mailer.db"),
		SpoolDir:       filepath.Join(dir, "spool"),
		APIInternalURL: apiURL,
		InternalToken:  token,
		APICheckEvery:  time.Hour,
	}
	svc, err := New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func get(t *testing.T, h http.Handler, path string, sign bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if sign {
		svcauth.Sign(r, token, "test")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

// Integration test across the component boundary: the mailer probes the
// real core-backend internal handler using the shared service token.
func TestAPILinkAgainstRealInternalHandler(t *testing.T) {
	api := httptest.NewServer(httpapi.Internal(httpapi.Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), InternalToken: token,
	}))
	defer api.Close()

	svc := newService(t, api.URL)
	svc.checkAPI(context.Background())
	if snap := svc.link.snapshot(); snap["reachable"] != true {
		t.Fatalf("expected API reachable, got %+v", snap)
	}

	api.Close()
	svc.checkAPI(context.Background())
	if snap := svc.link.snapshot(); snap["reachable"] != false || snap["last_error"] == "" {
		t.Fatalf("expected API unreachable, got %+v", snap)
	}
}

func TestHealthReadinessAndStatusAuth(t *testing.T) {
	svc := newService(t, "http://127.0.0.1:1")
	h := svc.Handler()
	if rr := get(t, h, "/healthz", false); rr.Code != http.StatusOK {
		t.Errorf("healthz = %d", rr.Code)
	}
	// Ready even though the API is unreachable: mail must keep queueing.
	if rr := get(t, h, "/readyz", false); rr.Code != http.StatusOK {
		t.Errorf("readyz = %d %s", rr.Code, rr.Body.String())
	}
	if rr := get(t, h, "/internal/v1/status", false); rr.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated status = %d", rr.Code)
	}
	if rr := get(t, h, "/internal/v1/status", true); rr.Code != http.StatusOK {
		t.Errorf("authenticated status = %d", rr.Code)
	}
}

// TestLMTPListensOnTCP guards against go-smtp's LMTP default of a unix
// socket, which fails on a read-only container filesystem and is
// unreachable from the Postfix container.
func TestLMTPListensOnTCP(t *testing.T) {
	svc := newService(t, "http://127.0.0.1:1")
	svc.cfg.LMTPAddr = "127.0.0.1:0"
	in := &intake.Intake{}
	srv := svc.lmtpServer(in)
	if srv.Network != "tcp" || !srv.LMTP || srv.Addr != "127.0.0.1:0" {
		t.Fatalf("lmtp server network=%q lmtp=%v addr=%q", srv.Network, srv.LMTP, srv.Addr)
	}
	if in.MaxBytes != svc.cfg.MaxMessageBytes+1<<20 {
		t.Fatalf("intake limit %d not aligned with server limit", in.MaxBytes)
	}
}

func TestStatusReportsTrafficProbeAndFailures(t *testing.T) {
	// A minimal SMTP greeter stands in for Postfix.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	greeting := atomic.Value{}
	greeting.Store("220 mx.test ESMTP\r\n")
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte(greeting.Load().(string)))
			_ = c.Close()
		}
	}()
	svc := newService(t, "http://127.0.0.1:1")
	svc.probe = &smtpProbe{addr: ln.Addr().String()}
	ctx := context.Background()
	if changed, err := svc.probe.check(ctx); !changed || err != nil {
		t.Fatalf("first probe: %v %v", changed, err)
	}
	if changed, _ := svc.probe.check(ctx); changed {
		t.Fatal("unchanged state reported as a transition")
	}
	greeting.Store("554 go away\r\n")
	if _, err := svc.probe.check(ctx); err == nil {
		t.Fatal("bad greeting accepted")
	}
	_ = ln.Close()
	if _, err := svc.probe.check(ctx); err == nil {
		t.Fatal("closed listener reported up")
	}

	// A failed job shows up without its recipient.
	if _, err := svc.Queue.Enqueue(ctx, queue.Message{SpoolPath: "x.eml", SizeBytes: 10, SHA256: strings.Repeat("ab", 32), Recipients: []string{"secret@alpha.test"}, ReceivedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	job, err := svc.Queue.Claim(ctx, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Queue.Failed(ctx, job.ID, "internal api returned 422 (invalid_message)", time.Now()); err != nil {
		t.Fatal(err)
	}
	svc.stats.Recipient(stats.RecipientAccepted)
	svc.logger.Warn("something to see")

	rr := get(t, svc.Handler(), "/internal/v1/status", true)
	body := rr.Body.String()
	for _, want := range []string{`"smtp":{`, `"up":false`, `"recipient_checks"`, `"accepted":{"total":1,"last_hour":1}`,
		`"recent_failures":[{"job_id":"` + job.ID, `"something to see"`} {
		if !strings.Contains(body, want) {
			t.Errorf("status missing %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "secret@alpha.test") {
		t.Error("status leaks a recipient address")
	}
	if rr := get(t, svc.Handler(), "/internal/v1/metrics", false); rr.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated metrics = %d", rr.Code)
	}
	if rr := get(t, svc.Handler(), "/internal/v1/metrics", true); !strings.Contains(rr.Body.String(), "tempora_mailer_recipient_checks_accepted_total 1") {
		t.Errorf("metrics = %s", rr.Body.String())
	}
}
