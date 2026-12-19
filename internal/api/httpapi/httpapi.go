// Package httpapi exposes the core backend over HTTP. Two handlers are
// built: Public (served to browsers through the reverse proxy under
// /api/v1) and Internal (served only on the internal network to the email
// engine, protected by service authentication).
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/nlunga/tempora/internal/platform/metrics"

	"github.com/nlunga/tempora/internal/api/attachments"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/events"
	"github.com/nlunga/tempora/internal/api/ingest"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/api/preview"
	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/clientip"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/ratelimit"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

// ReadinessChecker reports whether a dependency is ready to serve traffic.
type ReadinessChecker interface {
	Name() string
	Check(ctx context.Context) error
}

// Limits are the abuse-prevention settings for the public API.
type Limits struct {
	CreatePerHour         int // address creations per client per hour
	CreateBurst           int
	APIPerMinute          int // general API requests per client per minute
	AuthFailuresPerMinute int // failed mailbox authorizations before blocking
	MaxTrackedClients     int // memory bound for each limiter
}

// Deps are the collaborators the HTTP layer needs.
type Deps struct {
	Logger        *slog.Logger
	InternalToken string
	Checks        []ReadinessChecker

	Mailboxes   *mailbox.Service
	Domains     *domain.Service
	Messages    message.Store
	Attachments *attachments.Store
	Ingest      *ingest.Service
	// Events feeds live inbox streams (GET /api/v1/events). Optional.
	Events *events.Broker
	// Previews issues tickets for the isolated HTML preview origin at
	// PreviewOrigin. Optional: without it previews are unavailable.
	Previews      *preview.Tickets
	PreviewOrigin string
	ClientIP      *clientip.Resolver
	SecureCookie  bool
	Limits        Limits
	// Admin enables the administration API. Optional.
	Admin *AdminDeps
	// Metrics counts traffic and abuse signals. Optional.
	Metrics *Metrics
	// Registry is exported at GET /internal/v1/metrics. Optional.
	Registry *metrics.Registry
	// Runtime supplies administrator-controlled settings, read per request.
	Runtime RuntimeSettings
	Now     func() time.Time
}

// RuntimeSettings are the settings administrators change at runtime
// (implemented by settings.Service).
type RuntimeSettings interface {
	// GenerationEnabled is the service-wide switch for new addresses.
	GenerationEnabled(ctx context.Context) (bool, error)
	// MaxMailboxesPerClient is the simultaneous active addresses per browser.
	MaxMailboxesPerClient(ctx context.Context) (int, error)
}

type api struct {
	logger        *slog.Logger
	mailboxes     *mailbox.Service
	domains       *domain.Service
	messages      message.Store
	files         *attachments.Store
	events        *events.Broker
	previews      *preview.Tickets
	previewOrigin string
	clientIP      *clientip.Resolver
	cookies       cookieJar
	limits        Limits
	runtime       RuntimeSettings
	metrics       *Metrics
	now           func() time.Time
	createLimit   *ratelimit.Tiered
	apiLimit      *ratelimit.Tiered
	authFailures  *ratelimit.Tiered
}

// networkFactor is how many clients' allowance an IPv6 /48 gets in total
// (one subscriber's network, often shared by a household or office).
const networkFactor = 16

// Public returns the handler for the public API.
func Public(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	a := &api{
		logger: d.Logger, mailboxes: d.Mailboxes, domains: d.Domains, messages: d.Messages, files: d.Attachments, events: d.Events,
		previews: d.Previews, previewOrigin: d.PreviewOrigin,
		clientIP: d.ClientIP, cookies: cookieJar{secure: d.SecureCookie}, limits: d.Limits,
		runtime: d.Runtime, metrics: d.Metrics, now: d.Now,
		createLimit: ratelimit.NewTiered(d.Limits.CreatePerHour, time.Hour, d.Limits.CreateBurst, d.Limits.MaxTrackedClients, networkFactor),
		apiLimit:    ratelimit.NewTiered(d.Limits.APIPerMinute, time.Minute, d.Limits.APIPerMinute, d.Limits.MaxTrackedClients, networkFactor),
		authFailures: ratelimit.NewTiered(d.Limits.AuthFailuresPerMinute, time.Minute, d.Limits.AuthFailuresPerMinute,
			d.Limits.MaxTrackedClients, networkFactor),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]string{"status": "ok"}})
	})
	mux.HandleFunc("GET /api/v1/ready", readyHandler(d))

	for _, rt := range a.routes() {
		mux.Handle(rt.pattern, a.limit(a.apiLimit, limiterAPI, rt.handler))
	}
	if d.Admin != nil {
		perMin := max(1, d.Admin.LoginPerMinute)
		adm := &adminAPI{api: a, d: *d.Admin,
			loginLimit: ratelimit.NewTiered(perMin, time.Minute, perMin, d.Limits.MaxTrackedClients, networkFactor)}
		for _, rt := range adm.routes() {
			mux.Handle(rt.pattern, a.limit(a.apiLimit, limiterAPI, rt.handler))
		}
	}

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, http.StatusNotFound, "not_found", "The requested endpoint does not exist.")
	})
	return httpx.ObserveFunc(d.Logger, httpx.SecurityHeaders(csrf(mux)), a.metrics.observe)
}

type route struct {
	pattern string
	handler http.HandlerFunc
}

// routes lists every mailbox-facing endpoint. Each must be documented in
// api/openapi.yaml (enforced by TestRoutesAreDocumented).
func (a *api) routes() []route {
	return []route{
		{"GET /api/v1/domains", a.listDomains},
		{"POST /api/v1/addresses", a.limit(a.createLimit, limiterCreate, a.createAddress)},
		{"GET /api/v1/addresses", a.listAddresses},
		{"GET /api/v1/addresses/{id}", a.getAddress},
		{"POST /api/v1/addresses/{id}/refresh", a.refreshAddress},
		{"DELETE /api/v1/addresses/{id}", a.deleteAddress},
		{"GET /api/v1/inbox/{id}", a.listInbox},
		{"DELETE /api/v1/inbox/{id}", a.clearInbox},
		{"POST /api/v1/inbox/{id}/delete", a.bulkDelete},
		{"GET /api/v1/messages/{id}", a.getMessage},
		{"DELETE /api/v1/messages/{id}", a.deleteMessage},
		{"POST /api/v1/messages/{id}/preview", a.createPreview},
		{"GET /api/v1/attachments/{id}", a.getAttachment},
		{"GET /api/v1/events", a.streamEvents},
	}
}

// Internal returns the handler for the internal service API.
func Internal(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+contract.PathHealth, func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, contract.HealthResponse{
			Status: "ok", Service: "tempora-api", ContractVersion: contract.Version,
		})
	})
	in := &internalAPI{logger: d.Logger, domains: d.Domains, ingest: d.Ingest, events: d.Events}
	mux.HandleFunc("GET "+contract.PathDomainPrefix+"{name}", in.domain)
	mux.HandleFunc("GET "+contract.PathRecipientPrefix+"{address}", in.recipient)
	mux.HandleFunc("POST "+contract.PathMessages, in.messages)
	if d.Registry != nil {
		mux.HandleFunc("GET /internal/v1/metrics", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			d.Registry.WriteText(w)
		})
	}
	return httpx.Observe(d.Logger, svcauth.Require(d.InternalToken, d.Logger, mux))
}

// readyHandler runs every readiness check. The public response lists only
// check names and pass/fail; failure details go to the log, not the client.
func readyHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		checks := make(map[string]string, len(d.Checks))
		ready := true
		for _, c := range d.Checks {
			if err := c.Check(ctx); err != nil {
				ready = false
				checks[c.Name()] = "fail"
				d.Logger.Warn("readiness check failed", "check", c.Name(), "error", err)
				continue
			}
			checks[c.Name()] = "ok"
		}
		status, code := "ready", http.StatusOK
		if !ready {
			status, code = "not_ready", http.StatusServiceUnavailable
		}
		httpx.JSON(w, code, map[string]any{"data": map[string]any{"status": status, "checks": checks}})
	}
}
