// Package svcauth authenticates requests between Tempora services.
//
// Each internal request carries a shared bearer token (provisioned as a
// Docker secret), the calling service's name and the contract version.
// Tokens are compared in constant time over their SHA-256 digests so that
// neither content nor length leaks through timing.
package svcauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/httpx"
)

// Require returns middleware that rejects requests without a valid token
// (401) or with an unsupported contract version (426).
func Require(token string, logger *slog.Logger, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		gotSum := sha256.Sum256([]byte(got))
		if !ok || subtle.ConstantTimeCompare(want[:], gotSum[:]) != 1 {
			logger.Warn("internal auth failed", "path", r.URL.Path, "caller_service", r.Header.Get(contract.HeaderService))
			httpx.Error(w, r, http.StatusUnauthorized, "unauthorized", "Missing or invalid service credentials.")
			return
		}
		if v := r.Header.Get(contract.HeaderVersion); v != contract.Version {
			httpx.Error(w, r, http.StatusUpgradeRequired, "contract_mismatch",
				"Unsupported internal contract version; expected "+contract.Version+".")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Sign adds the authentication and contract headers to an outgoing request.
func Sign(r *http.Request, token, service string) {
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set(contract.HeaderVersion, contract.Version)
	r.Header.Set(contract.HeaderService, service)
}
