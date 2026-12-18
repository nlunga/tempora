package apiclient

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

// Exercises the real svcauth middleware the API uses, so a contract or
// auth mismatch between the two components fails this test.
func TestHealthAgainstAuthenticatedServer(t *testing.T) {
	token := strings.Repeat("s", 40)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+contract.PathHealth, func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, contract.HealthResponse{Status: "ok", Service: "tempora-api", ContractVersion: contract.Version})
	})
	srv := httptest.NewServer(svcauth.Require(token, slog.New(slog.NewTextHandler(io.Discard, nil)), mux))
	defer srv.Close()

	h, err := New(srv.URL+"/", token).Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.ContractVersion != contract.Version {
		t.Errorf("contract version = %q", h.ContractVersion)
	}

	_, err = New(srv.URL, strings.Repeat("w", 40)).Health(context.Background())
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusUnauthorized || se.Code != "unauthorized" {
		t.Fatalf("expected 401 StatusError, got %v", err)
	}
	if se.Temporary() {
		t.Error("401 must not be retryable")
	}
}

func TestTemporary(t *testing.T) {
	for status, want := range map[int]bool{400: false, 404: false, 429: true, 500: true, 503: true} {
		if got := (&StatusError{Status: status}).Temporary(); got != want {
			t.Errorf("Temporary(%d) = %v, want %v", status, got, want)
		}
	}
}
