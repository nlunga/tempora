package parse

import (
	"os"
	"strings"
	"testing"
)

func parseString(t *testing.T, raw string, lim Limits) *Result {
	t.Helper()
	raw = strings.ReplaceAll(raw, "\n", "\r\n")
	res, err := Parse(strings.NewReader(raw), int64(len(raw)), t.TempDir(), lim)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(res.Cleanup)
	return res
}

func limits() Limits { return DefaultLimits(1<<20, 5) }

func body(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func fileContent(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPlainTextWithEncodedHeaders(t *testing.T) {
	res := parseString(t, `From: =?UTF-8?B?SsO8cmdlbiBNw7xsbGVy?= <jurgen@example.org>
To: Someone <k7m2@alpha.test>
Subject: =?ISO-8859-1?Q?Caf=E9_cr=E8me?= and =?UTF-8?B?8J+Ygw==?=
Date: Tue, 01 Jan 2030 10:00:00 +0200
Message-ID: <abc123@example.org>
Content-Type: text/plain; charset=utf-8

Hello there.
`, limits())
	m := res.Message
	if m.FromName != "Jürgen Müller" || m.FromAddress != "jurgen@example.org" {
		t.Errorf("from = %q <%q>", m.FromName, m.FromAddress)
	}
	if m.Subject != "Café crème and 😃" {
		t.Errorf("subject = %q", m.Subject)
	}
	if m.MessageID != "abc123@example.org" || m.SentAt == nil || m.SentAt.Hour() != 8 {
		t.Errorf("message id %q, sent %v", m.MessageID, m.SentAt)
	}
	if !strings.Contains(m.ToAddress, "k7m2@alpha.test") {
		t.Errorf("to = %q", m.ToAddress)
	}
	if body(m.TextBody) != "Hello there.\r\n" || m.HTMLBody != nil || res.Malformed {
		t.Errorf("text %q html %v malformed %v", body(m.TextBody), m.HTMLBody, res.Malformed)
	}
}

func TestAlternativeTextAndHTML(t *testing.T) {
	res := parseString(t, `From: a@example.org
Subject: alt
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="b1"

--b1
Content-Type: text/plain; charset=iso-8859-1
Content-Transfer-Encoding: quoted-printable

Gr=FC=DFe
--b1
Content-Type: text/html; charset=utf-8
Content-Transfer-Encoding: base64

PHA+PGI+SGk8L2I+PC9wPg==
--b1--
`, limits())
	if body(res.Message.TextBody) != "Grüße" {
		t.Errorf("text = %q", body(res.Message.TextBody))
	}
	if body(res.Message.HTMLBody) != "<p><b>Hi</b></p>" {
		t.Errorf("html = %q", body(res.Message.HTMLBody))
	}
}

func TestAttachmentsInlineAndLimits(t *testing.T) {
	big := strings.Repeat("A", 2000) // decodes to 1500 bytes
	raw := `From: a@example.org
Subject: files
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: multipart/related; boundary="rel"

--rel
Content-Type: text/html

<img src="cid:logo@x">
--rel
Content-Type: image/png
Content-ID: <logo@x>
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--rel--
--mix
Content-Type: application/pdf; name="ignored.pdf"
Content-Disposition: attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf
Content-Transfer-Encoding: base64

JVBERi0xLjQ=
--mix
Content-Type: application/octet-stream
Content-Disposition: attachment; filename="=?UTF-8?B?w6l0w6kudHh0?="
Content-Transfer-Encoding: base64

c3VtbWVy
--mix
Content-Type: application/octet-stream
Content-Disposition: attachment; filename="big.bin"
Content-Transfer-Encoding: base64

` + big + `
--mix
Content-Type: message/rfc822

Subject: inner

inner body
--mix--
`
	lim := limits()
	lim.MaxAttachmentBytes = 1000
	res := parseString(t, raw, lim)
	m := res.Message
	if len(m.Attachments) != 4 || len(res.Files) != 4 || m.OmittedAttachments != 1 {
		t.Fatalf("attachments %+v omitted %d", m.Attachments, m.OmittedAttachments)
	}
	logo := m.Attachments[0]
	if !logo.Inline || logo.ContentID != "logo@x" || logo.ContentType != "image/png" || logo.SizeBytes != 8 {
		t.Errorf("inline image = %+v", logo)
	}
	if fileContent(t, res.Files[0]) != "\x89PNG\r\n\x1a\n" {
		t.Errorf("inline image content wrong")
	}
	if m.Attachments[1].Filename != "résumé.pdf" || m.Attachments[1].Inline || fileContent(t, res.Files[1]) != "%PDF-1.4" {
		t.Errorf("pdf = %+v", m.Attachments[1])
	}
	if m.Attachments[2].Filename != "été.txt" || fileContent(t, res.Files[2]) != "summer" {
		t.Errorf("RFC 2047 filename = %+v", m.Attachments[2])
	}
	if m.Attachments[3].Filename != "attached-message.eml" || m.Attachments[3].ContentType != "message/rfc822" {
		t.Errorf("attached message = %+v", m.Attachments[3])
	}
	if body(m.HTMLBody) != `<img src="cid:logo@x">` {
		t.Errorf("html = %q", body(m.HTMLBody))
	}
}

func TestAttachmentCountLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("From: a@example.org\nContent-Type: multipart/mixed; boundary=x\n\n")
	for i := 0; i < 8; i++ {
		b.WriteString("--x\nContent-Disposition: attachment; filename=f.txt\n\ndata\n")
	}
	b.WriteString("--x--\n")
	res := parseString(t, b.String(), limits()) // MaxAttachments = 5
	if len(res.Message.Attachments) != 5 || res.Message.OmittedAttachments != 3 {
		t.Fatalf("kept %d, omitted %d", len(res.Message.Attachments), res.Message.OmittedAttachments)
	}
}

func TestBodyTruncation(t *testing.T) {
	lim := limits()
	lim.MaxTextBytes = 100
	res := parseString(t, "From: a@example.org\n\n"+strings.Repeat("x", 500), lim)
	got := body(res.Message.TextBody)
	if !strings.HasPrefix(got, strings.Repeat("x", 100)) || !strings.HasSuffix(got, TruncationNotice) ||
		len(got) != 100+len(TruncationNotice) {
		t.Fatalf("truncated body len %d: %q", len(got), got[:20])
	}
}

func TestUnknownCharsetAndInvalidUTF8(t *testing.T) {
	res := parseString(t, "From: a@example.org\nSubject: x\nContent-Type: text/plain; charset=x-made-up\n\nok \xff\xfe bytes\n", limits())
	got := body(res.Message.TextBody)
	if !strings.Contains(got, "ok") || !strings.Contains(got, "�") || !utf8Valid(got) {
		t.Fatalf("body = %q", got)
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "") == s }

func TestMalformedMessagesNeverFail(t *testing.T) {
	cases := map[string]string{
		"unterminated multipart": "From: a@example.org\nContent-Type: multipart/mixed; boundary=zz\n\n--zz\nContent-Type: text/plain\n\npartial text",
		"bad base64":             "From: a@example.org\nContent-Type: multipart/mixed; boundary=q\n\n--q\nContent-Disposition: attachment; filename=a.bin\nContent-Transfer-Encoding: base64\n\n!!!not base64!!!\n--q--\n",
		"missing boundary":       "From: a@example.org\nContent-Type: multipart/mixed\n\nbody without boundary",
		"garbage headers":        "\x00\x01\x02 not a header line\nmore junk\n",
		"no headers at all":      "\nJust a body.",
		"bad content type":       "From: a@example.org\nContent-Type: ;;;===\n\ntext",
		"binary junk":            strings.Repeat("\xff\x00\xfe", 300),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			res := parseString(t, raw, limits())
			if res.Message.TextBody == nil && res.Message.HTMLBody == nil && len(res.Message.Attachments) == 0 {
				t.Fatalf("nothing kept from a malformed message: %+v", res.Message)
			}
			if res.Message.TextBody != nil && !utf8Valid(*res.Message.TextBody) {
				t.Fatal("invalid UTF-8 in body")
			}
		})
	}
}

func TestNestingAndPartLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("From: a@example.org\n")
	depth := 30
	for i := 0; i < depth; i++ {
		b.WriteString("Content-Type: multipart/mixed; boundary=b" + string(rune('a'+i%26)) + itoa(i) + "\n\n--b" + string(rune('a'+i%26)) + itoa(i) + "\n")
	}
	b.WriteString("Content-Type: text/plain\n\ndeep\n")
	res := parseString(t, b.String(), limits())
	if !res.Malformed {
		t.Fatal("excessive nesting not flagged")
	}

	var many strings.Builder
	many.WriteString("From: a@example.org\nContent-Type: multipart/mixed; boundary=m\n\n")
	for i := 0; i < 500; i++ {
		many.WriteString("--m\nContent-Type: text/plain\n\nx\n")
	}
	many.WriteString("--m--\n")
	lim := limits()
	res = parseString(t, many.String(), lim)
	if !res.Malformed || strings.Count(body(res.Message.TextBody), "x") >= 500 {
		t.Fatal("part limit not enforced")
	}
}

func itoa(i int) string {
	return strings.TrimLeft(string([]byte{byte('0' + i/10), byte('0' + i%10)}), "0")
}

func TestHTMLOnly(t *testing.T) {
	res := parseString(t, "From: a@example.org\nContent-Type: text/html\n\n<p>Hi</p>", limits())
	if res.Message.TextBody != nil || body(res.Message.HTMLBody) != "<p>Hi</p>" {
		t.Fatalf("text %v html %q", res.Message.TextBody, body(res.Message.HTMLBody))
	}
}
