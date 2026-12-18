package preview

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/platform/ids"
)

// Store is the message data the preview handler reads.
type Store interface {
	GetMessage(ctx context.Context, mailboxID, messageID string) (message.Message, error)
	HTMLBody(ctx context.Context, mailboxID, messageID string) (string, error)
	GetAttachment(ctx context.Context, attachmentID string) (message.StoredAttachment, string, error)
}

// Files opens stored attachment content.
type Files interface {
	Open(key string) (*os.File, error)
}

// HandlerConfig configures the preview listener.
type HandlerConfig struct {
	Tickets *Tickets
	Store   Store
	Files   Files
	Logger  *slog.Logger
	// Origin is this preview origin (scheme://host[:port]) as browsers see
	// it; inline images are allowed only from here.
	Origin string
	// AppOrigin is the application allowed to frame previews.
	AppOrigin string
}

// inlineTypes are the inline parts served to preview documents: raster
// images only (no SVG, which can carry script when opened directly).
var inlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
}

// Sandbox flags shared by the CSP sandbox directive and the application's
// iframe: no scripts, no same-origin access, no forms, no top navigation.
// Links may open in a new, unsandboxed tab.
const Sandbox = "allow-popups allow-popups-to-escape-sandbox"

const baseCSS = `html{background:#fff}` +
	`body{margin:0;padding:20px;color:#1f1d29;font:15px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Helvetica,Arial,sans-serif;overflow-wrap:break-word}` +
	`img{max-width:100%;height:auto}table{max-width:100%}a{color:#5b34d6}pre{white-space:pre-wrap}`

// Document wraps sanitized content in a complete HTML document.
func Document(r Result) string {
	return `<!DOCTYPE html><html><head><meta charset="utf-8">` +
		`<meta name="referrer" content="no-referrer"><meta name="color-scheme" content="light">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<style>` + baseCSS + `</style><style>` + r.Styles + `</style></head><body>` + r.Body + `</body></html>`
}

// NewHandler returns the handler for the preview origin. It serves only
// ticketed previews and their inline images; it never reads or sets
// cookies and exposes no other API.
func NewHandler(c HandlerConfig) http.Handler {
	h := &handler{c}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v/{token}", h.document)
	mux.HandleFunc("GET /v/{token}/i/{attachment}", h.inline)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { h.plain(w, http.StatusNotFound, "Not found.") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Defence in depth: the proxy strips cookies for this site, and
		// nothing here would read them anyway.
		r.Header.Del("Cookie")
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Robots-Tag", "noindex, nofollow")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
		hd.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
		mux.ServeHTTP(w, r)
	})
}

type handler struct{ c HandlerConfig }

func (h *handler) plain(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}

func (h *handler) document(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	tk, ok := h.c.Tickets.OpenDocument(token)
	if !ok {
		h.plain(w, http.StatusNotFound, "This preview link has expired or was already used.")
		return
	}
	ctx := r.Context()
	msg, err := h.c.Store.GetMessage(ctx, tk.MailboxID, tk.MessageID)
	if errors.Is(err, message.ErrNotFound) {
		h.plain(w, http.StatusNotFound, "This message no longer exists.")
		return
	}
	if err != nil {
		h.fail(w, "load message", err)
		return
	}
	body, err := h.c.Store.HTMLBody(ctx, tk.MailboxID, tk.MessageID)
	if err != nil && !errors.Is(err, message.ErrNotFound) {
		h.fail(w, "load html body", err)
		return
	}
	if strings.TrimSpace(body) == "" {
		h.plain(w, http.StatusNotFound, "This message has no HTML content.")
		return
	}

	inline := make(map[string]string)
	for _, a := range msg.Attachments {
		if a.ContentID != "" && inlineTypes[strings.ToLower(a.ContentType)] {
			inline[strings.ToLower(a.ContentID)] = "/v/" + token + "/i/" + a.ID
		}
	}
	res := Sanitize(body, Options{
		RemoteImages: tk.RemoteImages,
		Inline: func(cid string) (string, bool) {
			u, ok := inline[strings.ToLower(cid)]
			return u, ok
		},
	})

	imgSrc := "data: " + h.c.Origin
	if tk.RemoteImages {
		imgSrc += " https: http:"
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src "+imgSrc+
		"; base-uri 'none'; form-action 'none'; frame-ancestors "+h.c.AppOrigin+"; sandbox "+Sandbox)
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write([]byte(Document(res)))
}

func (h *handler) inline(w http.ResponseWriter, r *http.Request) {
	tk, ok := h.c.Tickets.Resource(r.PathValue("token"))
	id := r.PathValue("attachment")
	if !ok || !ids.Valid(id) {
		h.plain(w, http.StatusNotFound, "Not found.")
		return
	}
	att, owner, err := h.c.Store.GetAttachment(r.Context(), id)
	if errors.Is(err, message.ErrAttachmentNotFound) ||
		(err == nil && (owner != tk.MailboxID || att.MessageID != tk.MessageID || !inlineTypes[strings.ToLower(att.ContentType)])) {
		h.plain(w, http.StatusNotFound, "Not found.")
		return
	}
	if err != nil {
		h.fail(w, "load attachment", err)
		return
	}
	f, err := h.c.Files.Open(att.StorageKey)
	if errors.Is(err, fs.ErrNotExist) {
		h.plain(w, http.StatusNotFound, "Not found.")
		return
	}
	if err != nil {
		h.fail(w, "open attachment", err)
		return
	}
	defer func() { _ = f.Close() }()
	hd := w.Header()
	hd.Set("Content-Type", strings.ToLower(att.ContentType))
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (h *handler) fail(w http.ResponseWriter, op string, err error) {
	h.c.Logger.Error("preview: "+op, "error", err)
	h.plain(w, http.StatusInternalServerError, "The preview could not be loaded.")
}
