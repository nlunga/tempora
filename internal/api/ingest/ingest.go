// Package ingest stores messages delivered by the email engine.
//
// Delivery is idempotent: a message is identified by (mailbox, ingest key),
// and a repeated delivery returns the existing message without writing
// anything. Attachment files are written before the database transaction
// and removed again if it does not commit. The orphan sweeper is a safety
// net for crashes in between.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nlunga/tempora/internal/api/attachments"
	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/ids"
)

// Errors. All of them are permanent for the message concerned.
var (
	ErrInvalid  = errors.New("invalid message")
	ErrTooLarge = errors.New("message or attachment too large")
	// ErrMailboxInactive: the recipient cannot receive mail (unknown,
	// ended, expired, or its domain stopped receiving).
	ErrMailboxInactive = message.ErrMailboxInactive
)

// Store is the persistence ingestion needs.
type Store interface {
	ResolveRecipient(ctx context.Context, address string, now time.Time) (mailboxID string, maxBytes int64, err error)
	MessageByIngestKey(ctx context.Context, mailboxID, ingestKey string) (string, error)
	InsertMessage(ctx context.Context, m message.New) (id string, duplicate bool, err error)
}

// Limits bound what is accepted.
type Limits struct {
	MaxMessageBytes    int64
	MaxAttachmentBytes int64
	MaxAttachments     int
	MaxTextBytes       int
	MaxHTMLBytes       int
}

// Service implements ingestion.
type Service struct {
	store  Store
	files  *attachments.Store
	limits Limits
	now    func() time.Time
}

// New returns an ingestion service.
func New(store Store, files *attachments.Store, limits Limits) *Service {
	return &Service{store: store, files: files, limits: limits, now: time.Now}
}

// WithClock overrides the time source (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// Limits returns the configured limits.
func (s *Service) Limits() Limits { return s.limits }

// Recipient reports whether address can receive mail now.
func (s *Service) Recipient(ctx context.Context, address string) (contract.RecipientResponse, error) {
	addr := strings.ToLower(strings.TrimSpace(address))
	if !validAddress(addr) {
		return contract.RecipientResponse{}, ErrMailboxInactive
	}
	_, limit, err := s.store.ResolveRecipient(ctx, addr, s.now())
	if err != nil {
		return contract.RecipientResponse{}, err
	}
	return contract.RecipientResponse{Address: addr, MaxMessageBytes: limit}, nil
}

// Delivery is an in-progress ingestion of one message.
type Delivery struct {
	svc       *Service
	msg       message.New
	declared  []contract.IngestAttachment
	written   []string
	committed bool
}

// Begin validates metadata and resolves the recipient. If the message was
// already stored, it returns the existing result and a nil Delivery.
func (s *Service) Begin(ctx context.Context, in contract.IngestMessage) (*Delivery, *contract.IngestResult, error) {
	now := s.now()
	recipient := strings.ToLower(strings.TrimSpace(in.Recipient))
	if !validAddress(recipient) || !validIngestKey(in.IngestKey) || in.SizeBytes < 0 {
		return nil, nil, ErrInvalid
	}
	if in.SizeBytes > s.limits.MaxMessageBytes ||
		(in.TextBody != nil && len(*in.TextBody) > s.limits.MaxTextBytes) ||
		(in.HTMLBody != nil && len(*in.HTMLBody) > s.limits.MaxHTMLBytes) {
		return nil, nil, ErrTooLarge
	}
	if len(in.Attachments) > s.limits.MaxAttachments || in.OmittedAttachments < 0 {
		return nil, nil, ErrInvalid
	}
	for _, a := range in.Attachments {
		if a.SizeBytes < 0 || a.SizeBytes > s.limits.MaxAttachmentBytes {
			return nil, nil, ErrTooLarge
		}
	}

	mailboxID, _, err := s.store.ResolveRecipient(ctx, recipient, now)
	if err != nil {
		// A message stored before the mailbox ended is still a duplicate,
		// but its mailbox can no longer be resolved; either way, there is
		// nothing to store.
		return nil, nil, err
	}
	if id, err := s.store.MessageByIngestKey(ctx, mailboxID, in.IngestKey); err == nil {
		return nil, &contract.IngestResult{ID: id, Duplicate: true}, nil
	} else if !errors.Is(err, message.ErrNotFound) {
		return nil, nil, err
	}

	received := in.ReceivedAt
	if received.IsZero() || received.After(now.Add(5*time.Minute)) {
		received = now
	}
	text, html := cleanBody(in.TextBody), cleanBody(in.HTMLBody)
	d := &Delivery{svc: s, declared: in.Attachments, msg: message.New{
		ID:                 ids.NewTimeOrdered(received),
		MailboxID:          mailboxID,
		IngestKey:          in.IngestKey,
		FromAddress:        clip(cleanLine(in.FromAddress), 320),
		FromName:           clip(cleanLine(in.FromName), 200),
		ToAddress:          clip(cleanLine(in.ToAddress), 1000),
		Subject:            clip(cleanLine(in.Subject), 998),
		MessageIDHeader:    clip(cleanLine(in.MessageID), 998),
		SentAt:             in.SentAt,
		ReceivedAt:         received,
		SizeBytes:          in.SizeBytes,
		TextBody:           text,
		HTMLBody:           html,
		Snippet:            Snippet(text, html),
		OmittedAttachments: in.OmittedAttachments,
	}}
	if d.msg.ToAddress == "" {
		d.msg.ToAddress = recipient
	}
	return d, nil, nil
}

// MailboxID is the recipient mailbox the delivery is for.
func (d *Delivery) MailboxID() string { return d.msg.MailboxID }

// Expected is the number of attachment parts the delivery still needs.
func (d *Delivery) Expected() int { return len(d.declared) - len(d.msg.Attachments) }

// AddAttachment stores the next declared attachment's content.
func (d *Delivery) AddAttachment(r io.Reader) error {
	i := len(d.msg.Attachments)
	if i >= len(d.declared) {
		return fmt.Errorf("%w: more attachment parts than declared", ErrInvalid)
	}
	meta := d.declared[i]
	ctype := NormalizeContentType(meta.ContentType)
	filename := SanitizeFilename(meta.Filename)
	if filename == defaultFilename {
		filename += defaultExtensions[ctype]
	}
	w, err := d.svc.files.Write(r, d.svc.limits.MaxAttachmentBytes)
	if errors.Is(err, attachments.ErrTooLarge) {
		return ErrTooLarge
	}
	if err != nil {
		return err
	}
	d.written = append(d.written, w.Key)
	d.msg.Attachments = append(d.msg.Attachments, message.NewAttachment{
		ID:          ids.New(),
		Filename:    filename,
		ContentType: ctype,
		SizeBytes:   w.Size,
		StorageKey:  w.Key,
		SHA256:      w.SHA256,
		ContentID:   clip(cleanLine(strings.Trim(meta.ContentID, "<> ")), 250),
		IsInline:    meta.Inline,
	})
	return nil
}

// Commit stores the message. A concurrent delivery of the same message
// that committed first makes this one a duplicate; its files are removed.
func (d *Delivery) Commit(ctx context.Context) (contract.IngestResult, error) {
	if d.Expected() != 0 {
		return contract.IngestResult{}, fmt.Errorf("%w: %d attachment part(s) missing", ErrInvalid, d.Expected())
	}
	id, dup, err := d.svc.store.InsertMessage(ctx, d.msg)
	if err != nil {
		return contract.IngestResult{}, err
	}
	if dup {
		return contract.IngestResult{ID: id, Duplicate: true}, nil
	}
	d.committed = true
	return contract.IngestResult{ID: id}, nil
}

// Close removes written files unless the delivery committed. Call it in a
// defer after Begin.
func (d *Delivery) Close() {
	if d == nil || d.committed {
		return
	}
	for _, k := range d.written {
		_ = d.svc.files.Remove(k)
	}
}

// defaultFilename names parts that arrive without a usable filename.
const defaultFilename = "attachment"

// defaultExtensions gives unnamed parts of common types a useful extension.
var defaultExtensions = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp",
	"image/svg+xml": ".svg", "application/pdf": ".pdf", "text/plain": ".txt", "text/csv": ".csv",
	"text/html": ".html", "text/calendar": ".ics", "message/rfc822": ".eml", "application/zip": ".zip",
}

// validIngestKey accepts a lowercase hex SHA-256 digest of the raw message.
func validIngestKey(k string) bool {
	if len(k) != 64 {
		return false
	}
	for _, c := range k {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func validAddress(a string) bool {
	if len(a) > 320 {
		return false
	}
	p, err := mail.ParseAddress(a)
	return err == nil && p.Address == a && strings.Count(a, "@") == 1
}

// cleanLine makes a header-derived value safe to store and display: valid
// UTF-8, no control characters, single line.
func cleanLine(s string) string {
	s = strings.ToValidUTF8(s, "�")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

func cleanBody(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.ToValidUTF8(strings.ReplaceAll(*p, "\x00", ""), "�")
	return &s
}

// clip truncates to at most n bytes on a rune boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SanitizeFilename returns a display-safe filename: no directory parts,
// control characters, or leading dots; at most 200 bytes; a fallback when
// nothing usable remains. It is only ever shown and offered as a download
// name, never used as a path.
func SanitizeFilename(name string) string {
	name = strings.ReplaceAll(cleanLine(name), "\\", "/")
	name = path.Base(name)
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '"', r == '<', r == '>', r == ':', r == '|', r == '?', r == '*', r == '/':
			return '_'
		case unicode.Is(unicode.Cf, r), unicode.IsControl(r):
			// Invisible format characters (such as U+202E RIGHT-TO-LEFT
			// OVERRIDE) can disguise "evil\u202Efdp.exe" as "evilexe.pdf".
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	if name == "" || name == "_" {
		return defaultFilename
	}
	if len(name) > 200 {
		ext := path.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		name = clip(name, 200-len(ext)) + ext
	}
	return name
}

// NormalizeContentType returns "type/subtype" lowercased, or
// application/octet-stream when unparseable.
func NormalizeContentType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil || !strings.Contains(mt, "/") || len(mt) > 127 {
		return "application/octet-stream"
	}
	return mt
}

// Snippet is a short single-line preview from the text body, or from the
// HTML body with tags removed when there is no text.
func Snippet(text, html *string) string {
	src := ""
	switch {
	case text != nil && strings.TrimSpace(*text) != "":
		src = *text
	case html != nil:
		src = StripTags(*html)
	}
	if len(src) > 4096 {
		src = clip(src, 4096)
	}
	return clip(strings.Join(strings.Fields(src), " "), 200)
}

// StripTags removes markup for a plain-text preview: tags are dropped,
// <script>/<style> content is skipped, and common entities are decoded.
// The result is never rendered as HTML.
func StripTags(s string) string {
	var b strings.Builder
	lower := strings.ToLower(s)
	for i := 0; i < len(s); {
		if s[i] != '<' {
			b.WriteByte(s[i])
			i++
			continue
		}
		for _, skip := range []string{"script", "style", "head"} {
			if strings.HasPrefix(lower[i+1:], skip) {
				if end := strings.Index(lower[i:], "</"+skip); end >= 0 {
					i += end
				}
				break
			}
		}
		end := strings.IndexByte(s[i:], '>')
		if end < 0 {
			break
		}
		i += end + 1
		b.WriteByte(' ')
	}
	return strings.NewReplacer("&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">",
		"&quot;", "\"", "&#39;", "'").Replace(b.String())
}
