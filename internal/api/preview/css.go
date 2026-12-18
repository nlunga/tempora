package preview

import (
	"strings"
)

// CSS sanitization is allowlist-based: only known-harmless properties
// survive, values may not contain constructs that load resources or run
// code, and stylesheets keep only plain rules and @media blocks. The
// preview CSP (no remote fonts, styles or scripts; images only as allowed)
// is the second line of defence.

var allowedProperties = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Fields(`
		color background background-color background-image background-position background-repeat background-size
		border border-top border-right border-bottom border-left border-color border-style border-width
		border-top-color border-right-color border-bottom-color border-left-color
		border-top-style border-right-style border-bottom-style border-left-style
		border-top-width border-right-width border-bottom-width border-left-width
		border-radius border-top-left-radius border-top-right-radius border-bottom-left-radius border-bottom-right-radius
		border-collapse border-spacing box-shadow box-sizing caption-side clear
		direction display empty-cells float
		font font-family font-size font-style font-variant font-weight
		height max-height min-height width max-width min-width
		letter-spacing line-height list-style list-style-position list-style-type
		margin margin-top margin-right margin-bottom margin-left
		padding padding-top padding-right padding-bottom padding-left
		opacity outline overflow overflow-x overflow-y
		text-align text-decoration text-decoration-color text-decoration-line text-decoration-style
		text-indent text-overflow text-shadow text-transform table-layout
		vertical-align visibility white-space word-break word-spacing word-wrap overflow-wrap
		mso-line-height-rule mso-table-lspace mso-table-rspace
		position top right bottom left z-index
		gap row-gap column-gap align-items justify-content flex flex-direction flex-wrap
	`) {
		m[p] = true
	}
	return m
}()

// urlResolver rewrites a resource URL found in CSS or an image attribute.
// It returns the replacement and whether the resource may be kept.
type urlResolver func(raw string) (string, bool)

// sanitizeDeclarations cleans an inline style attribute or a rule body.
func sanitizeDeclarations(s string, resolve urlResolver) string {
	var out []string
	for _, decl := range splitTopLevel(s, ';') {
		name, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		important := false
		if v, found := strings.CutSuffix(strings.ToLower(value), "!important"); found {
			value, important = strings.TrimSpace(value[:len(v)]), true
		}
		if !allowedProperties[name] || value == "" {
			continue
		}
		clean, ok := sanitizeValue(name, value, resolve)
		if !ok {
			continue
		}
		if important {
			clean += " !important"
		}
		out = append(out, name+":"+clean)
	}
	return strings.Join(out, ";")
}

func sanitizeValue(name, value string, resolve urlResolver) (string, bool) {
	lower := strings.ToLower(value)
	// Escapes, markup and legacy script hooks are never needed by
	// legitimate email styles and are the usual obfuscation vectors.
	if strings.ContainsAny(value, "\\<>{}`") ||
		strings.Contains(lower, "expression") || strings.Contains(lower, "javascript:") ||
		strings.Contains(lower, "vbscript:") || strings.Contains(lower, "-moz-binding") ||
		strings.Contains(lower, "behavior") || strings.Contains(lower, "@import") ||
		strings.Contains(lower, "image-set") || strings.Contains(lower, "/*") {
		return "", false
	}
	// No overlays: content stays in normal flow and cannot cover the
	// frame to imitate other interfaces.
	if name == "position" && lower != "static" && lower != "relative" {
		return "", false
	}
	if !strings.Contains(lower, "url(") {
		return value, true
	}
	if name != "background" && name != "background-image" {
		return "", false
	}
	// Rewrite each url(...) through the resolver.
	var b strings.Builder
	rest := value
	for {
		i := strings.Index(strings.ToLower(rest), "url(")
		if i < 0 {
			b.WriteString(rest)
			break
		}
		j := strings.IndexByte(rest[i:], ')')
		if j < 0 {
			return "", false
		}
		b.WriteString(rest[:i])
		raw := strings.Trim(strings.TrimSpace(rest[i+4:i+j]), `'"`)
		u, ok := resolve(raw)
		if !ok {
			return "", false
		}
		b.WriteString("url('" + u + "')")
		rest = rest[i+j+1:]
	}
	return b.String(), true
}

// sanitizeStylesheet cleans the content of a <style> element.
func sanitizeStylesheet(css string, resolve urlResolver) string {
	css = stripComments(css)
	if strings.ContainsAny(css, "<\\") {
		// "</style" breakouts and escape obfuscation; legitimate email
		// stylesheets do not need either.
		css = strings.NewReplacer("<", "", "\\", "").Replace(css)
	}
	var b strings.Builder
	writeRules(&b, css, resolve, 0)
	return b.String()
}

// writeRules emits sanitized rules from css; depth bounds @media nesting.
func writeRules(b *strings.Builder, css string, resolve urlResolver, depth int) {
	for len(css) > 0 {
		open := strings.IndexByte(css, '{')
		if open < 0 {
			return
		}
		prelude := strings.TrimSpace(css[:open])
		end := matchBrace(css, open)
		if end < 0 {
			return
		}
		body := css[open+1 : end]
		css = css[end+1:]

		// Statement at-rules (@import, @charset) and stray declarations end
		// with ';' and may precede this block: drop them.
		if k := strings.LastIndexByte(prelude, ';'); k >= 0 {
			prelude = strings.TrimSpace(prelude[k+1:])
		}
		switch {
		case strings.HasPrefix(strings.ToLower(prelude), "@media") && depth < 2:
			cond := strings.TrimSpace(prelude[len("@media"):])
			if !safeMediaQuery(cond) {
				continue
			}
			var inner strings.Builder
			writeRules(&inner, body, resolve, depth+1)
			if inner.Len() > 0 {
				b.WriteString("@media " + cond + "{" + inner.String() + "}")
			}
		case strings.HasPrefix(prelude, "@"):
			// @font-face, @import, @keyframes, @namespace, ...: dropped.
		case prelude != "" && safeSelector(prelude):
			if decls := sanitizeDeclarations(body, resolve); decls != "" {
				b.WriteString(prelude + "{" + decls + "}")
			}
		}
	}
}

func safeSelector(s string) bool {
	return !strings.ContainsAny(s, "@;{}<`\"'") && len(s) <= 1024
}

func safeMediaQuery(s string) bool {
	if len(s) > 256 || strings.ContainsAny(s, ";{}<>`\"'") {
		return false
	}
	return !strings.Contains(strings.ToLower(s), "url(")
}

// matchBrace returns the index of the brace closing the one at open.
func matchBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func stripComments(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			return b.String()
		}
		b.WriteByte(' ')
		s = s[i+2+j+2:]
	}
}

// splitTopLevel splits on sep outside parentheses and quotes.
func splitTopLevel(s string, sep byte) []string {
	var parts []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case c == sep && depth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}
