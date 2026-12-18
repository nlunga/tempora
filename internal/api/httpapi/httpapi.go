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

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

// ReadinessChecker reports whether a dependency is ready to serve traffic.
type ReadinessChecker interface {
	Name() string
	Check(ctx context.Context) error
}

// Deps are the collaborators the HTTP layer needs.
type Deps struct {
	Logger        *slog.Logger
	InternalToken string
	Checks        []ReadinessChecker
}

// Public returns the handler for the public API.
func Public(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]any{"data": map[string]string{"status": "ok"}})
	})
	mux.HandleFunc("GET /api/v1/ready", readyHandler(d))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, r, http.StatusNotFound, "not_found", "The requested endpoint does not exist.")
	})
	return httpx.Observe(d.Logger, httpx.SecurityHeaders(mux))
}

// Internal returns the handler for the internal service API.
func Internal(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+contract.PathHealth, func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, contract.HealthResponse{
			Status: "ok", Service: "tempora-api", ContractVersion: contract.Version,
		})
	})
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
