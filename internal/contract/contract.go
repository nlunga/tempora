// Package contract defines the versioned internal API between the email
// engine (tempora-mailer) and the core backend (tempora-api). It is the
// ONLY package both components share besides internal/platform, so any
// change here is a deliberate, reviewable change to the service contract.
//
// Compatibility rule: additive changes (new optional fields, new endpoints)
// keep Version. Removing or changing the meaning of a field requires a new
// Version, and the API must keep serving the previous version until every
// deployed mailer has been upgraded.
package contract

// Version is the internal contract version spoken by this build.
const Version = "1"

// Header names used on every internal request.
const (
	HeaderVersion = "X-Tempora-Contract"
	HeaderService = "X-Tempora-Service"
)

// Internal endpoint paths served by tempora-api on its internal listener.
const (
	PathHealth = "/internal/v1/health"
)

// HealthResponse is returned by PathHealth.
type HealthResponse struct {
	Status          string `json:"status"`
	Service         string `json:"service"`
	ContractVersion string `json:"contract_version"`
}
