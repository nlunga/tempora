package htmltext

import (
	"strings"
	"testing"
)

func TestToText(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"paragraphs":          {"<p>Hello</p><p>World</p>", "Hello\n\nWorld"},
		"br and div":          {"<div>a<br>b</div><div>c</div>", "a\nb\nc"},
		"whitespace":          {"<p>  many   \n spaces\t here </p>", "many spaces here"},
		"inline":              {"<p>Hi <b>bold</b> and <i>it</i>.</p>", "Hi bold and it."},
		"entities":            {"<p>Tom &amp; Jerry &lt;3 &copy; &#8364;5</p>", "Tom & Jerry <3 © €5"},
		"lists":               {"<ul><li>one</li><li>two</li></ul>", "• one\n• two"},
		"table":               {"<table><tr><td>a</td><td>b</td></tr><tr><td>c</td></tr></table>", "a b\nc"},
		"links":               {`<p>Go to <a href="https://example.org/x">our site</a> now</p>`, "Go to our site <https://example.org/x> now"},
		"link text is url":    {`<a href="https://example.org/">https://example.org/</a>`, "https://example.org/"},
		"unsafe links hidden": {`<a href="javascript:alert(1)">click</a> <a href="data:text/html,x">d</a>`, "click d"},
		"mailto":              {`<a href="mailto:a@b.test">mail us</a>`, "mail us <mailto:a@b.test>"},
		"skipped":             {"<head><title>T</title><style>p{}</style></head><script>evil()</script><p>body</p>", "body"},
		"img alt":             {`<p><img src="https://t.example/p.gif" alt="Logo"> text</p>`, "[Logo] text"},
		"pre":                 {"<pre>line 1\n  indented</pre><p>after</p>", "line 1\n  indented\n\nafter"},
		"malformed":           {"<p>unclosed <b>bold <div>x", "unclosed bold\nx"},
		"plain":               {"just text", "just text"},
	}
	for name, c := range cases {
		if got := ToText(c.in, 1<<20); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestToTextTruncates(t *testing.T) {
	got := ToText("<p>"+strings.Repeat("é", 100)+"</p>", 51)
	if !strings.HasSuffix(got, TruncationNotice) {
		t.Fatalf("no notice: %q", got)
	}
	body := strings.TrimSuffix(got, TruncationNotice)
	if len(body) > 51 || !strings.HasPrefix(body, "éé") || strings.ToValidUTF8(body, "") != body {
		t.Fatalf("bad truncation (%d bytes): %q", len(body), body)
	}
}

func TestNoMarkupSurvives(t *testing.T) {
	got := ToText(`<p onclick="x()">a</p><iframe src="https://evil"></iframe><svg><script>x</script></svg><style>b{}</style>`, 1<<20)
	if strings.ContainsAny(got, "<>") || strings.Contains(got, "onclick") || strings.Contains(got, "script") {
		t.Fatalf("markup leaked: %q", got)
	}
}
