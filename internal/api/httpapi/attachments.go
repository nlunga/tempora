package httpapi

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/platform/httpx"
)

// Content types served as declared. Anything else, notably HTML, SVG, XML
// and scripts, is served as application/octet-stream, so a browser never
// renders or executes it. Every attachment is also sent with
// Content-Disposition: attachment and a sandbox CSP.
var safeTypes = map[string]bool{
	"application/pdf": true, "application/zip": true, "application/gzip": true,
	"application/x-7z-compressed": true, "application/vnd.rar": true,
	"application/msword": true, "application/vnd.ms-excel": true, "application/vnd.ms-powerpoint": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         true,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": true,
	"application/vnd.oasis.opendocument.text":                                   true,
	"application/vnd.oasis.opendocument.spreadsheet":                            true,
	"text/plain": true, "text/csv": true, "text/calendar": true,
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true,
	"image/tiff": true, "image/heic": true, "image/avif": true,
	"audio/mpeg": true, "audio/ogg": true, "audio/wav": true, "audio/mp4": true,
	"video/mp4": true, "video/webm": true, "video/quicktime": true,
}

// downloadContentType returns the Content-Type header for an attachment.
func downloadContentType(declared string) string {
	if !safeTypes[declared] {
		return "application/octet-stream"
	}
	if strings.HasPrefix(declared, "text/") {
		return declared + "; charset=utf-8"
	}
	return declared
}

// GET /api/v1/attachments/{id}
func (a *api) getAttachment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var att message.StoredAttachment
	if _, ok := a.authorizeOwned(w, r, id, "attachment_not_found", "Attachment not found.",
		func() (string, error) {
			var owner string
			var err error
			att, owner, err = a.messages.GetAttachment(r.Context(), id)
			return owner, err
		}, message.ErrAttachmentNotFound); !ok {
		return
	}
	f, err := a.files.Open(att.StorageKey)
	if errors.Is(err, fs.ErrNotExist) {
		a.logger.Error("attachment file missing", "attachment_id", att.ID)
		httpx.Error(w, r, http.StatusNotFound, "attachment_not_found", "Attachment not found.")
		return
	}
	if err != nil {
		a.internalError(w, r, "open attachment", err)
		return
	}
	defer func() { _ = f.Close() }()

	h := w.Header()
	h.Set("Content-Type", downloadContentType(att.ContentType))
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": att.Filename}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	// ServeContent streams from disk (never buffering the file) and
	// supports range requests for resumable downloads.
	http.ServeContent(w, r, "", time.Time{}, f)
}
