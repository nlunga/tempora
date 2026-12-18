package preview

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// FuzzSanitize checks invariants on arbitrary input: after rendering and
// re-parsing, only allowlisted elements exist, no event handlers or
// script URLs appear, and stylesheets cannot close their element.
func FuzzSanitize(f *testing.F) {
	for _, s := range []string{
		`<p>hi</p>`, `<img src=x onerror=alert(1)>`, `<a href="javascript:x">`, `<style>a{color:red}</style>`,
		`<svg><script>x</script></svg>`, `<table><td background="https://x/y.png">`, `<math><mtext><table><mglyph><style><img src=x onerror=a()>`,
		`<noscript><p title="</noscript><img src=x onerror=alert(1)>">`, `<div style="background:url(cid:a)">`,
	} {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, in string, remote bool) {
		res := Sanitize(in, Options{RemoteImages: remote, Inline: func(string) (string, bool) { return "/v/t/i/a", true }})
		if strings.Contains(strings.ToLower(res.Styles), "</") {
			t.Fatalf("stylesheet can close its element: %q", res.Styles)
		}
		doc, err := html.Parse(strings.NewReader(Document(res)))
		if err != nil {
			return // pathological nesting the parser refuses
		}
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode {
				switch {
				case n.Data == "html" || n.Data == "head" || n.Data == "body" || n.Data == "meta" || n.Data == "style":
				case !allowedElements[n.DataAtom]:
					t.Fatalf("element <%s> in output for %q", n.Data, in)
				}
				for _, a := range n.Attr {
					k, v := strings.ToLower(a.Key), strings.ToLower(strings.TrimSpace(a.Val))
					if strings.HasPrefix(k, "on") || k == "srcset" || k == "formaction" {
						t.Fatalf("attribute %s in output for %q", k, in)
					}
					if (k == "href" || k == "src" || k == "background") && !safeOutputURL(v) {
						t.Fatalf("unsafe %s=%q in output for %q", k, a.Val, in)
					}
					if !remote && (k == "src" || k == "background") && strings.HasPrefix(v, "http") {
						t.Fatalf("remote image kept while blocked: %q", a.Val)
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	})
}

// safeOutputURL reports whether a (lowercased) URL attribute value uses a
// scheme the sanitizer may emit.
func safeOutputURL(v string) bool {
	for _, p := range []string{"http://", "https://", "mailto:", "#", "/v/", "data:image/"} {
		if strings.HasPrefix(v, p) {
			return true
		}
	}
	return false
}
