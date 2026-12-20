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

import "time"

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
	// PathDomainPrefix + <domain> → DomainResponse, or 404 if not configured.
	PathDomainPrefix = "/internal/v1/domains/"
	// PathRecipientPrefix + <address> → RecipientResponse, or 404 if the
	// address cannot receive mail now (unknown, ended, expired, or its
	// domain stopped receiving).
	PathRecipientPrefix = "/internal/v1/recipients/"
	// PathMessages accepts a multipart/form-data upload: a "metadata" part
	// (IngestMessage JSON) followed by one "attachment" part per
	// IngestMessage.Attachments entry, in the same order.
	PathMessages = "/internal/v1/messages"
)

// Multipart field names for PathMessages.
const (
	FieldMetadata   = "metadata"
	FieldAttachment = "attachment"
)

// Error codes returned by PathMessages that are permanent: retrying the
// same message can never succeed.
const (
	CodeMailboxInactive = "mailbox_inactive"
	CodeInvalidMessage  = "invalid_message"
	CodeTooLarge        = "too_large"
)

// Body size caps. The mailer truncates bodies to these; the API rejects
// anything larger.
const (
	MaxTextBodyBytes = 1 << 20
	MaxHTMLBodyBytes = 4 << 20
)

// HealthResponse is returned by PathHealth.
type HealthResponse struct {
	Status          string `json:"status"`
	Service         string `json:"service"`
	ContractVersion string `json:"contract_version"`
}

// DomainResponse describes a configured receiving domain.
type DomainResponse struct {
	Name string `json:"name"`
	// AcceptsMail is false when an administrator stopped receiving.
	AcceptsMail bool `json:"accepts_mail"`
	// MaxMessageBytes is the per-domain limit, or 0 for the global limit.
	MaxMessageBytes int64 `json:"max_message_bytes"`
}

// RecipientResponse confirms an address can receive mail.
type RecipientResponse struct {
	Address         string `json:"address"`
	MaxMessageBytes int64  `json:"max_message_bytes"`
}

// IngestMessage is the parsed form of one received message for one
// recipient. Bodies are UTF-8. HTML is stored unsanitised and is only ever
// served from the isolated preview origin.
type IngestMessage struct {
	// IngestKey makes delivery idempotent: the same key for the same
	// recipient is stored once. It is the lowercase hex SHA-256 of the raw
	// message.
	IngestKey   string     `json:"ingest_key"`
	Recipient   string     `json:"recipient"`
	FromAddress string     `json:"from_address"`
	FromName    string     `json:"from_name"`
	ToAddress   string     `json:"to_address"`
	Subject     string     `json:"subject"`
	MessageID   string     `json:"message_id"`
	SentAt      *time.Time `json:"sent_at,omitempty"`
	ReceivedAt  time.Time  `json:"received_at"`
	SizeBytes   int64      `json:"size_bytes"`
	TextBody    *string    `json:"text_body,omitempty"`
	HTMLBody    *string    `json:"html_body,omitempty"`
	// OmittedAttachments counts attachments dropped by size/count limits.
	OmittedAttachments int                `json:"omitted_attachments"`
	Attachments        []IngestAttachment `json:"attachments"`
}

// IngestAttachment describes one attachment part.
type IngestAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentID   string `json:"content_id,omitempty"`
	Inline      bool   `json:"inline"`
}

// IngestResult is returned by PathMessages (201 new, 200 duplicate).
type IngestResult struct {
	ID        string `json:"id"`
	Duplicate bool   `json:"duplicate"`
}
