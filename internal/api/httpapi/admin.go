package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"
	"github.com/nlunga/tempora/internal/api/alerts"
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/backup"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/domainhealth"
	"github.com/nlunga/tempora/internal/api/monitor"
	"github.com/nlunga/tempora/internal/api/settings"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/ids"
	"github.com/nlunga/tempora/internal/platform/logring"
	"github.com/nlunga/tempora/internal/platform/ratelimit"
)

// AdminDeps enable the administration API under /api/v1/admin.
type AdminDeps struct {
	Accounts *admin.Service
	Domains  *domain.Admin
	Health   interface {
		Check(ctx context.Context, name string) domainhealth.Report
	}
	HealthStore interface {
		RecordHealth(ctx context.Context, id, status, detail string, at time.Time) (bool, error)
	}
	Settings *settings.Service
	Audit    *audit.Log
	Monitor  *monitor.Monitor
	Alerts   *alerts.Engine
	Backups  *backup.Service
	Logs     *logring.Ring
	// Networks restricts the admin API to these client networks (empty =
	// any). Other clients get 404, as if the API did not exist.
	Networks       []netip.Prefix
	LoginPerMinute int
	// Fixed are limits set in the environment, shown read-only.
	Fixed map[string]any
}

type adminAPI struct {
	*api
	d          AdminDeps
	loginLimit *ratelimit.Limiter
}

type adminCtxKey struct{}

func (a *adminAPI) cookieName() string {
	if a.cookies.secure {
		return "__Host-tmadmin"
	}
	return "tmadmin"
}

// setSession follows the mailbox cookie: Secure (and the __Host- prefix)
// unless TEMPORA_COOKIE_SECURE=false for local HTTP development.
func (a *adminAPI) setSession(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is intentionally configurable, see above
		Name: a.cookieName(), Value: token, Path: "/", HttpOnly: true,
		Secure: a.cookies.secure, SameSite: http.SameSiteStrictMode})
}

func (a *adminAPI) clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is intentionally configurable (see setSession)
		Name: a.cookieName(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: a.cookies.secure, SameSite: http.SameSiteStrictMode})
}

func (a *adminAPI) sessionToken(r *http.Request) string {
	c, err := r.Cookie(a.cookieName())
	if err != nil {
		return ""
	}
	return c.Value
}

// allowed applies the network allowlist.
func (a *adminAPI) allowed(r *http.Request) bool {
	if len(a.d.Networks) == 0 {
		return true
	}
	ip := a.clientIP.Addr(r)
	for _, p := range a.d.Networks {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// guard wraps admin handlers: network allowlist, then (unless public)
// a valid session, then the role check for mutations.
func (a *adminAPI) guard(role string, public bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.allowed(r) {
			httpx.Error(w, r, http.StatusNotFound, "not_found", "The requested endpoint does not exist.")
			return
		}
		if public {
			next(w, r)
			return
		}
		u, err := a.d.Accounts.Authenticate(r.Context(), a.sessionToken(r))
		if errors.Is(err, admin.ErrNoSession) {
			a.clearSession(w)
			httpx.Error(w, r, http.StatusUnauthorized, "unauthenticated", "Please sign in.")
			return
		}
		if err != nil {
			a.internalError(w, r, "authenticate admin", err)
			return
		}
		if role == admin.RoleAdmin && u.Role != admin.RoleAdmin {
			httpx.Error(w, r, http.StatusForbidden, "forbidden", "Your role does not allow this action.")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), adminCtxKey{}, u)))
	}
}

func currentAdmin(r *http.Request) admin.User {
	u, _ := r.Context().Value(adminCtxKey{}).(admin.User)
	return u
}

func (a *adminAPI) routes() []route {
	view, change := admin.RoleViewer, admin.RoleAdmin
	return []route{
		{"POST /api/v1/admin/session", a.guard("", true, a.limit(a.loginLimit, limiterAdmin, a.login))},
		{"GET /api/v1/admin/session", a.guard(view, false, a.me)},
		{"DELETE /api/v1/admin/session", a.guard(view, false, a.logout)},
		{"GET /api/v1/admin/overview", a.guard(view, false, a.overview)},
		{"GET /api/v1/admin/logs", a.guard(view, false, a.logs)},
		{"GET /api/v1/admin/audit", a.guard(view, false, a.auditLog)},
		{"GET /api/v1/admin/domains", a.guard(view, false, a.listDomains)},
		{"POST /api/v1/admin/domains", a.guard(change, false, a.addDomain)},
		{"GET /api/v1/admin/domains/{name}", a.guard(view, false, a.getDomain)},
		{"PATCH /api/v1/admin/domains/{name}", a.guard(change, false, a.updateDomain)},
		{"DELETE /api/v1/admin/domains/{name}", a.guard(change, false, a.removeDomain)},
		{"POST /api/v1/admin/domains/{name}/check", a.guard(change, false, a.checkDomain)},
		{"GET /api/v1/admin/settings", a.guard(view, false, a.getSettings)},
		{"PATCH /api/v1/admin/settings/mailbox", a.guard(change, false, a.updateMailboxSettings)},
		{"DELETE /api/v1/admin/settings/mailbox", a.guard(change, false, a.resetMailboxSettings)},
		{"PATCH /api/v1/admin/settings/domains", a.guard(change, false, a.updateDomainSettings)},
		{"POST /api/v1/admin/backups", a.guard(change, false, a.runBackup)},
	}
}

func userJSON(u admin.User) map[string]any {
	return map[string]any{"username": u.Username, "role": u.Role, "mfa_enabled": u.MFAEnabled}
}

// POST /api/v1/admin/session
func (a *adminAPI) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, errEmptyBody) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Username and password are required.")
		}
		return
	}
	token, u, err := a.d.Accounts.Login(r.Context(), req.Username, req.Password, req.Code)
	switch {
	case err == nil:
		a.metrics.adminLogin(true)
		a.setSession(w, token)
		httpx.JSON(w, http.StatusOK, map[string]any{"data": userJSON(u)})
	case errors.Is(err, admin.ErrMFARequired):
		httpx.Error(w, r, http.StatusUnauthorized, "mfa_required", "Enter the code from your authenticator app.")
	case errors.Is(err, admin.ErrInvalidCredentials), errors.Is(err, admin.ErrLocked):
		// Locked accounts get the same answer: no account enumeration.
		a.metrics.adminLogin(false)
		httpx.Error(w, r, http.StatusUnauthorized, "invalid_credentials",
			"Invalid username, password or code. Repeated failures lock the account for a while.")
	case errors.Is(err, admin.ErrNoMFAKey):
		a.logger.Error("admin login needs TEMPORA_ADMIN_KEY to verify MFA")
		httpx.Error(w, r, http.StatusServiceUnavailable, "mfa_unavailable", "Multi-factor sign-in is not configured on the server.")
	default:
		a.internalError(w, r, "admin login", err)
	}
}

// GET /api/v1/admin/session
func (a *adminAPI) me(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"data": userJSON(currentAdmin(r))})
}

// DELETE /api/v1/admin/session
func (a *adminAPI) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.d.Accounts.Logout(r.Context(), a.sessionToken(r), currentAdmin(r).Username); err != nil {
		a.internalError(w, r, "admin logout", err)
		return
	}
	a.clearSession(w)
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/v1/admin/overview
func (a *adminAPI) overview(w http.ResponseWriter, r *http.Request) {
	o := a.d.Monitor.Overview(r.Context())
	data := map[string]any{"overview": o, "alerts": []alerts.Alert{}, "alert_history": []alerts.Event{}}
	if a.d.Alerts != nil {
		data["alerts"], data["alert_history"] = a.d.Alerts.Active(), a.d.Alerts.Recent(20)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": data})
}

// GET /api/v1/admin/logs — recent warnings and errors from the API and
// the mailer. Logs never contain secrets, credentials or message content.
func (a *adminAPI) logs(w http.ResponseWriter, r *http.Request) {
	api := []logring.Record{}
	if a.d.Logs != nil {
		api = a.d.Logs.Recent(200)
	}
	data := map[string]any{"api": api, "mailer": []logring.Record{}, "mailer_error": ""}
	if mailer := a.d.Monitor.Overview(r.Context()).Mailer; mailer.Reachable {
		data["mailer"] = mailer.Logs
	} else if mailer.Configured {
		data["mailer_error"] = "The mail service could not be reached."
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": data})
}

type auditJSON struct {
	ID        string         `json:"id"`
	Actor     string         `json:"actor"`
	Action    string         `json:"action"`
	Target    string         `json:"target"`
	Details   map[string]any `json:"details"`
	CreatedAt string         `json:"created_at"`
}

// GET /api/v1/admin/audit?limit=&before=&actor=&action=
func (a *adminAPI) auditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 200.")
			return
		}
		limit = n
	}
	before := q.Get("before")
	if before != "" && !ids.Valid(before) {
		httpx.Error(w, r, http.StatusBadRequest, "invalid_cursor", "Invalid pagination cursor.")
		return
	}
	events, err := a.d.Audit.Search(r.Context(), audit.Query{Limit: limit + 1, Before: before,
		Actor: strings.TrimSpace(q.Get("actor")), ActionPrefix: strings.TrimSpace(q.Get("action"))})
	if err != nil {
		a.internalError(w, r, "audit search", err)
		return
	}
	next := ""
	if len(events) > limit {
		events = events[:limit]
		next = events[limit-1].ID
	}
	out := make([]auditJSON, 0, len(events))
	for _, e := range events {
		out = append(out, auditJSON{ID: e.ID, Actor: e.Actor, Action: e.Action, Target: e.Target, Details: e.Details, CreatedAt: ts(e.CreatedAt)})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{"events": out, "next_cursor": next}})
}

type domainJSON struct {
	Name               string  `json:"name"`
	Status             string  `json:"status"`
	UserSelectable     bool    `json:"user_selectable"`
	AcceptsMail        bool    `json:"accepts_mail"`
	HealthCheckEnabled bool    `json:"health_check_enabled"`
	Weight             int     `json:"weight"`
	Health             string  `json:"health"`
	HealthDetail       string  `json:"health_detail"`
	HealthCheckedAt    *string `json:"health_checked_at"`
	MaxMessageBytes    *int64  `json:"max_message_bytes"`
	LastAssignedAt     *string `json:"last_assigned_at"`
	LastReceivedAt     *string `json:"last_received_at"`
	ActiveAddresses    *int    `json:"active_addresses,omitempty"`
	CreatedAt          string  `json:"created_at"`
}

func optTS(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

func domainView(d domain.Domain) domainJSON {
	return domainJSON{Name: d.Name, Status: d.Status, UserSelectable: d.UserSelectable, AcceptsMail: d.AcceptsMail,
		HealthCheckEnabled: d.HealthCheckEnabled, Weight: d.Weight, Health: d.HealthStatus, HealthDetail: d.HealthDetail,
		HealthCheckedAt: optTS(d.HealthCheckedAt), MaxMessageBytes: d.MaxMessageBytes,
		LastAssignedAt: optTS(d.LastAssignedAt), LastReceivedAt: optTS(d.LastReceivedAt), CreatedAt: ts(d.CreatedAt)}
}

// domainError maps domain errors to responses; it reports whether it wrote one.
func (a *adminAPI) domainError(w http.ResponseWriter, r *http.Request, op string, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(w, r, http.StatusNotFound, "domain_not_found", "Domain not found.")
	case errors.Is(err, domain.ErrExists):
		httpx.Error(w, r, http.StatusConflict, "domain_exists", "That domain is already configured.")
	case errors.Is(err, domain.ErrInUse):
		httpx.Error(w, r, http.StatusConflict, "domain_in_use", err.Error())
	case errors.Is(err, domain.ErrInvalid):
		httpx.Error(w, r, http.StatusUnprocessableEntity, "invalid_domain", err.Error())
	default:
		a.internalError(w, r, op, err)
	}
}

// GET /api/v1/admin/domains
func (a *adminAPI) listDomains(w http.ResponseWriter, r *http.Request) {
	list, err := a.d.Domains.List(r.Context())
	if err != nil {
		a.internalError(w, r, "list domains", err)
		return
	}
	out := make([]domainJSON, 0, len(list))
	for _, o := range list {
		v := domainView(o.Domain)
		n := o.ActiveAddresses
		v.ActiveAddresses = &n
		out = append(out, v)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": out})
}

type domainOptions struct {
	UserSelectable     *bool  `json:"user_selectable"`
	AcceptsMail        *bool  `json:"accepts_mail"`
	HealthCheckEnabled *bool  `json:"health_check_enabled"`
	Weight             *int   `json:"weight"`
	MaxMessageBytes    *int64 `json:"max_message_bytes"`
}

func (o domainOptions) options() domain.Options {
	return domain.Options{UserSelectable: o.UserSelectable, AcceptsMail: o.AcceptsMail,
		HealthCheckEnabled: o.HealthCheckEnabled, Weight: o.Weight, MaxMessageBytes: o.MaxMessageBytes}
}

// POST /api/v1/admin/domains
func (a *adminAPI) addDomain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		domainOptions
	}
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, errEmptyBody) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "A domain name is required.")
		}
		return
	}
	d, err := a.d.Domains.Add(r.Context(), currentAdmin(r).Username, req.Name, req.options())
	if err != nil {
		a.domainError(w, r, "add domain", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"data": domainView(d)})
}

// GET /api/v1/admin/domains/{name} — the domain and its health history.
func (a *adminAPI) getDomain(w http.ResponseWriter, r *http.Request) {
	d, err := a.d.Domains.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		a.domainError(w, r, "get domain", err)
		return
	}
	events, err := a.d.Domains.History(r.Context(), d.Name, 20)
	if err != nil {
		a.internalError(w, r, "domain history", err)
		return
	}
	history := make([]map[string]string, 0, len(events))
	for _, e := range events {
		history = append(history, map[string]string{"status": e.Status, "detail": e.Detail, "at": ts(e.CreatedAt)})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{"domain": domainView(d), "history": history}})
}

// PATCH /api/v1/admin/domains/{name}
func (a *adminAPI) updateDomain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status string `json:"status"` // active | disabled; optional
		domainOptions
	}
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, errEmptyBody) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Nothing to change.")
		}
		return
	}
	actor, name := currentAdmin(r).Username, r.PathValue("name")
	var (
		d   domain.Domain
		err error
	)
	if req.Status != "" {
		if req.Status != domain.StatusActive && req.Status != domain.StatusDisabled {
			httpx.Error(w, r, http.StatusUnprocessableEntity, "invalid_status", "status must be active or disabled.")
			return
		}
		if d, err = a.d.Domains.SetStatus(r.Context(), actor, name, req.Status); err != nil {
			a.domainError(w, r, "set domain status", err)
			return
		}
		name = d.Name
	}
	o := req.options()
	if o != (domain.Options{}) {
		if d, err = a.d.Domains.Update(r.Context(), actor, name, o); err != nil {
			a.domainError(w, r, "update domain", err)
			return
		}
	} else if req.Status == "" {
		httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Nothing to change.")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": domainView(d)})
}

// DELETE /api/v1/admin/domains/{name}
func (a *adminAPI) removeDomain(w http.ResponseWriter, r *http.Request) {
	if err := a.d.Domains.Remove(r.Context(), currentAdmin(r).Username, r.PathValue("name")); err != nil {
		a.domainError(w, r, "remove domain", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/v1/admin/domains/{name}/check — run the DNS checks now.
func (a *adminAPI) checkDomain(w http.ResponseWriter, r *http.Request) {
	d, err := a.d.Domains.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		a.domainError(w, r, "get domain", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rep := a.d.Health.Check(ctx, d.Name)
	if _, err := domainhealth.Record(r.Context(), a.d.HealthStore, d, rep, a.now(), a.logger); err != nil {
		a.internalError(w, r, "record domain health", err)
		return
	}
	findings := make([]map[string]string, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		findings = append(findings, map[string]string{"level": string(f.Level), "check": f.Check, "message": f.Message})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{"status": rep.Status, "findings": findings}})
}

func mailboxSettingsJSON(m settings.Mailbox) map[string]any {
	return map[string]any{
		"generation_enabled": m.GenerationEnabled, "lifetime_seconds": int64(m.Lifetime / time.Second),
		"max_lifetime_seconds": int64(m.MaxLifetime / time.Second), "max_extensions": m.MaxExtensions,
		"max_per_client": m.MaxPerClient,
	}
}

// GET /api/v1/admin/settings
func (a *adminAPI) getSettings(w http.ResponseWriter, r *http.Request) {
	m, err := a.d.Settings.MailboxSettings(r.Context())
	if err != nil {
		a.internalError(w, r, "mailbox settings", err)
		return
	}
	ds, err := a.d.Settings.DomainSettings(r.Context())
	if err != nil {
		a.internalError(w, r, "domain settings", err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"mailbox":          mailboxSettingsJSON(m),
		"mailbox_defaults": mailboxSettingsJSON(a.d.Settings.MailboxDefaults()),
		"mailbox_bounds": map[string]any{
			"min_lifetime_seconds": int64(settings.MinLifetime / time.Second), "max_lifetime_seconds": int64(settings.MaxLifetime / time.Second),
			"max_max_lifetime_seconds": int64(settings.MaxMaxLifetime / time.Second), "max_extensions": settings.MaxExtensions,
			"max_per_client": settings.MaxPerClientCap,
		},
		"domains":    map[string]any{"user_selection": ds.UserSelection, "strategy": ds.Strategy, "preferred": ds.Preferred},
		"strategies": domain.Strategies,
		"fixed":      a.d.Fixed,
	}})
}

// PATCH /api/v1/admin/settings/mailbox
func (a *adminAPI) updateMailboxSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GenerationEnabled  *bool  `json:"generation_enabled"`
		LifetimeSeconds    *int64 `json:"lifetime_seconds"`
		MaxLifetimeSeconds *int64 `json:"max_lifetime_seconds"`
		MaxExtensions      *int   `json:"max_extensions"`
		MaxPerClient       *int   `json:"max_per_client"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, errEmptyBody) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Nothing to change.")
		}
		return
	}
	u := settings.MailboxUpdate{GenerationEnabled: req.GenerationEnabled, MaxExtensions: req.MaxExtensions, MaxPerClient: req.MaxPerClient}
	secs := func(v *int64) *time.Duration {
		if v == nil {
			return nil
		}
		d := time.Duration(min(max(*v, -1), int64(settings.MaxMaxLifetime/time.Second)+1)) * time.Second
		return &d
	}
	u.Lifetime, u.MaxLifetime = secs(req.LifetimeSeconds), secs(req.MaxLifetimeSeconds)
	m, err := a.d.Settings.UpdateMailboxSettings(r.Context(), currentAdmin(r).Username, u)
	if err != nil {
		httpx.Error(w, r, http.StatusUnprocessableEntity, "invalid_settings", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": mailboxSettingsJSON(m)})
}

// DELETE /api/v1/admin/settings/mailbox — revert to configuration.
func (a *adminAPI) resetMailboxSettings(w http.ResponseWriter, r *http.Request) {
	m, err := a.d.Settings.ResetMailboxSettings(r.Context(), currentAdmin(r).Username)
	if err != nil {
		a.internalError(w, r, "reset mailbox settings", err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": mailboxSettingsJSON(m)})
}

// PATCH /api/v1/admin/settings/domains
func (a *adminAPI) updateDomainSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserSelection *bool   `json:"user_selection"`
		Strategy      *string `json:"strategy"`
		Preferred     *string `json:"preferred"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, errEmptyBody) {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Nothing to change.")
		}
		return
	}
	ds, err := a.d.Settings.UpdateDomainSettings(r.Context(), currentAdmin(r).Username,
		settings.DomainUpdate{UserSelection: req.UserSelection, Strategy: req.Strategy, Preferred: req.Preferred})
	if err != nil {
		httpx.Error(w, r, http.StatusUnprocessableEntity, "invalid_settings", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"user_selection": ds.UserSelection, "strategy": ds.Strategy, "preferred": ds.Preferred}})
}

// POST /api/v1/admin/backups — back up the database now.
func (a *adminAPI) runBackup(w http.ResponseWriter, r *http.Request) {
	if a.d.Backups == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "backups_unavailable", "Backups are not configured.")
		return
	}
	st, err := a.d.Backups.Run(context.WithoutCancel(r.Context()), currentAdmin(r).Username)
	switch {
	case errors.Is(err, backup.ErrRunning):
		httpx.Error(w, r, http.StatusConflict, "backup_running", "A backup is already running.")
	case err != nil:
		a.logger.Error("manual backup failed", "error", err)
		httpx.Error(w, r, http.StatusInternalServerError, "backup_failed", "The backup failed: "+st.LastError)
	default:
		httpx.JSON(w, http.StatusOK, map[string]any{"data": st})
	}
}
