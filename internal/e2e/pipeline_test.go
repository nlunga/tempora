// Package e2e holds in-process end-to-end tests that join the email engine
// and the core backend exactly as they are wired in production, minus
// Postfix and the network between containers.
package e2e

import (
	"context"
	"encoding/json"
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

	"github.com/emersion/go-smtp"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/attachments"
	"github.com/nlunga/tempora/internal/api/httpapi"
	"github.com/nlunga/tempora/internal/api/ingest"
	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/mailer/intake"
	"github.com/nlunga/tempora/internal/mailer/parse"
	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/spool"
	"github.com/nlunga/tempora/internal/mailer/worker"
	"github.com/nlunga/tempora/internal/platform/clientip"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

var token = strings.Repeat("e", 40)

type stack struct {
	env      *apitest.Env
	public   http.Handler
	internal *httptest.Server
	q        *queue.Queue
	pool     *worker.Pool
	lmtpAddr string
	apiUp    *atomic.Bool
}

func newStack(t *testing.T) *stack {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	env := apitest.New(t)
	files, err := attachments.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolver, _ := clientip.New(clientip.DefaultTrusted)
	gen := &atomic.Bool{}
	gen.Store(true)
	deps := httpapi.Deps{
		Logger: log, InternalToken: token, Mailboxes: env.Mailboxes, Domains: env.Domains, Messages: env.Store,
		ClientIP: resolver, Limits: httpapi.Limits{CreatePerHour: 100, CreateBurst: 100, APIPerMinute: 1000,
			AuthFailuresPerMinute: 100, MaxMailboxesPerClient: 10, MaxTrackedClients: 100},
		GenerationEnabled: gen, Now: env.Clock.Now, Attachments: files,
		Ingest: ingest.New(env.Store, files, ingest.Limits{MaxMessageBytes: 1 << 20, MaxAttachmentBytes: 1 << 20,
			MaxAttachments: 10, MaxTextBytes: contract.MaxTextBodyBytes, MaxHTMLBytes: contract.MaxHTMLBodyBytes}).WithClock(env.Clock.Now),
	}
	// The internal API can be "taken down" to exercise retries.
	apiUp := &atomic.Bool{}
	apiUp.Store(true)
	inner := httpapi.Internal(deps)
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !apiUp.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(internal.Close)

	dir := t.TempDir()
	db, err := sqlitedb.Open(context.Background(), filepath.Join(dir, "mailer.db"), sqlitedb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(context.Background(), queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	q := queue.New(db)
	sp, _ := spool.New(filepath.Join(dir, "spool"))
	pool := worker.New(worker.Config{Workers: 1, Lease: time.Minute, MaxAttempts: 5, BaseBackoff: time.Millisecond,
		MaxBackoff: time.Millisecond, PollInterval: time.Second, UploadTimeout: 10 * time.Second},
		q, sp, apiclient.New(internal.URL, token), parse.DefaultLimits(1<<20, 10), filepath.Join(dir, "work"), log)
	in := &intake.Intake{Spool: sp, Queue: q, MaxBytes: 2 << 20, MaxPending: 100, Notify: pool.Notify, Logger: log, Now: time.Now}

	srv := smtp.NewServer(&intake.Backend{Intake: in, MaxRecipients: 10, Logger: log})
	srv.LMTP = true
	srv.Domain = "e2e"
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return &stack{env: env, public: httpapi.Public(deps), internal: internal, q: q, pool: pool,
		lmtpAddr: ln.Addr().String(), apiUp: apiUp}
}

// deliver hands a message to the mailer over LMTP, as Postfix does.
func (s *stack) deliver(t *testing.T, raw string, rcpts ...string) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", s.lmtpAddr)
	if err != nil {
		t.Fatal(err)
	}
	c := smtp.NewClientLMTP(conn)
	defer func() { _ = c.Close() }()
	if err := c.Hello("postfix.e2e"); err != nil {
		t.Fatal(err)
	}
	if err := c.Mail("sender@example.org", nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range rcpts {
		if err := c.Rcpt(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, strings.ReplaceAll(raw, "\n", "\r\n"))
	if _, err := w.CloseWithLMTPResponse(); err != nil {
		t.Fatalf("LMTP not accepted: %v", err)
	}
}

func (s *stack) drain(t *testing.T) {
	t.Helper()
	for i := 0; i < 50; i++ {
		worked, err := s.pool.ProcessOne(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return
		}
	}
	t.Fatal("queue did not drain")
}

// userGET performs a public API request with the mailbox credential cookie.
func (s *stack) userGET(t *testing.T, cookie *http.Cookie, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "203.0.113.9:1"
	r.Header.Set(httpapi.CSRFHeader, "1")
	r.AddCookie(cookie)
	rr := httptest.NewRecorder()
	s.public.ServeHTTP(rr, r)
	var v struct {
		Data map[string]any `json:"data"`
	}
	if strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(rr.Body.Bytes(), &v)
	}
	return rr, v.Data
}

func (s *stack) createMailbox(t *testing.T) (id, address string, cookie *http.Cookie) {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/v1/addresses", nil)
	r.RemoteAddr = "203.0.113.9:1"
	r.Header.Set(httpapi.CSRFHeader, "1")
	rr := httptest.NewRecorder()
	s.public.ServeHTTP(rr, r)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create mailbox: %d %s", rr.Code, rr.Body.String())
	}
	var v struct {
		Data struct {
			ID      string `json:"id"`
			Address string `json:"address"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &v)
	c := rr.Result().Cookies()[0]
	return v.Data.ID, v.Data.Address, &http.Cookie{Name: c.Name, Value: c.Value}
}

const message = `From: "Example Sender" <news@example.org>
To: %RCPT%
Subject: =?UTF-8?Q?Your_receipt_=E2=9C=93?=
Message-ID: <r-%N%@example.org>
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="outer"

--outer
Content-Type: multipart/alternative; boundary="alt"

--alt
Content-Type: text/plain; charset=utf-8

Thanks for your order.
--alt
Content-Type: text/html; charset=utf-8

<p>Thanks for your <b>order</b>.</p><script>steal()</script>
--alt--
--outer
Content-Type: text/csv; name="receipt.csv"
Content-Disposition: attachment; filename="receipt.csv"
Content-Transfer-Encoding: base64

aXRlbSxwcmljZQpib29rLDEyCg==
--outer--
`

func TestEmailPipelineEndToEnd(t *testing.T) {
	s := newStack(t)
	id, addr, cookie := s.createMailbox(t)
	raw := strings.NewReplacer("%RCPT%", addr, "%N%", "1").Replace(message)

	// Postfix delivers over LMTP; the mailer has the message durably queued
	// before it says 250.
	s.deliver(t, raw, addr)
	if n, _ := s.q.Pending(context.Background()); n != 1 {
		t.Fatalf("pending after LMTP = %d", n)
	}
	s.drain(t)

	_, inbox := s.userGET(t, cookie, "/api/v1/inbox/"+id)
	msgs := inbox["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("inbox = %v", inbox)
	}
	summary := msgs[0].(map[string]any)
	if summary["subject"] != "Your receipt ✓" || summary["from_name"] != "Example Sender" ||
		summary["snippet"] != "Thanks for your order." || summary["has_attachments"] != true {
		t.Fatalf("summary = %v", summary)
	}
	_, full := s.userGET(t, cookie, "/api/v1/messages/"+summary["id"].(string))
	atts := full["attachments"].([]any)
	if full["has_html"] != true || len(atts) != 1 {
		t.Fatalf("message = %v", full)
	}
	att := atts[0].(map[string]any)
	rr, _ := s.userGET(t, cookie, "/api/v1/attachments/"+att["id"].(string))
	if rr.Code != 200 || rr.Body.String() != "item,price\nbook,12\n" {
		t.Fatalf("download = %d %q", rr.Code, rr.Body.String())
	}

	// Postfix redelivers the same message (e.g. the 250 was lost): still one copy.
	s.deliver(t, raw, addr)
	s.drain(t)
	if _, inbox := s.userGET(t, cookie, "/api/v1/inbox/"+id); len(inbox["messages"].([]any)) != 1 {
		t.Fatal("redelivery stored a duplicate")
	}
}

func TestEmailPipelineSurvivesAPIOutage(t *testing.T) {
	s := newStack(t)
	id, addr, cookie := s.createMailbox(t)
	s.apiUp.Store(false)

	// Mail keeps being accepted while the core API is down.
	s.deliver(t, strings.NewReplacer("%RCPT%", addr, "%N%", "2").Replace(message), addr)
	if _, err := s.pool.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	jobs, _ := s.q.List(context.Background(), queue.StateRetry, 10)
	if len(jobs) != 1 {
		t.Fatal("job not scheduled for retry during outage")
	}

	s.apiUp.Store(true)
	time.Sleep(5 * time.Millisecond) // past the 1ms test backoff
	s.drain(t)
	if _, inbox := s.userGET(t, cookie, "/api/v1/inbox/"+id); len(inbox["messages"].([]any)) != 1 {
		t.Fatal("message not delivered after the API recovered")
	}
}

func TestEmailPipelineDropsMailForEndedMailbox(t *testing.T) {
	s := newStack(t)
	_, addr, _ := s.createMailbox(t)
	s.env.Clock.Advance(time.Hour)
	otherID, other, otherCookie := s.createMailbox(t)

	// Accepted for both recipients, then the first mailbox expires before
	// processing: that copy is dropped (no bounce), the other delivered.
	s.deliver(t, strings.NewReplacer("%RCPT%", addr, "%N%", "3").Replace(message), addr, other)
	s.env.Clock.Advance(90 * time.Minute) // first mailbox past its 2h lifetime
	s.drain(t)

	st, _ := s.q.Stats(context.Background())
	if st.Counts[queue.StateDropped] != 1 || st.Counts[queue.StateDelivered] != 1 {
		t.Fatalf("stats = %v", st.Counts)
	}
	if _, inbox := s.userGET(t, otherCookie, "/api/v1/inbox/"+otherID); len(inbox["messages"].([]any)) != 1 {
		t.Fatal("surviving recipient did not get the message")
	}
}
