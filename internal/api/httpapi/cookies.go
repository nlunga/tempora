package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/platform/ids"
)

// maxCookieMailboxes bounds how many mailbox cookies are examined per
// request, regardless of how many a client sends.
const maxCookieMailboxes = 20

// cookieJar issues and reads per-mailbox credential cookies.
//
// Each mailbox has its own cookie, named after its (non-secret) ID and
// holding its access token. In secure mode the name carries the __Host-
// prefix, which browsers only accept with Secure, Path=/ and no Domain, so
// the cookie can never be set or read by another subdomain. Cookies are
// HttpOnly (no JavaScript access) and SameSite=Strict (never sent on
// cross-site requests).
type cookieJar struct {
	secure bool
}

func (c cookieJar) prefix() string {
	if c.secure {
		return "__Host-tm_"
	}
	return "tm_"
}

func (c cookieJar) name(mailboxID string) string { return c.prefix() + mailboxID }

func (c cookieJar) set(w http.ResponseWriter, m mailbox.Mailbox, token string, now time.Time) {
	maxAge := int(m.ExpiresAt.Sub(now).Seconds())
	// Secure is configurable only so plain-HTTP local development works;
	// production keeps it true (and the __Host- prefix then requires it).
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is intentionally configurable, see above
		Name:     c.name(m.ID),
		Value:    token,
		Path:     "/",
		MaxAge:   max(maxAge, 1),
		HttpOnly: true,
		Secure:   c.secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (c cookieJar) clear(w http.ResponseWriter, mailboxID string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is intentionally configurable (see set)
		Name: c.name(mailboxID), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteStrictMode,
	})
}

// token returns the credential presented for mailboxID, if any.
func (c cookieJar) token(r *http.Request, mailboxID string) (string, bool) {
	ck, err := r.Cookie(c.name(mailboxID))
	if err != nil || ck.Value == "" {
		return "", false
	}
	return ck.Value, true
}

// mailboxIDs lists the mailbox IDs the client holds cookies for.
func (c cookieJar) mailboxIDs(r *http.Request) []string {
	var out []string
	for _, ck := range r.Cookies() {
		id, ok := strings.CutPrefix(ck.Name, c.prefix())
		if ok && ids.Valid(id) {
			out = append(out, id)
			if len(out) == maxCookieMailboxes {
				break
			}
		}
	}
	return out
}
