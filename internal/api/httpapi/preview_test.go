package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nlunga/tempora/internal/api/preview"
	"github.com/nlunga/tempora/internal/contract"
)

// previewOrigin serves the preview listener for s, as the browser would
// reach it on the separate preview origin.
func (s *server) previewOrigin(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(preview.NewHandler(preview.HandlerConfig{
		Tickets: s.deps.Previews, Store: s.env.Store, Files: s.files, Logger: slog.New(slog.DiscardHandler),
		Origin: "https://preview.test", AppOrigin: "https://app.test",
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestHTMLPreviewTickets(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	msg := ingestMessage(s.mailboxAddress(t, b, id), strings.Repeat("d", 64))
	body := `<p onclick="x()">Hi <img src="cid:logo@x"> <img src="https://track.example/o.gif"></p><script>steal(document.cookie)</script>`
	msg.HTMLBody = &body
	msg.Attachments = []contract.IngestAttachment{{Filename: "logo.png", ContentType: "image/png", SizeBytes: 4, ContentID: "logo@x", Inline: true}}
	res, err := s.mailer(t).Ingest(context.Background(), msg, writeFiles(t, "\x89PNG"))
	if err != nil {
		t.Fatal(err)
	}

	r := b.do(t, "POST", "/api/v1/messages/"+res.ID+"/preview", nil)
	expect(t, r, http.StatusCreated, "")
	d := r.data()
	url, _ := d["url"].(string)
	if !strings.HasPrefix(url, "https://preview.test/v/") || d["sandbox"] != preview.Sandbox || d["remote_images"] != false {
		t.Fatalf("preview = %v", d)
	}
	if r.Header().Get("Cache-Control") != "no-store" || len(r.Result().Cookies()) != 0 {
		t.Errorf("headers: %v", r.Header())
	}
	token := strings.TrimPrefix(url, "https://preview.test/v/")

	po := s.previewOrigin(t)
	doc := fetch(t, po.URL+"/v/"+token)
	if strings.Contains(doc, "steal") || strings.Contains(doc, "onclick") || strings.Contains(doc, "track.example") {
		t.Errorf("unsafe preview: %s", doc)
	}
	if !strings.Contains(doc, "/v/"+token+"/i/") {
		t.Errorf("inline image missing: %s", doc)
	}
	if again := fetchStatus(t, po.URL+"/v/"+token); again != http.StatusNotFound {
		t.Errorf("ticket reused: %d", again)
	}

	// Opting in to remote images issues a ticket that keeps them.
	r = b.do(t, "POST", "/api/v1/messages/"+res.ID+"/preview", map[string]bool{"remote_images": true})
	remote := strings.TrimPrefix(r.data()["url"].(string), "https://preview.test/v/")
	if doc := fetch(t, po.URL+"/v/"+remote); !strings.Contains(doc, "https://track.example/o.gif") {
		t.Errorf("remote image not kept: %s", doc)
	}

	// Another browser cannot get a ticket: indistinguishable 404.
	other := s.browser("203.0.113.2")
	other.create(t)
	expect(t, other.do(t, "POST", "/api/v1/messages/"+res.ID+"/preview", nil), http.StatusNotFound, "message_not_found")

	// CSRF protection applies.
	expect(t, b.do(t, "POST", "/api/v1/messages/"+res.ID+"/preview", nil, func(r *http.Request) { r.Header.Del(CSRFHeader) }),
		http.StatusForbidden, "csrf_rejected")

	// Text-only messages have nothing to preview.
	plain, err := s.mailer(t).Ingest(context.Background(), ingestMessage(s.mailboxAddress(t, b, id), strings.Repeat("e", 64)), nil)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, b.do(t, "POST", "/api/v1/messages/"+plain.ID+"/preview", nil), http.StatusConflict, "no_html")

	// Without a preview origin configured the endpoint is unavailable.
	d2 := s.deps
	d2.Previews = nil
	s.handler = Public(d2)
	expect(t, b.do(t, "POST", "/api/v1/messages/"+res.ID+"/preview", nil), http.StatusServiceUnavailable, "preview_unavailable")
}

func fetch(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func fetchStatus(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}
