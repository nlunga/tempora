package httpapi

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

// Security regression tests that cut across endpoints: injection and
// traversal attempts must be treated as data and never widen access.

func TestSearchTreatsQueryAsLiteralText(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	id := b.create(t)
	addr := s.mailboxAddress(t, b, id)
	client := s.mailer(t)
	ctx := context.Background()
	for i, subject := range []string{"Invoice 100% paid", "Plain hello", "under_score report"} {
		msg := ingestMessage(addr, strings.Repeat(string(rune('a'+i)), 64))
		msg.Subject = subject
		if _, err := client.Ingest(ctx, msg, nil); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string) int {
		r := b.do(t, "GET", "/api/v1/inbox/"+id+"?q="+url.QueryEscape(q), nil)
		if r.Code != 200 {
			t.Fatalf("q=%q: status %d %s", q, r.Code, r.Body.String())
		}
		return len(r.data()["messages"].([]any))
	}
	for q, want := range map[string]int{
		"%":                              1, // only the subject containing a literal %
		"_":                              1, // only the subject containing a literal _
		"' OR 1=1 --":                    0,
		"\"; DROP TABLE email_messages;": 0,
		`\`:                              0,
		"plain":                          1,
	} {
		if got := count(q); got != want {
			t.Errorf("q=%q matched %d messages, want %d", q, got, want)
		}
	}
	if got := count(""); got != 3 {
		t.Fatalf("all messages = %d after injection attempts, want 3 (table intact)", got)
	}
}

func TestTraversalAndInjectionInResourceIDs(t *testing.T) {
	s := newServer(t, false, testLimits())
	b := s.browser("203.0.113.1")
	b.create(t)
	for _, id := range []string{
		"..%2F..%2Fetc%2Fpasswd", "%2e%2e%2f%2e%2e%2f", "..%5C..%5Cwindows", "%00", "'%20OR%20'1'%3D'1",
		strings.Repeat("A", 26), strings.Repeat("0", 27),
	} {
		for _, p := range []struct{ path, code string }{
			{"/api/v1/messages/" + id, "message_not_found"},
			{"/api/v1/attachments/" + id, "attachment_not_found"},
			{"/api/v1/inbox/" + id, "mailbox_not_found"},
		} {
			r := b.do(t, "GET", p.path, nil)
			if r.Code != 404 && r.Code != 400 {
				t.Errorf("%s: status %d, want 404/400", p.path, r.Code)
			}
			if r.Code == 404 && r.errCode() != p.code && r.errCode() != "not_found" {
				t.Errorf("%s: code %q", p.path, r.errCode())
			}
		}
	}
}
