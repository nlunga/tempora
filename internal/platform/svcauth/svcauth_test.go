package svcauth

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nlunga/tempora/internal/contract"
)

func TestRequire(t *testing.T) {
	token := strings.Repeat("k", 48)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := Require(token, logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	cases := []struct {
		name   string
		prep   func(r *http.Request)
		status int
	}{
		{"no credentials", func(r *http.Request) {}, http.StatusUnauthorized},
		{"wrong token", func(r *http.Request) { Sign(r, strings.Repeat("x", 48), "test") }, http.StatusUnauthorized},
		{"token prefix only", func(r *http.Request) { Sign(r, token[:10], "test") }, http.StatusUnauthorized},
		{"non-bearer scheme", func(r *http.Request) {
			r.Header.Set("Authorization", "Basic "+token)
			r.Header.Set(contract.HeaderVersion, contract.Version)
		}, http.StatusUnauthorized},
		{"wrong contract version", func(r *http.Request) {
			Sign(r, token, "test")
			r.Header.Set(contract.HeaderVersion, "999")
		}, http.StatusUpgradeRequired},
		{"valid", func(r *http.Request) { Sign(r, token, "test") }, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/internal/v1/health", nil)
			tc.prep(r)
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, r)
			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d", rr.Code, tc.status)
			}
		})
	}
}
