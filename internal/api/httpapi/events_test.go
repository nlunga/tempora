package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// stream is an open /api/v1/events response; its body is closed by test
// cleanup.
type stream struct {
	status int
	header http.Header
	r      *bufio.Reader
}

// openStream connects to /api/v1/events as browser b over a real server.
func openStream(t *testing.T, ts *httptest.Server, b *browser) stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/events", nil)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := ts.Client().Do(req) //nolint:bodyclose // closed by t.Cleanup below; the stream must outlive this helper
	if err != nil {
		t.Fatal(err)
	}
	body := resp.Body
	t.Cleanup(func() { _ = body.Close() })
	return stream{status: resp.StatusCode, header: resp.Header, r: bufio.NewReader(body)}
}

// nextEvent reads the next named event, skipping comments.
func nextEvent(t *testing.T, r *bufio.Reader) (name, data string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "" && name != "":
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("no event within 5s")
	}
	return name, data
}

func TestEventStream(t *testing.T) {
	s := newServer(t, false, testLimits())
	ts := httptest.NewServer(s.handler)
	t.Cleanup(ts.Close)
	b := s.browser("127.0.0.1")

	// No mailbox yet: 204 so EventSource does not reconnect.
	if st := openStream(t, ts, b); st.status != http.StatusNoContent {
		t.Fatalf("no mailbox: %d", st.status)
	}

	id := b.create(t)
	addr := s.mailboxAddress(t, b, id)
	st := openStream(t, ts, b)
	r := st.r
	if st.status != 200 || st.header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", st.status, st.header.Get("Content-Type"))
	}
	if name, data := nextEvent(t, r); name != "ready" || !strings.Contains(data, id) {
		t.Fatalf("first event %q %q", name, data)
	}

	// A message delivered by the email engine reaches the stream.
	res, err := s.mailer(t).Ingest(context.Background(), ingestMessage(addr, strings.Repeat("a", 64)), nil)
	if err != nil {
		t.Fatal(err)
	}
	name, data := nextEvent(t, r)
	if name != "message" || !strings.Contains(data, res.ID) || !strings.Contains(data, id) {
		t.Fatalf("message event %q %q", name, data)
	}
	if strings.Contains(data, "Greetings") {
		t.Fatal("event leaked message content")
	}
	// Reading or deleting notifies other tabs.
	b.do(t, "GET", "/api/v1/messages/"+res.ID, nil)
	if name, _ := nextEvent(t, r); name != "changed" {
		t.Fatalf("read event %q", name)
	}

	// Another browser's mailbox events never reach this stream.
	other := s.browser("127.0.0.2")
	otherAddr := s.mailboxAddress(t, other, other.create(t))
	if _, err := s.mailer(t).Ingest(context.Background(), ingestMessage(otherAddr, strings.Repeat("b", 64)), nil); err != nil {
		t.Fatal(err)
	}
	expect(t, b.do(t, "DELETE", "/api/v1/messages/"+res.ID, nil), 204, "")
	if name, data := nextEvent(t, r); name != "changed" || !strings.Contains(data, id) {
		t.Fatalf("expected own change event, got %q %q", name, data)
	}

	// Per-client limit (2 in tests): the third concurrent stream is refused.
	openStream(t, ts, b)
	if st := openStream(t, ts, b); st.status != http.StatusTooManyRequests {
		t.Fatalf("third stream: %d", st.status)
	}

	// Shutdown ends open streams.
	s.events.Close()
	for {
		if _, err := r.ReadString('\n'); err != nil {
			break
		}
	}
}

func TestHTMLOnlyMessageShownAsText(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	msg := ingestMessage(s.mailboxAddress(t, b, id), strings.Repeat("c", 64))
	html := `<p>Hello <b>there</b></p><script>steal()</script><p><a href="https://example.org">Link</a></p>`
	msg.TextBody, msg.HTMLBody = nil, &html
	res, err := s.mailer(t).Ingest(context.Background(), msg, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := b.do(t, "GET", "/api/v1/messages/"+res.ID, nil).data()
	if m["text_body"] != "Hello there\n\nLink <https://example.org>" || m["text_from_html"] != true || m["has_html"] != true {
		t.Fatalf("message = %v", m)
	}
}
