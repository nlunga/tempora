package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

// mailer returns the real email-engine client pointed at the internal API.
func (s *server) mailer(t *testing.T) *apiclient.Client {
	t.Helper()
	ts := httptest.NewServer(s.internal)
	t.Cleanup(ts.Close)
	return apiclient.New(ts.URL, token)
}

func isNotFound(err error) bool {
	var se *apiclient.StatusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

func writeFiles(t *testing.T, contents ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, c := range contents {
		p := filepath.Join(dir, "f"+string(rune('0'+i)))
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func (s *server) mailboxAddress(t *testing.T, b *browser, id string) string {
	t.Helper()
	return b.do(t, "GET", "/api/v1/addresses/"+id, nil).data()["address"].(string)
}

func ingestMessage(rcpt, key string) contract.IngestMessage {
	text := "Hello <there>"
	return contract.IngestMessage{
		IngestKey: key, Recipient: rcpt, FromAddress: "sender@example.org", FromName: "Sender",
		Subject: "Greetings", TextBody: &text, SizeBytes: 1234, ReceivedAt: time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC),
	}
}

func storedFiles(t *testing.T, s *server) int {
	t.Helper()
	n := 0
	_ = filepath.WalkDir(s.filesDir, func(_ string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestIngestAndDownloadAttachments(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	addr := s.mailboxAddress(t, b, id)
	client := s.mailer(t)
	ctx := context.Background()

	// The recipient lookup Postfix relies on.
	if r, err := client.Recipient(ctx, strings.ToUpper(addr)); err != nil || r.Address != addr {
		t.Fatalf("recipient = %+v %v", r, err)
	}
	if _, err := client.Recipient(ctx, "nobody@alpha.test"); !isNotFound(err) {
		t.Fatalf("unknown recipient: %v", err)
	}
	if d, err := client.Domain(ctx, "ALPHA.test"); err != nil || !d.AcceptsMail {
		t.Fatalf("domain = %+v %v", d, err)
	}

	msg := ingestMessage(addr, strings.Repeat("a", 64))
	msg.Attachments = []contract.IngestAttachment{
		{Filename: "../../etc/report.pdf", ContentType: "application/pdf", SizeBytes: 5},
		{Filename: "page.html", ContentType: "text/html", SizeBytes: 22},
		{Filename: "logo.png", ContentType: "image/png", SizeBytes: 4, ContentID: "logo@x", Inline: true},
	}
	msg.OmittedAttachments = 1
	files := writeFiles(t, "%PDF-", "<script>x()</script>!!", "\x89PNG")
	res, err := client.Ingest(ctx, msg, files)
	if err != nil || res.ID == "" || res.Duplicate {
		t.Fatalf("ingest = %+v %v", res, err)
	}

	// Redelivery (the mailer retried after a lost response) is a no-op.
	again, err := client.Ingest(ctx, msg, files)
	if err != nil || again.ID != res.ID || !again.Duplicate {
		t.Fatalf("duplicate ingest = %+v %v", again, err)
	}
	if n := storedFiles(t, s); n != 3 {
		t.Fatalf("stored files = %d, want 3 (duplicate must not store copies)", n)
	}

	m := b.do(t, "GET", "/api/v1/messages/"+res.ID, nil).data()
	atts := m["attachments"].([]any)
	if m["subject"] != "Greetings" || m["has_attachments"] != true || m["omitted_attachments"].(float64) != 1 || len(atts) != 3 {
		t.Fatalf("message = %v", m)
	}
	pdf := atts[0].(map[string]any)
	if pdf["filename"] != "report.pdf" {
		t.Fatalf("filename not sanitised: %v", pdf["filename"])
	}
	if logo := atts[2].(map[string]any); logo["content_id"] != "logo@x" || logo["is_inline"] != true {
		t.Fatalf("inline part = %v", logo)
	}
	if _, ok := pdf["content_id"]; ok {
		t.Fatal("empty content_id should be omitted")
	}

	// Download: correct bytes, forced attachment, sniffing disabled.
	r := b.do(t, "GET", "/api/v1/attachments/"+pdf["id"].(string), nil)
	expect(t, r, 200, "")
	if r.Body.String() != "%PDF-" || r.Header().Get("Content-Type") != "application/pdf" ||
		!strings.HasPrefix(r.Header().Get("Content-Disposition"), "attachment;") ||
		r.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(r.Header().Get("Content-Security-Policy"), "sandbox") ||
		r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("download headers = %v body %q", r.Header(), r.Body.String())
	}
	// Active content is never served with its own type.
	htmlAtt := atts[1].(map[string]any)["id"].(string)
	if ct := b.do(t, "GET", "/api/v1/attachments/"+htmlAtt, nil).Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("html attachment served as %q", ct)
	}

	// Another mailbox (or no credential) cannot download it: 404, same as missing.
	other := s.browser("198.51.100.7")
	other.create(t)
	expect(t, other.do(t, "GET", "/api/v1/attachments/"+pdf["id"].(string), nil), 404, "attachment_not_found")
	expect(t, other.do(t, "GET", "/api/v1/attachments/01HZZZZZZZZZZZZZZZZZZZZZZZ", nil), 404, "attachment_not_found")
	expect(t, b.do(t, "GET", "/api/v1/attachments/not-an-id", nil), 404, "attachment_not_found")
}

func TestIngestRejections(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	addr := s.mailboxAddress(t, b, id)
	client := s.mailer(t)
	ctx := context.Background()
	code := func(err error) (int, string) {
		var se *apiclient.StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected status error, got %v", err)
		}
		return se.Status, se.Code
	}

	// Attachment larger than declared or than the limit: 413, nothing kept.
	msg := ingestMessage(addr, strings.Repeat("b", 64))
	msg.Attachments = []contract.IngestAttachment{{Filename: "big.bin", SizeBytes: 10}}
	_, err := client.Ingest(ctx, msg, writeFiles(t, strings.Repeat("x", 65<<10)))
	if st, c := code(err); st != 413 || c != contract.CodeTooLarge {
		t.Fatalf("oversized attachment = %d %s", st, c)
	}
	// Too many attachments declared.
	msg = ingestMessage(addr, strings.Repeat("c", 64))
	msg.Attachments = make([]contract.IngestAttachment, 4)
	_, err = client.Ingest(ctx, msg, writeFiles(t, "a", "b", "c", "d"))
	if st, _ := code(err); st != 400 {
		t.Fatalf("too many attachments = %d", st)
	}
	// Bad metadata.
	for name, mutate := range map[string]func(*contract.IngestMessage){
		"bad ingest key": func(m *contract.IngestMessage) { m.IngestKey = "short" },
		"bad recipient":  func(m *contract.IngestMessage) { m.Recipient = "no-at-sign" },
		"uppercase key":  func(m *contract.IngestMessage) { m.IngestKey = strings.Repeat("A", 64) },
	} {
		m := ingestMessage(addr, strings.Repeat("d", 64))
		mutate(&m)
		if st, c := code(func() error { _, err := client.Ingest(ctx, m, nil); return err }()); st != 400 || c != contract.CodeInvalidMessage {
			t.Errorf("%s = %d %s", name, st, c)
		}
	}
	if n := storedFiles(t, s); n != 0 {
		t.Fatalf("rejected uploads left %d files", n)
	}

	// The mailbox expires after Postfix accepted the message: 422, which the
	// mailer treats as a final drop (no bounce, no retry).
	s.env.Clock.Advance(3 * time.Hour)
	_, err = client.Ingest(ctx, ingestMessage(addr, strings.Repeat("e", 64)), nil)
	if st, c := code(err); st != 422 || c != contract.CodeMailboxInactive {
		t.Fatalf("expired mailbox = %d %s", st, c)
	}
	if _, err := client.Recipient(ctx, addr); !isNotFound(err) {
		t.Fatalf("expired recipient still accepted at SMTP time: %v", err)
	}
	if _, err := client.Ingest(ctx, ingestMessage("ghost@alpha.test", strings.Repeat("f", 64)), nil); err == nil {
		t.Fatal("ingest for unknown recipient accepted")
	}
}

func TestIngestMalformedMultipart(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	addr := s.mailboxAddress(t, b, b.create(t))
	post := func(build func(*multipart.Writer)) int {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		build(mw)
		_ = mw.Close()
		r := httptest.NewRequest("POST", contract.PathMessages, &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		svcauth.Sign(r, token, "test")
		rr := httptest.NewRecorder()
		s.internal.ServeHTTP(rr, r)
		return rr.Code
	}
	meta := `{"ingest_key":"` + strings.Repeat("a", 64) + `","recipient":"` + addr + `","received_at":"2030-01-02T03:04:00Z",` +
		`"size_bytes":10,"attachments":[{"filename":"a.txt","size_bytes":1}]}`
	cases := map[string]func(*multipart.Writer){
		"attachment before metadata": func(mw *multipart.Writer) {
			w, _ := mw.CreateFormFile(contract.FieldAttachment, "a")
			_, _ = io.WriteString(w, "x")
		},
		"missing declared attachment": func(mw *multipart.Writer) {
			w, _ := mw.CreateFormField(contract.FieldMetadata)
			_, _ = io.WriteString(w, meta)
		},
		"extra undeclared part": func(mw *multipart.Writer) {
			w, _ := mw.CreateFormField(contract.FieldMetadata)
			_, _ = io.WriteString(w, meta)
			w, _ = mw.CreateFormFile(contract.FieldAttachment, "a")
			_, _ = io.WriteString(w, "x")
			w, _ = mw.CreateFormFile(contract.FieldAttachment, "b")
			_, _ = io.WriteString(w, "y")
		},
		"invalid JSON": func(mw *multipart.Writer) {
			w, _ := mw.CreateFormField(contract.FieldMetadata)
			_, _ = io.WriteString(w, "{not json")
		},
	}
	for name, build := range cases {
		if code := post(build); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, code)
		}
	}
	if n := storedFiles(t, s); n != 0 {
		t.Fatalf("malformed uploads left %d files", n)
	}
	// Unauthenticated ingest is refused.
	r := httptest.NewRequest("POST", contract.PathMessages, strings.NewReader("x"))
	rr := httptest.NewRecorder()
	s.internal.ServeHTTP(rr, r)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ingest = %d", rr.Code)
	}
}
