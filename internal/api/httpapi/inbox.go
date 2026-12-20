package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nlunga/tempora/internal/api/events"
	"github.com/nlunga/tempora/internal/api/htmltext"
	"github.com/nlunga/tempora/internal/contract"

	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/ids"
)

const (
	defaultPageSize = 25
	maxPageSize     = 100
	maxSearchLen    = 200
	maxBulkDelete   = 100
)

type summaryJSON struct {
	ID             string `json:"id"`
	FromAddress    string `json:"from_address"`
	FromName       string `json:"from_name"`
	Subject        string `json:"subject"`
	Snippet        string `json:"snippet"`
	ReceivedAt     string `json:"received_at"`
	SizeBytes      int64  `json:"size_bytes"`
	HasAttachments bool   `json:"has_attachments"`
	IsRead         bool   `json:"is_read"`
}

type attachmentJSON struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentID   string `json:"content_id,omitempty"`
	IsInline    bool   `json:"is_inline"`
}

type messageJSON struct {
	summaryJSON
	MailboxID string  `json:"mailbox_id"`
	ToAddress string  `json:"to_address"`
	SentAt    *string `json:"sent_at"`
	TextBody  string  `json:"text_body"`
	// TextFromHTML is true when the message had no plain-text part and
	// text_body was converted from its HTML.
	TextFromHTML bool             `json:"text_from_html"`
	HasHTML      bool             `json:"has_html"`
	Attachments  []attachmentJSON `json:"attachments"`
	// OmittedAttachments counts attachments not stored (too large / too many).
	OmittedAttachments int `json:"omitted_attachments"`
}

func summaryView(m message.Summary) summaryJSON {
	return summaryJSON{
		ID: m.ID, FromAddress: m.FromAddress, FromName: m.FromName, Subject: m.Subject,
		Snippet: m.Snippet, ReceivedAt: ts(m.ReceivedAt), SizeBytes: m.SizeBytes,
		HasAttachments: m.HasAttachments, IsRead: m.IsRead,
	}
}

// GET /api/v1/inbox/{id}?limit=&cursor=&q=&sort=newest|oldest
func (a *api) listInbox(w http.ResponseWriter, r *http.Request) {
	m, _, ok := a.authorize(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	q := r.URL.Query()
	lq := message.ListQuery{MailboxID: m.ID, Limit: defaultPageSize, Sort: message.SortNewest, Cursor: q.Get("cursor")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPageSize {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_parameter", "limit must be between 1 and 100.")
			return
		}
		lq.Limit = n
	}
	if v := q.Get("sort"); v != "" {
		if v != message.SortNewest && v != message.SortOldest {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_parameter", "sort must be 'newest' or 'oldest'.")
			return
		}
		lq.Sort = v
	}
	lq.Search = strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(lq.Search) > maxSearchLen || !utf8.ValidString(lq.Search) {
		httpx.Error(w, r, http.StatusBadRequest, "invalid_parameter", "q must be valid text of at most 200 characters.")
		return
	}
	page, err := a.messages.ListMessages(r.Context(), lq)
	if errors.Is(err, message.ErrBadCursor) {
		httpx.Error(w, r, http.StatusBadRequest, "invalid_parameter", "cursor is invalid.")
		return
	}
	if err != nil {
		a.internalError(w, r, "list inbox", err)
		return
	}
	items := make([]summaryJSON, 0, len(page.Messages))
	for _, s := range page.Messages {
		items = append(items, summaryView(s))
	}
	var next *string
	if page.NextCursor != "" {
		next = &page.NextCursor
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"messages": items, "next_cursor": next, "total": page.Total, "unread": page.Unread,
	}})
}

// DELETE /api/v1/inbox/{id} — delete every message, keep the mailbox.
func (a *api) clearInbox(w http.ResponseWriter, r *http.Request) {
	m, _, ok := a.authorize(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	n, err := a.messages.ClearMailbox(r.Context(), m.ID)
	if err != nil {
		a.internalError(w, r, "clear inbox", err)
		return
	}
	publish(a.events, events.Event{Kind: events.KindChanged, MailboxID: m.ID})
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]int{"deleted": n}})
}

// POST /api/v1/inbox/{id}/delete {"message_ids": [...]} — bulk delete.
func (a *api) bulkDelete(w http.ResponseWriter, r *http.Request) {
	m, _, ok := a.authorize(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	var req struct {
		MessageIDs []string `json:"message_ids"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, errEmptyBody) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Request body is required.")
		}
		return
	}
	if len(req.MessageIDs) == 0 || len(req.MessageIDs) > maxBulkDelete {
		httpx.Error(w, r, http.StatusBadRequest, "invalid_parameter", "message_ids must contain 1 to 100 IDs.")
		return
	}
	for _, id := range req.MessageIDs {
		if !ids.Valid(id) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_parameter", "message_ids contains an invalid ID.")
			return
		}
	}
	n, err := a.messages.DeleteMessages(r.Context(), m.ID, req.MessageIDs)
	if err != nil {
		a.internalError(w, r, "bulk delete", err)
		return
	}
	publish(a.events, events.Event{Kind: events.KindChanged, MailboxID: m.ID})
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]int{"deleted": n}})
}

// authorizeOwned authorizes access to a resource that belongs to a
// mailbox: owner resolves the resource's mailbox, then the client's cookie
// for that mailbox is checked. A resource that does not exist and one the
// client cannot access produce the same 404.
func (a *api) authorizeOwned(w http.ResponseWriter, r *http.Request, id, code, msg string,
	owner func() (string, error), missing error) (mailboxID string, ok bool) {
	m, ok := a.authorizeOwnedMailbox(w, r, id, code, msg, owner, missing)
	return m.ID, ok
}

// authorizeOwnedMailbox is authorizeOwned returning the whole mailbox.
func (a *api) authorizeOwnedMailbox(w http.ResponseWriter, r *http.Request, id, code, msg string,
	owner func() (string, error), missing error) (mailbox.Mailbox, bool) {
	k := a.clientIP.Keys(r)
	notFound := func() {
		a.authFailures.Allow(k.Client, k.Network)
		a.metrics.authFailure()
		httpx.Error(w, r, http.StatusNotFound, code, msg)
	}
	if !ids.Valid(id) {
		notFound()
		return mailbox.Mailbox{}, false
	}
	if a.authFailures.Exhausted(k.Client, k.Network) {
		a.metrics.rateLimit(limiterAuth)
		tooMany(w, r, time.Minute, "Too many failed attempts. Please wait and try again.")
		return mailbox.Mailbox{}, false
	}
	mailboxID, err := owner()
	if errors.Is(err, missing) {
		notFound()
		return mailbox.Mailbox{}, false
	}
	if err != nil {
		a.internalError(w, r, "resolve owner", err)
		return mailbox.Mailbox{}, false
	}
	if _, present := a.cookies.token(r, mailboxID); !present {
		notFound()
		return mailbox.Mailbox{}, false
	}
	m, _, ok := a.authorize(w, r, mailboxID)
	return m, ok
}

func (a *api) authorizeMessage(w http.ResponseWriter, r *http.Request) (mailboxID, messageID string, ok bool) {
	messageID = r.PathValue("id")
	mailboxID, ok = a.authorizeOwned(w, r, messageID, "message_not_found", "Message not found.",
		func() (string, error) { return a.messages.MessageMailbox(r.Context(), messageID) }, message.ErrNotFound)
	return mailboxID, messageID, ok
}

// GET /api/v1/messages/{id}
func (a *api) getMessage(w http.ResponseWriter, r *http.Request) {
	mailboxID, messageID, ok := a.authorizeMessage(w, r)
	if !ok {
		return
	}
	msg, err := a.messages.GetMessage(r.Context(), mailboxID, messageID)
	if errors.Is(err, message.ErrNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "message_not_found", "Message not found.")
		return
	}
	if err != nil {
		a.internalError(w, r, "get message", err)
		return
	}
	if !msg.IsRead {
		if err := a.messages.MarkRead(r.Context(), mailboxID, messageID); err != nil {
			a.internalError(w, r, "mark read", err)
			return
		}
		msg.IsRead = true
		publish(a.events, events.Event{Kind: events.KindChanged, MailboxID: mailboxID})
	}
	view := messageJSON{
		summaryJSON: summaryView(msg.Summary), MailboxID: mailboxID, ToAddress: msg.ToAddress,
		TextBody: msg.TextBody, HasHTML: msg.HasHTML, Attachments: make([]attachmentJSON, 0, len(msg.Attachments)),
		OmittedAttachments: msg.OmittedAttachments,
	}
	if msg.SentAt != nil {
		s := ts(*msg.SentAt)
		view.SentAt = &s
	}
	if strings.TrimSpace(msg.TextBody) == "" && msg.HasHTML {
		body, err := a.messages.HTMLBody(r.Context(), mailboxID, messageID)
		if err != nil {
			a.internalError(w, r, "load html body", err)
			return
		}
		view.TextBody, view.TextFromHTML = htmltext.ToText(body, contract.MaxTextBodyBytes), true
	}
	for _, at := range msg.Attachments {
		view.Attachments = append(view.Attachments, attachmentJSON{
			ID: at.ID, Filename: at.Filename, ContentType: at.ContentType, SizeBytes: at.SizeBytes,
			ContentID: at.ContentID, IsInline: at.IsInline,
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": view})
}

// DELETE /api/v1/messages/{id}
func (a *api) deleteMessage(w http.ResponseWriter, r *http.Request) {
	mailboxID, messageID, ok := a.authorizeMessage(w, r)
	if !ok {
		return
	}
	if _, err := a.messages.DeleteMessages(r.Context(), mailboxID, []string{messageID}); err != nil {
		a.internalError(w, r, "delete message", err)
		return
	}
	publish(a.events, events.Event{Kind: events.KindChanged, MailboxID: mailboxID})
	w.WriteHeader(http.StatusNoContent)
}
