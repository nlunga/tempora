package intake

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/spool"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

type harness struct {
	in       *Intake
	q        *queue.Queue
	spoolDir string
	notified int
}

func newHarness(t *testing.T, maxPending int) *harness {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlitedb.Open(context.Background(), filepath.Join(dir, "q.db"), sqlitedb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(context.Background(), queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	sp, _ := spool.New(filepath.Join(dir, "spool"))
	h := &harness{q: queue.New(db), spoolDir: filepath.Join(dir, "spool")}
	h.in = &Intake{Spool: sp, Queue: h.q, MaxBytes: 1000, MaxPending: maxPending,
		Notify: func() { h.notified++ }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now}
	return h
}

func (h *harness) spoolFiles(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir(h.spoolDir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestAcceptIsDurableAndIdempotent(t *testing.T) {
	h := newHarness(t, 100)
	ctx := context.Background()
	if err := h.in.Accept(ctx, strings.NewReader("Subject: x\r\n\r\nhi"), []string{"a@d.test", "b@d.test"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := h.q.Pending(ctx); n != 2 || h.spoolFiles(t) != 1 || h.notified != 1 {
		t.Fatalf("pending %d, files %d, notified %d", n, h.spoolFiles(t), h.notified)
	}
	// Redelivery of identical content: nothing new queued, no extra file.
	if err := h.in.Accept(ctx, strings.NewReader("Subject: x\r\n\r\nhi"), []string{"a@d.test", "b@d.test"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := h.q.Pending(ctx); n != 2 || h.spoolFiles(t) != 1 {
		t.Fatalf("redelivery duplicated work: pending %d, files %d", n, h.spoolFiles(t))
	}
}

func TestAcceptLimits(t *testing.T) {
	h := newHarness(t, 1)
	ctx := context.Background()
	if err := h.in.Accept(ctx, strings.NewReader(strings.Repeat("x", 1001)), []string{"a@d.test"}); !errors.Is(err, spool.ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	if err := h.in.Accept(ctx, strings.NewReader("one"), []string{"a@d.test"}); err != nil {
		t.Fatal(err)
	}
	if err := h.in.Accept(ctx, strings.NewReader("two"), []string{"a@d.test"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("queue full: %v", err)
	}
	if h.spoolFiles(t) != 1 {
		t.Fatalf("rejected messages left spool files: %d", h.spoolFiles(t))
	}
}

// TestLMTPSession speaks real LMTP to the backend, as Postfix does.
func TestLMTPSession(t *testing.T) {
	h := newHarness(t, 100)
	srv := smtp.NewServer(&Backend{Intake: h.in, MaxRecipients: 2, Logger: h.in.Logger})
	srv.LMTP = true
	srv.Domain = "test"
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := smtp.NewClientLMTP(conn)
	defer func() { _ = c.Close() }()
	if err := c.Hello("postfix"); err != nil {
		t.Fatal(err)
	}
	if err := c.Mail("sender@example.org", nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"A@D.test", "b@d.test"} {
		if err := c.Rcpt(r, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Rcpt("c@d.test", nil); err == nil {
		t.Fatal("recipient limit not enforced")
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "Subject: lmtp\r\n\r\nbody\r\n")
	resp, err := w.CloseWithLMTPResponse()
	if err != nil {
		t.Fatalf("LMTP data: %v", err)
	}
	if len(resp) != 2 {
		t.Fatalf("per-recipient responses = %v", resp)
	}
	jobs, _ := h.q.List(context.Background(), "", 10)
	if len(jobs) != 2 {
		t.Fatalf("jobs = %+v", jobs)
	}
	for _, j := range jobs {
		if j.Recipient != strings.ToLower(j.Recipient) {
			t.Fatalf("recipient not normalised: %s", j.Recipient)
		}
	}
}
