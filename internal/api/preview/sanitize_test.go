package preview

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// forbidden are substrings that must never survive sanitization, checked
// case-insensitively against the rendered output.
var forbidden = []string{
	"<script", "javascript:", "vbscript:", "onerror", "onload", "onclick", "onmouseover", "onfocus",
	"<iframe", "<object", "<embed", "<svg", "<math", "<form", "<input", "<button", "<meta", "<link",
	"<base", "expression(", "@import", "-moz-binding", "srcset", "<style", "data:text", "position:fixed",
	"position:absolute", "<textarea", "formaction", "<template", "<noscript", "srcdoc",
}

func assertClean(t *testing.T, name, out string) {
	t.Helper()
	lower := strings.ToLower(out)
	for _, f := range forbidden {
		if strings.Contains(lower, f) {
			t.Errorf("%s: output contains %q:\n%s", name, f, out)
		}
	}
}

func TestSanitizeRemovesActiveContent(t *testing.T) {
	cases := map[string]string{
		"script":            `<p>hi</p><script>alert(1)</script>`,
		"script uppercase":  `<SCRIPT SRC=//evil/x.js></SCRIPT>`,
		"event handler":     `<img src=x onerror=alert(1)><b onmouseover="alert(1)">x</b>`,
		"js href":           `<a href="javascript:alert(1)">x</a>`,
		"js href entities":  `<a href="&#106;avascript:alert(1)">x</a>`,
		"js href tab":       "<a href=\"java\tscript:alert(1)\">x</a>",
		"js href spaces":    `<a href="  JaVaScRiPt:alert(1)">x</a>`,
		"vbscript":          `<a href="vbscript:msgbox(1)">x</a>`,
		"data html link":    `<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>`,
		"iframe":            `<iframe src="https://evil.example"></iframe><iframe srcdoc="<script>alert(1)</script>"></iframe>`,
		"object embed":      `<object data="x.swf"></object><embed src="x.swf">`,
		"svg script":        `<svg><script>alert(1)</script><a xlink:href="javascript:alert(1)"><text>x</text></a></svg>`,
		"svg onload":        `<svg onload=alert(1)>`,
		"math":              `<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`,
		"form":              `<form action="https://evil.example"><input name=p><button formaction="https://evil.example">go</button></form>`,
		"meta refresh":      `<meta http-equiv="refresh" content="0;url=https://evil.example">`,
		"base":              `<base href="https://evil.example/">`,
		"link stylesheet":   `<link rel=stylesheet href="https://evil.example/x.css">`,
		"style expression":  `<div style="width: expression(alert(1))">x</div>`,
		"style js url":      `<div style="background:url(javascript:alert(1))">x</div>`,
		"style binding":     `<div style="-moz-binding:url(https://evil.example/x.xml#x)">x</div>`,
		"style escape":      `<div style="background:u\72l(https://evil.example)">x</div>`,
		"style comment":     `<div style="back/**/ground:url(https://evil.example)">x</div>`,
		"position fixed":    `<div style="position:fixed;top:0;left:0;width:100%">fake bar</div>`,
		"style import":      `<style>@import url(https://evil.example/x.css); p{color:red}</style>`,
		"style breakout":    `<style>p{color:red}</style><style>x{}</style><script>alert(1)</script>`,
		"style end tag":     `<style>p{color:red}</style ><img src=x onerror=alert(1)>`,
		"style font-face":   `<style>@font-face{font-family:x;src:url(https://evil.example/f.woff)}</style>`,
		"style fixed rule":  `<style>.x{position:fixed;top:0}</style><div class=x>x</div>`,
		"template":          `<template><script>alert(1)</script></template>`,
		"noscript":          `<noscript><img src=x onerror=alert(1)></noscript>`,
		"textarea":          `<textarea><script>alert(1)</script></textarea>`,
		"srcset":            `<img src="https://a.example/x.png" srcset="https://evil.example/1.png 1x">`,
		"comment":           `<!--<script>alert(1)</script>--><p>x</p>`,
		"conditional":       `<!--[if mso]><script>alert(1)</script><![endif]-->`,
		"unclosed attr":     `<a href="https://ok.example" title='x onclick=alert(1)//>x</a>`,
		"background attr":   `<table background="javascript:alert(1)"><tr><td>x</td></tr></table>`,
		"data svg img":      `<img src="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+">`,
		"mutation xss":      `<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
		"xmp":               `<xmp><script>alert(1)</script></xmp>`,
		"office namespaced": `<o:p onclick="alert(1)">x</o:p><v:rect style="behavior:url(#default#VML)"></v:rect>`,
	}
	for name, in := range cases {
		for _, remote := range []bool{false, true} {
			res := Sanitize(in, Options{RemoteImages: remote})
			assertClean(t, name, res.Body)
			assertClean(t, name+" (styles)", res.Styles)
			if strings.Contains(strings.ToLower(res.Styles), "</") {
				t.Errorf("%s: stylesheet can close its element: %q", name, res.Styles)
			}
		}
	}
}

func TestSanitizeOutputReparsesSafely(t *testing.T) {
	// Rendering then re-parsing must not create new elements or handlers
	// (mutation XSS): every element in the re-parsed output is allowed.
	inputs := []string{
		`<p title="</p><script>alert(1)</script>">x</p>`,
		`<table><tr><td><a href="https://x.example">a<table><img src=x onerror=alert(1)></table></a></td></tr></table>`,
		`<select><option><img src=x onerror=alert(1)></option></select>`,
		`<pre>\n<b>x</b></pre>`,
		`<div><style><img src=x onerror=alert(1)></style></div>`,
		`<img src="x" alt="&quot; onerror=&quot;alert(1)">`,
	}
	for _, in := range inputs {
		out := Sanitize(in, Options{}).Body
		doc, err := html.Parse(strings.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.DataAtom != 0 &&
				!allowedElements[n.DataAtom] && n.Data != "html" && n.Data != "head" && n.Data != "body" {
				t.Errorf("re-parse of %q produced <%s>: %s", in, n.Data, out)
			}
			for _, a := range n.Attr {
				if strings.HasPrefix(strings.ToLower(a.Key), "on") {
					t.Errorf("re-parse of %q produced handler %s: %s", in, a.Key, out)
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	}
}

func TestSanitizeKeepsEmailFormatting(t *testing.T) {
	in := `<html><head><style>
		/* layout */
		body { background-color: #f4f4f4; }
		.btn > a { color: #fff !important; font-family: "Helvetica Neue", Arial; }
		@media only screen and (max-width: 600px) { .col { width: 100% !important; } }
	</style></head>
	<body bgcolor="#f4f4f4" style="margin:0">
	<table width="600" cellpadding="0" cellspacing="0" align="center" style="border-collapse:collapse">
	<tr><td class="col" style="padding: 12px 24px; font-size:16px">
	<h1 style="color:#333">Welcome</h1><p>Hello <b>Ada</b>, <a href="https://example.org/confirm?t=1&amp;u=2">confirm</a>.</p>
	<a href="mailto:help@example.org">help</a> <a href="#top">top</a>
	</td></tr></table></body></html>`
	res := Sanitize(in, Options{})
	for _, want := range []string{
		`<table width="600" cellpadding="0" cellspacing="0" align="center" style="border-collapse:collapse">`,
		`<td class="col" style="padding:12px 24px;font-size:16px">`,
		`<h1 style="color:#333">Welcome</h1>`,
		`href="https://example.org/confirm?t=1&amp;u=2"`,
		`target="_blank" rel="noopener noreferrer nofollow"`,
		`href="mailto:help@example.org"`, `href="#top"`,
		`<div bgcolor="#f4f4f4" style="margin:0">`,
	} {
		if !strings.Contains(res.Body, want) {
			t.Errorf("body missing %s\n%s", want, res.Body)
		}
	}
	for _, want := range []string{
		`body{background-color:#f4f4f4}`,
		`.btn > a{color:#fff !important;font-family:"Helvetica Neue", Arial}`,
		`@media only screen and (max-width: 600px){.col{width:100% !important}}`,
	} {
		if !strings.Contains(res.Styles, want) {
			t.Errorf("styles missing %s\n%s", want, res.Styles)
		}
	}
}

func TestSanitizeImages(t *testing.T) {
	in := `<img src="https://track.example/p.gif?u=1" width="1" height="1" alt="">` +
		`<img src="//cdn.example/logo.png" alt="Logo">` +
		`<img src="cid:logo@x" alt="inline"><img src="cid:missing@x">` +
		`<img src="data:image/png;base64,iVBORw0KGgo=">` +
		`<table><tr><td background="https://img.example/bg.png">x</td></tr></table>` +
		`<div style="background-image:url('https://img.example/a.png');color:red">y</div>` +
		`<div style="background:url(cid:logo@x) no-repeat">z</div>`
	inline := func(cid string) (string, bool) {
		if cid == "logo@x" {
			return "/v/T/i/ATT", true
		}
		return "", false
	}

	blocked := Sanitize(in, Options{Inline: inline})
	if blocked.RemoteImages != 4 {
		t.Errorf("remote images counted = %d, want 4", blocked.RemoteImages)
	}
	if strings.Contains(blocked.Body, "example/") {
		t.Errorf("remote URL kept while blocked:\n%s", blocked.Body)
	}
	for _, want := range []string{
		`<img src="/v/T/i/ATT" alt="inline" referrerpolicy="no-referrer"/>`,
		`src="data:image/png;base64,iVBORw0KGgo="`,
		`style="color:red"`,
		`style="background:url(&#39;/v/T/i/ATT&#39;) no-repeat"`,
		`<img width="1" height="1" alt="" referrerpolicy="no-referrer"/>`,
	} {
		if !strings.Contains(blocked.Body, want) {
			t.Errorf("blocked: missing %s\n%s", want, blocked.Body)
		}
	}

	allowed := Sanitize(in, Options{Inline: inline, RemoteImages: true})
	for _, want := range []string{
		`src="https://track.example/p.gif?u=1"`, `src="https://cdn.example/logo.png"`,
		`background="https://img.example/bg.png"`, `url(&#39;https://img.example/a.png&#39;)`,
	} {
		if !strings.Contains(allowed.Body, want) {
			t.Errorf("allowed: missing %s\n%s", want, allowed.Body)
		}
	}
}

func TestSanitizeMalformedAndDeepInput(t *testing.T) {
	deep := strings.Repeat("<div>", 5000) + "deep text" + strings.Repeat("</div>", 5000)
	res := Sanitize(deep, Options{})
	if !strings.Contains(res.Body, "deep text") {
		t.Error("deep content lost")
	}
	if n := strings.Count(res.Body, "<div>"); n > maxDepth {
		t.Errorf("nesting not bounded: %d divs", n)
	}
	// Within the parser's limit, output nesting is capped at maxDepth.
	mid := strings.Repeat("<span>", 400) + "mid text" + strings.Repeat("</span>", 400)
	res = Sanitize(mid, Options{})
	if !strings.Contains(res.Body, "mid text") {
		t.Error("nested content lost")
	}
	if n := strings.Count(res.Body, "<span>"); n > maxDepth {
		t.Errorf("nesting not bounded: %d spans", n)
	}
	for _, in := range []string{"", "<", "<<<>>>", "<a href=", "<style>{{{{", "<style>@media{", "\x00<p>\x00</p>"} {
		_ = Sanitize(in, Options{}) // must not panic
	}
}
