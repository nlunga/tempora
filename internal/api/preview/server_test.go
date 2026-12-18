package preview

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/message"
)

const (
	mbA, msgA, attPNG, attSVG = "0aaaaaaaaaaaaaaaaaaaaaaaaa", "0bbbbbbbbbbbbbbbbbbbbbbbbb", "0ccccccccccccccccccccccccc", "0ddddddddddddddddddddddddd"
	mbB, msgB, attOther       = "1aaaaaaaaaaaaaaaaaaaaaaaaa", "1bbbbbbbbbbbbbbbbbbbbbbbbb", "1ccccccccccccccccccccccccc"
)

type fakeStore struct {
	html  map[string]string
	atts  map[string]message.StoredAttachment
	owner map[string]string
}

func (f *fakeStore) GetMessage(_ context.Context, mailboxID, messageID string) (message.Message, error) {
	if _, ok := f.html[mailboxID+"/"+messageID]; !ok {
		return message.Message{}, message.ErrNotFound
	}
	var out message.Message
	for id, a := range f.atts {
		if a.MessageID == messageID && f.owner[id] == mailboxID {
			out.Attachments = append(out.Attachments, a.Attachment)
		}
	}
	return out, nil
}

func (f *fakeStore) HTMLBody(_ context.Context, mailboxID, messageID string) (string, error) {
	return f.html[mailboxID+"/"+messageID], nil
}

func (f *fakeStore) GetAttachment(_ context.Context, id string) (message.StoredAttachment, string, error) {
	a, ok := f.atts[id]
	if !ok {
		return message.StoredAttachment{}, "", message.ErrAttachmentNotFound
	}
	return a, f.owner[id], nil
}

type dirFiles string

func (d dirFiles) Open(key string) (*os.File, error) { return os.Open(filepath.Join(string(d), key)) }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func setup(t *testing.T) (*httptest.Server, *Tickets, *clock) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"png": "\x89PNG\r\n\x1a\nfake", "svg": `<svg onload="alert(1)"/>`, "other": "\x89PNGother"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	att := func(id, msg, ctype, cid, key string) message.StoredAttachment {
		return message.StoredAttachment{Attachment: message.Attachment{ID: id, ContentType: ctype, ContentID: cid, IsInline: true}, MessageID: msg, StorageKey: key}
	}
	store := &fakeStore{
		html: map[string]string{
			mbA + "/" + msgA: `<p onclick="x()">Hello <img src="cid:Logo@Example"> <img src="cid:vector@x"> <img src="https://track.example/p.gif"></p><script>alert(1)</script>`,
			mbB + "/" + msgB: `<p>other</p>`,
		},
		atts: map[string]message.StoredAttachment{
			attPNG:   att(attPNG, msgA, "image/png", "logo@example", "png"),
			attSVG:   att(attSVG, msgA, "image/svg+xml", "vector@x", "svg"),
			attOther: att(attOther, msgB, "image/png", "o@x", "other"),
		},
		owner: map[string]string{attPNG: mbA, attSVG: mbA, attOther: mbB},
	}
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	tickets := NewTickets(100, c.now)
	srv := httptest.NewServer(NewHandler(HandlerConfig{
		Tickets: tickets, Store: store, Files: dirFiles(dir), Logger: slog.New(slog.DiscardHandler),
		Origin: "https://preview.test", AppOrigin: "https://app.test",
	}))
	t.Cleanup(srv.Close)
	return srv, tickets, c
}

// result is a completed response (body already read and closed).
type result struct {
	StatusCode int
	Header     http.Header
}

func get(t *testing.T, url string) (result, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Cookie", "__Host-tm_x=secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return result{StatusCode: resp.StatusCode, Header: resp.Header}, string(b)
}

func TestPreviewDocument(t *testing.T) {
	srv, tickets, _ := setup(t)
	token, _, err := tickets.Issue(mbA, msgA, false, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := get(t, srv.URL+"/v/"+token)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("status %d type %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "img-src data: https://preview.test;", "frame-ancestors https://app.test",
		"sandbox allow-popups allow-popups-to-escape-sandbox", "form-action 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP missing %q: %s", want, csp)
		}
	}
	for _, bad := range []string{"allow-scripts", "allow-same-origin", "script-src", "https:;", "allow-top-navigation", "allow-forms"} {
		if strings.Contains(csp, bad) {
			t.Errorf("CSP contains %q: %s", bad, csp)
		}
	}
	if resp.Header.Get("Set-Cookie") != "" || resp.Header.Get("Cache-Control") != "no-store" ||
		resp.Header.Get("Referrer-Policy") != "no-referrer" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", resp.Header)
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "onclick") || strings.Contains(body, "track.example") {
		t.Errorf("unsanitized output: %s", body)
	}
	if !strings.Contains(body, `src="/v/`+token+`/i/`+attPNG+`"`) {
		t.Errorf("inline image not rewritten: %s", body)
	}
	if strings.Contains(body, attSVG) {
		t.Errorf("SVG inline part referenced: %s", body)
	}

	// Single use.
	if resp, _ := get(t, srv.URL+"/v/"+token); resp.StatusCode != http.StatusNotFound {
		t.Errorf("second open: %d", resp.StatusCode)
	}
}

func TestPreviewRemoteImagesOptIn(t *testing.T) {
	srv, tickets, _ := setup(t)
	token, _, _ := tickets.Issue(mbA, msgA, true, time.Time{})
	resp, body := get(t, srv.URL+"/v/"+token)
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "img-src data: https://preview.test https: http:;") {
		t.Errorf("CSP: %s", resp.Header.Get("Content-Security-Policy"))
	}
	if !strings.Contains(body, `src="https://track.example/p.gif"`) {
		t.Errorf("remote image missing: %s", body)
	}
}

func TestPreviewInlineImages(t *testing.T) {
	srv, tickets, c := setup(t)
	token, _, _ := tickets.Issue(mbA, msgA, false, time.Time{})
	get(t, srv.URL+"/v/"+token) // open the document

	resp, body := get(t, srv.URL+"/v/"+token+"/i/"+attPNG)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(body, "\x89PNG") {
		t.Fatalf("inline image: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for name, id := range map[string]string{"svg": attSVG, "other message": attOther, "unknown": "0eeeeeeeeeeeeeeeeeeeeeeeee", "invalid": "x"} {
		if resp, _ := get(t, srv.URL+"/v/"+token+"/i/"+id); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	c.add(TicketTTL)
	if resp, _ := get(t, srv.URL+"/v/"+token+"/i/"+attPNG); resp.StatusCode != http.StatusNotFound {
		t.Errorf("after expiry: %d", resp.StatusCode)
	}
}

func TestPreviewTicketExpiryAndScope(t *testing.T) {
	srv, tickets, c := setup(t)
	expired, _, _ := tickets.Issue(mbA, msgA, false, time.Time{})
	c.add(TicketTTL)
	if resp, _ := get(t, srv.URL+"/v/"+expired); resp.StatusCode != http.StatusNotFound {
		t.Errorf("expired: %d", resp.StatusCode)
	}
	// notAfter (the mailbox expiry) shortens a ticket.
	short, exp, _ := tickets.Issue(mbA, msgA, false, c.now().Add(5*time.Second))
	if !exp.Equal(c.now().Add(5 * time.Second)) {
		t.Errorf("expiry %v", exp)
	}
	c.add(5 * time.Second)
	if resp, _ := get(t, srv.URL+"/v/"+short); resp.StatusCode != http.StatusNotFound {
		t.Errorf("past mailbox expiry: %d", resp.StatusCode)
	}
	// A ticket for a message whose mailbox does not own it renders nothing.
	wrong, _, _ := tickets.Issue(mbA, msgB, false, time.Time{})
	if resp, _ := get(t, srv.URL+"/v/"+wrong); resp.StatusCode != http.StatusNotFound {
		t.Errorf("cross-mailbox: %d", resp.StatusCode)
	}
	for _, p := range []string{"/v/notatoken", "/v/", "/", "/api/v1/addresses", "/internal/v1/messages"} {
		resp, _ := get(t, srv.URL+p)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", p, resp.StatusCode)
		}
		if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s: no sandbox CSP", p)
		}
	}
}

func TestTicketsCapacity(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	tk := NewTickets(2, c.now)
	for range 2 {
		if _, _, err := tk.Issue(mbA, msgA, false, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := tk.Issue(mbA, msgA, false, time.Time{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("over capacity: %v", err)
	}
	c.add(TicketTTL)
	if _, _, err := tk.Issue(mbA, msgA, false, time.Time{}); err != nil {
		t.Fatalf("after expiry sweep: %v", err)
	}
	if tk.Len() != 1 {
		t.Errorf("len %d", tk.Len())
	}
}
