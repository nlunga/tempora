package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/events"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/platform/httpx"
)

type mailboxJSON struct {
	ID                  string `json:"id"`
	Address             string `json:"address"`
	Domain              string `json:"domain"`
	CreatedAt           string `json:"created_at"`
	ExpiresAt           string `json:"expires_at"`
	MaxExpiresAt        string `json:"max_expires_at"`
	ExtensionsRemaining int    `json:"extensions_remaining"`
}

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }

func mailboxView(p mailbox.Policy, m mailbox.Mailbox) mailboxJSON {
	return mailboxJSON{
		ID: m.ID, Address: m.Address, Domain: m.Domain,
		CreatedAt: ts(m.CreatedAt), ExpiresAt: ts(m.ExpiresAt),
		MaxExpiresAt:        ts(p.MaxExpiry(m)),
		ExtensionsRemaining: p.ExtensionsRemaining(m),
	}
}

// writeMailbox responds with the mailbox under the current lifetime policy.
func (a *api) writeMailbox(w http.ResponseWriter, r *http.Request, status int, m mailbox.Mailbox) {
	p, err := a.mailboxes.Policy(r.Context())
	if err != nil {
		a.internalError(w, r, "load mailbox policy", err)
		return
	}
	httpx.JSON(w, status, map[string]any{"data": mailboxView(p, m)})
}

// authorize loads the mailbox for id using the credential cookie the client
// presents for it. On failure it writes the response and returns ok=false.
// Not-found, wrong-credential and deleted mailboxes are indistinguishable.
func (a *api) authorize(w http.ResponseWriter, r *http.Request, id string) (mailbox.Mailbox, string, bool) {
	k := a.clientIP.Keys(r)
	if a.authFailures.Exhausted(k.Client, k.Network) {
		a.metrics.rateLimit(limiterAuth)
		tooMany(w, r, time.Minute, "Too many failed attempts. Please wait and try again.")
		return mailbox.Mailbox{}, "", false
	}
	token, present := a.cookies.token(r, id)
	m, err := a.mailboxes.Authorize(r.Context(), id, token)
	switch {
	case err == nil:
		return m, token, true
	case errors.Is(err, mailbox.ErrExpired):
		a.cookies.clear(w, id)
		httpx.Error(w, r, http.StatusGone, "mailbox_expired", "This mailbox has expired.")
	case errors.Is(err, mailbox.ErrNotFound):
		a.authFailures.Allow(k.Client, k.Network)
		a.metrics.authFailure()
		if present {
			a.cookies.clear(w, id)
		}
		httpx.Error(w, r, http.StatusNotFound, "mailbox_not_found", "Mailbox not found.")
	default:
		a.internalError(w, r, "authorize mailbox", err)
	}
	return mailbox.Mailbox{}, "", false
}

func (a *api) internalError(w http.ResponseWriter, r *http.Request, op string, err error) {
	a.metrics.internalError()
	a.logger.Error(op, "error", err, "request_id", httpx.RequestID(r.Context()))
	httpx.Error(w, r, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
}

// activeMailboxes returns the mailboxes the client holds valid credentials
// for, clearing cookies that no longer grant access.
func (a *api) activeMailboxes(w http.ResponseWriter, r *http.Request) ([]mailbox.Mailbox, error) {
	var out []mailbox.Mailbox
	for _, id := range a.cookies.mailboxIDs(r) {
		token, _ := a.cookies.token(r, id)
		m, err := a.mailboxes.Authorize(r.Context(), id, token)
		switch {
		case err == nil:
			out = append(out, m)
		case errors.Is(err, mailbox.ErrNotFound), errors.Is(err, mailbox.ErrExpired):
			a.cookies.clear(w, id)
		default:
			return nil, err
		}
	}
	return out, nil
}

// POST /api/v1/addresses
func (a *api) createAddress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
	}
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, errEmptyBody) {
		return
	}
	enabled, err := a.runtime.GenerationEnabled(r.Context())
	if err != nil {
		a.internalError(w, r, "load generation setting", err)
		return
	}
	maxAllowed, err := a.runtime.MaxMailboxesPerClient(r.Context())
	if err != nil {
		a.internalError(w, r, "load mailbox limit", err)
		return
	}
	if !enabled {
		httpx.Error(w, r, http.StatusServiceUnavailable, "generation_disabled",
			"New addresses are temporarily unavailable. Please try again later.")
		return
	}
	active, err := a.activeMailboxes(w, r)
	if err != nil {
		a.internalError(w, r, "list client mailboxes", err)
		return
	}
	if len(active) >= maxAllowed {
		httpx.Error(w, r, http.StatusConflict, "mailbox_limit_reached",
			"You have reached the maximum number of active addresses. Delete one to create another.")
		return
	}
	m, token, err := a.mailboxes.Create(r.Context(), req.Domain)
	switch {
	case errors.Is(err, domain.ErrDomainUnavailable):
		httpx.Error(w, r, http.StatusUnprocessableEntity, "domain_unavailable", "The requested domain is not available.")
		return
	case errors.Is(err, domain.ErrNoDomainAvailable):
		a.logger.Error("no eligible receiving domain")
		httpx.Error(w, r, http.StatusServiceUnavailable, "no_domain_available",
			"No receiving domain is currently available. Please try again later.")
		return
	case err != nil:
		a.internalError(w, r, "create mailbox", err)
		return
	}
	a.metrics.mailboxCreated()
	a.cookies.set(w, m, token, a.now())
	a.writeMailbox(w, r, http.StatusCreated, m)
}

// GET /api/v1/addresses
func (a *api) listAddresses(w http.ResponseWriter, r *http.Request) {
	active, err := a.activeMailboxes(w, r)
	if err != nil {
		a.internalError(w, r, "list client mailboxes", err)
		return
	}
	p, err := a.mailboxes.Policy(r.Context())
	if err != nil {
		a.internalError(w, r, "load mailbox policy", err)
		return
	}
	maxAllowed, err := a.runtime.MaxMailboxesPerClient(r.Context())
	if err != nil {
		a.internalError(w, r, "load mailbox limit", err)
		return
	}
	views := make([]mailboxJSON, 0, len(active))
	for _, m := range active {
		views = append(views, mailboxView(p, m))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"addresses":   views,
		"max_allowed": maxAllowed,
	}})
}

// GET /api/v1/addresses/{id}
func (a *api) getAddress(w http.ResponseWriter, r *http.Request) {
	m, _, ok := a.authorize(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	a.writeMailbox(w, r, http.StatusOK, m)
}

// POST /api/v1/addresses/{id}/refresh — extend the mailbox lifetime.
func (a *api) refreshAddress(w http.ResponseWriter, r *http.Request) {
	m, token, ok := a.authorize(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	m, err := a.mailboxes.Extend(r.Context(), m)
	if errors.Is(err, mailbox.ErrExtensionLimit) {
		httpx.Error(w, r, http.StatusConflict, "extension_limit", "This mailbox cannot be extended any further.")
		return
	}
	if err != nil {
		a.internalError(w, r, "extend mailbox", err)
		return
	}
	a.cookies.set(w, m, token, a.now())
	a.writeMailbox(w, r, http.StatusOK, m)
}

// DELETE /api/v1/addresses/{id}
func (a *api) deleteAddress(w http.ResponseWriter, r *http.Request) {
	m, _, ok := a.authorize(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if err := a.mailboxes.Delete(r.Context(), m); err != nil && !errors.Is(err, mailbox.ErrNotFound) {
		a.internalError(w, r, "delete mailbox", err)
		return
	}
	a.cookies.clear(w, m.ID)
	publish(a.events, events.Event{Kind: events.KindChanged, MailboxID: m.ID})
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/v1/domains
func (a *api) listDomains(w http.ResponseWriter, r *http.Request) {
	enabled, names, err := a.domains.PublicDomains(r.Context())
	if err != nil {
		a.internalError(w, r, "list domains", err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"selection_enabled": enabled,
		"domains":           names,
	}})
}
