// Package preview renders untrusted email HTML for the isolated preview
// origin: an allowlist sanitizer, single-use preview tickets, and the
// HTTP handler for the cookieless preview listener.
//
// Sanitization is the first layer. The second is the preview origin itself:
// a separate site that never sees application cookies, served with a
// script-free CSP (including the CSP sandbox directive) and framed by the
// application in a sandboxed iframe.
package preview

import (
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/nlunga/tempora/internal/api/htmltext"
)

// Options control how a message is rendered.
type Options struct {
	// RemoteImages keeps http(s) images. When false they are removed and
	// only counted, so opening a message cannot notify the sender.
	RemoteImages bool
	// Inline maps a Content-ID (as written after "cid:") to a URL that
	// serves that inline part on the preview origin.
	Inline func(cid string) (string, bool)
}

// Result is sanitized HTML ready to place in a preview document.
type Result struct {
	Body   string // sanitized body content
	Styles string // sanitized CSS from the message's <style> elements
	// RemoteImages counts remote image references found (kept or not).
	RemoteImages int
}

// maxDepth bounds element nesting in the output; deeper content is kept as
// text only.
const maxDepth = 128

// Elements whose content is dropped entirely.
var dropWithContent = map[atom.Atom]bool{
	atom.Script: true, atom.Noscript: true, atom.Template: true, atom.Iframe: true, atom.Frame: true,
	atom.Frameset: true, atom.Object: true, atom.Embed: true, atom.Applet: true, atom.Audio: true,
	atom.Video: true, atom.Canvas: true, atom.Map: true, atom.Title: true, atom.Meta: true, atom.Link: true,
	atom.Base: true, atom.Select: true, atom.Textarea: true, atom.Button: true, atom.Input: true,
	atom.Option: true, atom.Optgroup: true, atom.Datalist: true, atom.Output: true, atom.Progress: true,
	atom.Meter: true, atom.Dialog: true, atom.Param: true, atom.Source: true, atom.Track: true,
	atom.Svg: true, atom.Math: true, atom.Xmp: true, atom.Plaintext: true, atom.Noembed: true,
	atom.Noframes: true, atom.Keygen: true, atom.Menu: true,
}

// Elements kept (with filtered attributes).
var allowedElements = func() map[atom.Atom]bool {
	m := map[atom.Atom]bool{}
	for _, a := range []atom.Atom{
		atom.A, atom.Abbr, atom.Address, atom.Article, atom.Aside, atom.B, atom.Bdi, atom.Bdo, atom.Big,
		atom.Blockquote, atom.Br, atom.Caption, atom.Center, atom.Cite, atom.Code, atom.Col, atom.Colgroup,
		atom.Dd, atom.Del, atom.Details, atom.Dfn, atom.Div, atom.Dl, atom.Dt, atom.Em, atom.Figcaption,
		atom.Figure, atom.Font, atom.Footer, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.Header, atom.Hr, atom.I, atom.Img, atom.Ins, atom.Kbd, atom.Li, atom.Main, atom.Mark,
		atom.Nav, atom.Ol, atom.P, atom.Pre, atom.Q, atom.Rp, atom.Rt, atom.Ruby, atom.S, atom.Samp,
		atom.Section, atom.Small, atom.Span, atom.Strike, atom.Strong, atom.Sub, atom.Summary, atom.Sup,
		atom.Table, atom.Tbody, atom.Td, atom.Tfoot, atom.Th, atom.Thead, atom.Time, atom.Tr, atom.Tt,
		atom.U, atom.Ul, atom.Var, atom.Wbr,
	} {
		m[a] = true
	}
	return m
}()

// Presentational attributes kept on any allowed element. URL-valued
// attributes are handled separately.
var allowedAttrs = func() map[string]bool {
	m := map[string]bool{}
	for _, a := range strings.Fields(`align valign bgcolor border cellpadding cellspacing width height color
		face size dir lang title colspan rowspan span start type reversed nowrap abbr headers scope
		summary hspace vspace clear alt class id datetime open`) {
		m[a] = true
	}
	return m
}()

// Sanitize parses untrusted HTML and returns only allowlisted content.
func Sanitize(src string, opt Options) Result {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		// The parser refuses pathological nesting; fall back to the text
		// content so the message is still readable.
		return Result{Body: "<pre>" + html.EscapeString(htmltext.ToText(src, len(src)+1)) + "</pre>"}
	}
	s := &sanitizer{opt: opt}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	s.walk(doc, root, 0)
	var b strings.Builder
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if err := html.Render(&b, c); err != nil {
			return Result{}
		}
	}
	return Result{Body: b.String(), Styles: s.styles.String(), RemoteImages: s.remote}
}

type sanitizer struct {
	opt    Options
	styles strings.Builder
	remote int
}

func (s *sanitizer) walk(n, out *html.Node, depth int) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			out.AppendChild(&html.Node{Type: html.TextNode, Data: c.Data})
		case html.ElementNode:
			s.element(c, out, depth)
		case html.DocumentNode:
			s.walk(c, out, depth)
		}
		// Comments (including Outlook conditional comments) and doctypes
		// are dropped.
	}
}

func (s *sanitizer) element(c, out *html.Node, depth int) {
	if c.Namespace != "" || dropWithContent[c.DataAtom] {
		return // SVG and MathML content, scripts, embeds, forms controls
	}
	if c.DataAtom == atom.Style {
		var css strings.Builder
		for t := c.FirstChild; t != nil; t = t.NextSibling {
			if t.Type == html.TextNode {
				css.WriteString(t.Data)
			}
		}
		s.styles.WriteString(sanitizeStylesheet(css.String(), s.resolveImage))
		return
	}
	tag := c.DataAtom
	if tag == atom.Body {
		tag = atom.Div // keep body styling (bgcolor, style) on a wrapper
	}
	if !allowedElements[tag] || depth >= maxDepth {
		// html, head, form, picture, unknown and Office elements (o:p...):
		// unwrap and keep their content.
		s.walk(c, out, depth)
		return
	}
	el := &html.Node{Type: html.ElementNode, Data: tag.String(), DataAtom: tag}
	s.attributes(c, el)
	out.AppendChild(el)
	s.walk(c, el, depth+1)
}

func (s *sanitizer) attributes(c, el *html.Node) {
	add := func(k, v string) { el.Attr = append(el.Attr, html.Attribute{Key: k, Val: v}) }
	for _, a := range c.Attr {
		if a.Namespace != "" || len(a.Val) > 4096 {
			continue
		}
		key := strings.ToLower(a.Key)
		switch {
		case key == "style":
			if css := sanitizeDeclarations(a.Val, s.resolveImage); css != "" {
				add("style", css)
			}
		case key == "href" && el.DataAtom == atom.A:
			if u, ok := safeLink(a.Val); ok {
				add("href", u)
			}
		case key == "src" && el.DataAtom == atom.Img:
			if u, ok := s.resolveImage(a.Val); ok {
				add("src", u)
			}
		case key == "background":
			if u, ok := s.resolveImage(a.Val); ok {
				add("background", u)
			}
		case key == "name" && el.DataAtom == atom.A:
			add("name", a.Val)
		case allowedAttrs[key]:
			add(key, a.Val)
		}
	}
	switch el.DataAtom {
	case atom.A:
		// Links open outside the sandboxed frame, without a referrer.
		add("target", "_blank")
		add("rel", "noopener noreferrer nofollow")
	case atom.Img:
		add("referrerpolicy", "no-referrer")
	}
}

// resolveImage decides what an image reference may load.
func (s *sanitizer) resolveImage(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	lower := strings.ToLower(v)
	switch {
	case strings.HasPrefix(lower, "cid:"):
		if s.opt.Inline == nil {
			return "", false
		}
		cid := strings.Trim(v[len("cid:"):], "<> ")
		if unescaped, err := url.PathUnescape(cid); err == nil {
			cid = unescaped
		}
		return s.opt.Inline(cid)
	case strings.HasPrefix(lower, "data:"):
		for _, t := range []string{"image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp"} {
			if strings.HasPrefix(lower, "data:"+t+";base64,") {
				return v, true
			}
		}
		return "", false
	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "//"):
		u, err := url.Parse(v)
		if err != nil || u.Host == "" {
			return "", false
		}
		if u.Scheme == "" {
			u.Scheme = "https"
		}
		s.remote++
		if !s.opt.RemoteImages {
			return "", false
		}
		return u.String(), true
	}
	return "", false
}

// safeLink allows only http(s), mailto and in-document links.
func safeLink(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if strings.HasPrefix(v, "#") {
		return v, len(v) > 1
	}
	u, err := url.Parse(v)
	if err != nil {
		return "", false // includes control characters ("java\tscript:")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return "", false
		}
		return u.String(), true
	case "mailto":
		return u.String(), true
	}
	return "", false
}
