package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

type fakeCheck struct {
	name string
	err  error
}

func (f fakeCheck) Name() string                  { return f.name }
func (f fakeCheck) Check(_ context.Context) error { return f.err }

var token = strings.Repeat("t", 40)

func deps(checks ...ReadinessChecker) Deps {
	return Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), InternalToken: token, Checks: checks}
}

func TestHealth(t *testing.T) {
	rr := httptest.NewRecorder()
	Public(deps()).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content-type = %q", ct)
	}
}

func TestReadyReportsFailuresWithoutDetails(t *testing.T) {
	h := Public(deps(fakeCheck{"database", nil}, fakeCheck{"migrations", errors.New("secret internal detail")}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rr.Code)
	}
	if strings.Contains(rr.Body.String(), "secret internal detail") {
		t.Error("readiness leaked error details")
	}
	var body struct {
		Data struct {
			Status string            `json:"status"`
			Checks map[string]string `json:"checks"`
		} `json:"data"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Checks["database"] != "ok" || body.Data.Checks["migrations"] != "fail" {
		t.Errorf("checks = %+v", body.Data.Checks)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	rr := httptest.NewRecorder()
	Public(deps()).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/nope", nil))
	if rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), `"not_found"`) {
		t.Fatalf("got %d %s", rr.Code, rr.Body.String())
	}
}

func TestInternalRoutesNotOnPublicHandler(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, contract.PathHealth, nil)
	svcauth.Sign(r, token, "test")
	rr := httptest.NewRecorder()
	Public(deps()).ServeHTTP(rr, r)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("internal path reachable on public handler: %d", rr.Code)
	}
}

func TestInternalHealthRequiresAuth(t *testing.T) {
	h := Internal(deps())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, contract.PathHealth, nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", rr.Code)
	}
	r := httptest.NewRequest(http.MethodGet, contract.PathHealth, nil)
	svcauth.Sign(r, token, "test")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	if rr.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d", rr.Code)
	}
}
