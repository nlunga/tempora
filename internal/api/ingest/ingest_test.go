package ingest

import (
	"strings"
	"testing"
)

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{
		"report.pdf":             "report.pdf",
		"../../etc/passwd":       "passwd",
		`C:\Users\x\evil.exe`:    "evil.exe",
		"  .hidden ":             "hidden",
		"a\x00b\r\nc.txt":        "a b  c.txt",
		"inv\u200Boice.pdf":      "invoice.pdf",
		"":                       "attachment",
		"...":                    "attachment",
		"résumé.pdf":             "résumé.pdf",
		"x\u202Egpj.exe":         "xgpj.exe", // right-to-left override removed
		strings.Repeat("a", 300): strings.Repeat("a", 200),
	}
	for in, want := range cases {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeContentType(t *testing.T) {
	cases := map[string]string{
		"Image/PNG":                  "image/png",
		"text/plain; charset=utf-8":  "text/plain",
		"":                           "application/octet-stream",
		"not a type":                 "application/octet-stream",
		"text/html\r\nX-Injected: 1": "application/octet-stream",
	}
	for in, want := range cases {
		if got := NormalizeContentType(in); got != want {
			t.Errorf("NormalizeContentType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSnippet(t *testing.T) {
	text := "  Hello\n\n  world  "
	html := "<style>p{}</style><p>Hi&nbsp;<b>there</b></p><script>x()</script>"
	if got := Snippet(&text, &html); got != "Hello world" {
		t.Errorf("text snippet = %q", got)
	}
	if got := Snippet(nil, &html); got != "Hi there" {
		t.Errorf("html snippet = %q", got)
	}
	long := strings.Repeat("word ", 100)
	if got := Snippet(&long, nil); len([]rune(got)) > 201 {
		t.Errorf("snippet too long: %d", len(got))
	}
	if Snippet(nil, nil) != "" {
		t.Error("empty snippet")
	}
}

func TestValidIngestKey(t *testing.T) {
	if !validIngestKey(strings.Repeat("0a", 32)) || validIngestKey(strings.Repeat("A", 64)) ||
		validIngestKey("abc") || validIngestKey(strings.Repeat("g", 64)) {
		t.Fatal("ingest key validation wrong")
	}
}
