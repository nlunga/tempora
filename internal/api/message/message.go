// Package message provides read and delete operations on stored messages.
// Callers must authorize the owning mailbox first (see httpapi); every
// store method is additionally scoped by mailbox ID so a message can never
// be read or deleted through a different mailbox.
package message

import (
	"context"
	"errors"
	"time"
)

// Errors.
var (
	// ErrNotFound is returned when a message does not exist in the mailbox.
	ErrNotFound = errors.New("message not found")
	// ErrMailboxInactive is returned when storing into an expired, deleted
	// or unknown mailbox, or one whose domain has stopped receiving.
	ErrMailboxInactive = errors.New("mailbox is not active")
)

// Summary is the inbox-list view of a message.
type Summary struct {
	ID             string
	FromAddress    string
	FromName       string
	Subject        string
	Snippet        string
	ReceivedAt     time.Time
	SizeBytes      int64
	HasAttachments bool
	IsRead         bool
}

// Attachment is attachment metadata (content is streamed separately).
type Attachment struct {
	ID          string
	Filename    string
	ContentType string
	SizeBytes   int64
	// ContentID lets HTML bodies reference inline parts as "cid:<id>".
	ContentID string
	IsInline  bool
}

// Message is the full view of one message. The HTML body is deliberately
// not part of this type: untrusted HTML is only ever rendered by the
// isolated preview origin (Phase 7). HasHTML tells the UI it is available.
type Message struct {
	Summary
	ToAddress   string
	SentAt      *time.Time
	TextBody    string
	HasHTML     bool
	Attachments []Attachment
	// OmittedAttachments counts attachments not stored (size/count limits).
	OmittedAttachments int
}

// StoredAttachment is attachment metadata plus where its content lives,
// used by the download path.
type StoredAttachment struct {
	Attachment
	MessageID  string
	StorageKey string
}

// NewAttachment is an attachment whose content is already written to
// attachment storage under StorageKey.
type NewAttachment struct {
	ID          string
	Filename    string
	ContentType string
	SizeBytes   int64
	StorageKey  string
	SHA256      string
	ContentID   string
	IsInline    bool
}

// New is a parsed message to be stored (used by the ingest path).
type New struct {
	ID              string
	MailboxID       string
	IngestKey       string
	FromAddress     string
	FromName        string
	ToAddress       string
	Subject         string
	Snippet         string
	TextBody        *string
	HTMLBody        *string
	MessageIDHeader string
	SentAt          *time.Time
	ReceivedAt      time.Time
	SizeBytes       int64
	Attachments     []NewAttachment
	// OmittedAttachments counts attachments not stored (size/count limits).
	OmittedAttachments int
}

// Sort orders.
const (
	SortNewest = "newest"
	SortOldest = "oldest"
)

// ListQuery selects a page of a mailbox's messages.
type ListQuery struct {
	MailboxID string
	Search    string
	Sort      string
	Limit     int
	Cursor    string
}

// Page is one page of results plus mailbox-wide counters.
type Page struct {
	Messages   []Summary
	NextCursor string
	Total      int
	Unread     int
}

// ErrBadCursor is returned for malformed pagination cursors.
var ErrBadCursor = errors.New("invalid cursor")

// Store is the persistence the message module needs.
type Store interface {
	ListMessages(ctx context.Context, q ListQuery) (Page, error)
	GetMessage(ctx context.Context, mailboxID, messageID string) (Message, error)
	// HTMLBody returns the stored HTML body ("" if none), scoped to its
	// mailbox. It must never be rendered on the application origin.
	HTMLBody(ctx context.Context, mailboxID, messageID string) (string, error)
	MarkRead(ctx context.Context, mailboxID, messageID string) error
	// MessageMailbox returns the ID of the mailbox that owns messageID.
	MessageMailbox(ctx context.Context, messageID string) (string, error)
	DeleteMessages(ctx context.Context, mailboxID string, messageIDs []string) (int, error)
	ClearMailbox(ctx context.Context, mailboxID string) (int, error)
	// InsertMessage stores m if its mailbox is active and unexpired at
	// m.ReceivedAt (else ErrMailboxInactive); a duplicate ingest key returns
	// the existing message ID with duplicate=true.
	InsertMessage(ctx context.Context, m New) (id string, duplicate bool, err error)
	// MessageByIngestKey returns the ID of an already stored message.
	MessageByIngestKey(ctx context.Context, mailboxID, ingestKey string) (string, error)
	// GetAttachment returns an attachment and the mailbox owning it.
	GetAttachment(ctx context.Context, attachmentID string) (a StoredAttachment, mailboxID string, err error)
}

// ErrAttachmentNotFound is returned for unknown attachments.
var ErrAttachmentNotFound = errors.New("attachment not found")
