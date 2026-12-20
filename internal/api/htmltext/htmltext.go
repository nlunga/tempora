// Package htmltext converts email HTML into readable plain text.
//
// It is used to show HTML-only emails on the trusted application origin,
// where email HTML must never be rendered: the output is plain text and is
// always displayed as text. Link destinations are kept visible next to the
// link text so a reader can see where a link really goes.
package htmltext

import (
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// TruncationNotice is appended when the output reaches its size limit.
const TruncationNotice = "\n\n[Text truncated]"

var blockTags = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Header: true,
	atom.Footer: true, atom.Table: true, atom.Tr: true, atom.Ul: true, atom.Ol: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Blockquote: true, atom.Pre: true, atom.Hr: true, atom.Center: true, atom.Address: true,
}

// skipTags hold content that is not part of the readable text.
var skipTags = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Head: true, atom.Title: true,
	atom.Noscript: true, atom.Template: true, atom.Svg: true, atom.Math: true,
}

type writer struct {
	b        strings.Builder
	max      int
	full     bool
	newlines int  // trailing newlines already written
	space    bool // a space is pending before the next word
}

func (w *writer) write(s string) {
	if w.full {
		return
	}
	if w.b.Len()+len(s) > w.max {
		cut := w.max - w.b.Len()
		for cut > 0 && cut < len(s) && !isRuneStart(s[cut]) {
			cut--
		}
		w.b.WriteString(s[:max(cut, 0)])
		w.full = true
		return
	}
	w.b.WriteString(s)
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

func (w *writer) text(s string, pre bool) {
	if pre {
		if s != "" {
			w.write(s)
			w.newlines = 0
			if strings.HasSuffix(s, "\n") {
				w.newlines = 1
			}
		}
		return
	}
	for i, word := range strings.Fields(s) {
		if (i > 0 || w.space || startsWithSpace(s)) && w.newlines == 0 && w.b.Len() > 0 {
			w.write(" ")
		}
		w.write(word)
		w.newlines, w.space = 0, false
	}
	if endsWithSpace(s) && strings.TrimSpace(s) != "" {
		w.space = true
	}
	if strings.TrimSpace(s) == "" && s != "" && w.newlines == 0 {
		w.space = true
	}
}

func startsWithSpace(s string) bool { return s != "" && strings.ContainsRune(" \t\r\n\f", rune(s[0])) }
func endsWithSpace(s string) bool {
	return s != "" && strings.ContainsRune(" \t\r\n\f", rune(s[len(s)-1]))
}

// newline ensures at least n trailing line breaks (n is 1 or 2).
func (w *writer) newline(n int) {
	if w.b.Len() == 0 {
		return
	}
	for w.newlines < n {
		w.write("\n")
		w.newlines++
	}
	w.space = false
}

// ToText converts src to plain text of at most maxBytes (plus the
// truncation notice).
func ToText(src string, maxBytes int) string {
	z := html.NewTokenizer(strings.NewReader(src))
	w := &writer{max: maxBytes}
	skip, pre := 0, 0
	var linkHref []string // stack: destination to show after each open <a>
	for !w.full {
		tt := z.Next()
		if tt == html.ErrorToken {
			break // end of input (or input the tokenizer cannot continue)
		}
		tok := z.Token()
		a := tok.DataAtom
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			if skipTags[a] {
				if tt == html.StartTagToken {
					skip++
				}
				continue
			}
			if skip > 0 {
				continue
			}
			switch {
			case a == atom.Br:
				w.write("\n")
				w.newlines++
				w.space = false
			case a == atom.Li:
				w.newline(1)
				w.write("• ")
				w.newlines = 0
			case a == atom.Td || a == atom.Th:
				w.space = true
			case a == atom.Img:
				if alt := attr(tok, "alt"); strings.TrimSpace(alt) != "" {
					w.text("["+strings.TrimSpace(alt)+"]", false)
				}
			case a == atom.A && tt == html.StartTagToken:
				linkHref = append(linkHref, safeHref(attr(tok, "href")))
			case blockTags[a]:
				if a == atom.Pre {
					pre++
				}
				w.newline(paragraphBreak(a))
			}
		case html.EndTagToken:
			if skipTags[a] {
				if skip > 0 {
					skip--
				}
				continue
			}
			if skip > 0 {
				continue
			}
			switch {
			case a == atom.A && len(linkHref) > 0:
				href := linkHref[len(linkHref)-1]
				linkHref = linkHref[:len(linkHref)-1]
				if href != "" && !strings.Contains(w.b.String()[max(0, w.b.Len()-len(href)-4):], href) {
					w.text(" <"+href+">", false)
				}
			case a == atom.Li:
				w.newline(1)
			case blockTags[a]:
				if a == atom.Pre && pre > 0 {
					pre--
				}
				w.newline(paragraphBreak(a))
			}
		case html.TextToken:
			if skip == 0 {
				w.text(tok.Data, pre > 0)
			}
		}
	}
	out := strings.TrimSpace(w.b.String())
	if w.full {
		out += TruncationNotice
	}
	return out
}

func paragraphBreak(a atom.Atom) int {
	switch a {
	case atom.Div, atom.Tr, atom.Center:
		return 1
	}
	return 2
}

func attr(t html.Token, name string) string {
	for _, a := range t.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

// safeHref returns web and mail links only; anything else (javascript:,
// data:, relative paths) is not shown.
func safeHref(h string) string {
	u, err := url.Parse(strings.TrimSpace(h))
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return ""
		}
		return u.String()
	case "mailto":
		return u.String()
	}
	return ""
}
