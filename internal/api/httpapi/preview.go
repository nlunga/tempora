package httpapi

import (
	"errors"
	"net/http"

	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/api/preview"
	"github.com/nlunga/tempora/internal/platform/httpx"
)

type previewJSON struct {
	URL          string `json:"url"`
	ExpiresAt    string `json:"expires_at"`
	Sandbox      string `json:"sandbox"`
	RemoteImages bool   `json:"remote_images"`
}

// POST /api/v1/messages/{id}/preview
//
// Issues a single-use, short-lived ticket for viewing the message's
// sanitized HTML on the isolated preview origin. The ticket is scoped to
// this one message and is not a mailbox credential.
func (a *api) createPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RemoteImages bool `json:"remote_images"`
	}
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, errEmptyBody) {
		return
	}
	messageID := r.PathValue("id")
	mb, ok := a.authorizeOwnedMailbox(w, r, messageID, "message_not_found", "Message not found.",
		func() (string, error) { return a.messages.MessageMailbox(r.Context(), messageID) }, message.ErrNotFound)
	if !ok {
		return
	}
	if a.previews == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "preview_unavailable", "HTML previews are not enabled on this server.")
		return
	}
	msg, err := a.messages.GetMessage(r.Context(), mb.ID, messageID)
	if errors.Is(err, message.ErrNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "message_not_found", "Message not found.")
		return
	}
	if err != nil {
		a.internalError(w, r, "get message", err)
		return
	}
	if !msg.HasHTML {
		httpx.Error(w, r, http.StatusConflict, "no_html", "This message has no HTML version.")
		return
	}
	token, expires, err := a.previews.Issue(mb.ID, messageID, req.RemoteImages, mb.ExpiresAt)
	if errors.Is(err, preview.ErrBusy) {
		tooMany(w, r, preview.TicketTTL, "Too many previews are open. Please try again shortly.")
		return
	}
	if err != nil {
		a.internalError(w, r, "issue preview ticket", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, map[string]any{"data": previewJSON{
		URL: a.previewOrigin + "/v/" + token, ExpiresAt: ts(expires), Sandbox: preview.Sandbox, RemoteImages: req.RemoteImages,
	}})
}
