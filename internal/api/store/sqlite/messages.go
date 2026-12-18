package sqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nlunga/tempora/internal/api/message"
	"github.com/nlunga/tempora/internal/platform/ids"
)

const summaryColumns = `id, from_address, from_name, subject, snippet, received_at,
	size_bytes, has_attachments, is_read`

func scanSummary(row interface{ Scan(...any) error }, extra ...any) (message.Summary, error) {
	var m message.Summary
	var received int64
	var hasAtt, isRead int
	dest := append([]any{&m.ID, &m.FromAddress, &m.FromName, &m.Subject, &m.Snippet, &received,
		&m.SizeBytes, &hasAtt, &isRead}, extra...)
	if err := row.Scan(dest...); err != nil {
		return m, err
	}
	m.ReceivedAt = fromMs(received)
	m.HasAttachments, m.IsRead = hasAtt == 1, isRead == 1
	return m, nil
}

// Cursor format: base64url("<received_at_ms>.<message id>").
func encodeCursor(s message.Summary) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d.%s", ms(s.ReceivedAt), s.ID)))
}

func decodeCursor(c string) (int64, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, "", message.ErrBadCursor
	}
	tsStr, id, ok := strings.Cut(string(raw), ".")
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if !ok || err != nil || !ids.Valid(id) {
		return 0, "", message.ErrBadCursor
	}
	return ts, id, nil
}

// escapeLike escapes LIKE wildcards so user search text matches literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListMessages returns one keyset-paginated page of a mailbox's messages.
// PG: SQLite LIKE is ASCII case-insensitive; PostgreSQL needs ILIKE.
func (s *Store) ListMessages(ctx context.Context, q message.ListQuery) (message.Page, error) {
	var page message.Page
	where := []string{"address_id = ?"}
	args := []any{q.MailboxID}

	if q.Search != "" {
		p := "%" + escapeLike(q.Search) + "%"
		where = append(where, `(subject LIKE ? ESCAPE '\' OR from_address LIKE ? ESCAPE '\'
			OR from_name LIKE ? ESCAPE '\' OR snippet LIKE ? ESCAPE '\')`)
		args = append(args, p, p, p, p)
	}
	cmp, order := "<", "DESC"
	if q.Sort == message.SortOldest {
		cmp, order = ">", "ASC"
	}
	if q.Cursor != "" {
		ts, id, err := decodeCursor(q.Cursor)
		if err != nil {
			return page, err
		}
		where = append(where, fmt.Sprintf("(received_at %s ? OR (received_at = ? AND id %s ?))", cmp, cmp))
		args = append(args, ts, ts, id)
	}
	// Only constant fragments are concatenated; every user-supplied value
	// (mailbox ID, search text, cursor) is a bound parameter, and the sort
	// direction comes from a fixed pair.
	query := `SELECT ` + summaryColumns + ` FROM email_messages WHERE ` + strings.Join(where, " AND ") + //nolint:gosec // G202: constant fragments only
		fmt.Sprintf(" ORDER BY received_at %s, id %s LIMIT ?", order, order)
	args = append(args, q.Limit+1)

	rows, err := s.db.R.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	defer func() { _ = rows.Close() }()
	page.Messages = []message.Summary{}
	for rows.Next() {
		m, err := scanSummary(rows)
		if err != nil {
			return page, err
		}
		page.Messages = append(page.Messages, m)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Messages) > q.Limit {
		page.Messages = page.Messages[:q.Limit]
		page.NextCursor = encodeCursor(page.Messages[q.Limit-1])
	}
	err = s.db.R.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(sum(CASE WHEN is_read = 0 THEN 1 ELSE 0 END), 0)
		FROM email_messages WHERE address_id = ?`, q.MailboxID).Scan(&page.Total, &page.Unread)
	return page, err
}

// GetMessage returns one message, scoped to its mailbox.
func (s *Store) GetMessage(ctx context.Context, mailboxID, messageID string) (message.Message, error) {
	var m message.Message
	var to string
	var sent sql.NullInt64
	var text sql.NullString
	var hasHTML int
	row := s.db.R.QueryRowContext(ctx, `
		SELECT `+summaryColumns+`, to_address, sent_at, text_body,
		       CASE WHEN html_body IS NULL OR html_body = '' THEN 0 ELSE 1 END
		FROM email_messages WHERE id = ? AND address_id = ?`, messageID, mailboxID)
	sum, err := scanSummary(row, &to, &sent, &text, &hasHTML)
	if errors.Is(err, sql.ErrNoRows) {
		return m, message.ErrNotFound
	}
	if err != nil {
		return m, err
	}
	m.Summary, m.ToAddress, m.SentAt, m.TextBody, m.HasHTML = sum, to, nullMs(sent), text.String, hasHTML == 1

	rows, err := s.db.R.QueryContext(ctx, `
		SELECT id, filename, content_type, size_bytes, is_inline
		FROM email_attachments WHERE message_id = ? ORDER BY created_at, id`, messageID)
	if err != nil {
		return m, err
	}
	defer func() { _ = rows.Close() }()
	m.Attachments = []message.Attachment{}
	for rows.Next() {
		var a message.Attachment
		var inline int
		if err := rows.Scan(&a.ID, &a.Filename, &a.ContentType, &a.SizeBytes, &inline); err != nil {
			return m, err
		}
		a.IsInline = inline == 1
		m.Attachments = append(m.Attachments, a)
	}
	return m, rows.Err()
}

// MarkRead marks a message as read.
func (s *Store) MarkRead(ctx context.Context, mailboxID, messageID string) error {
	_, err := s.db.W.ExecContext(ctx,
		`UPDATE email_messages SET is_read = 1 WHERE id = ? AND address_id = ? AND is_read = 0`, messageID, mailboxID)
	return err
}

// MessageMailbox returns the owning mailbox ID of a message.
func (s *Store) MessageMailbox(ctx context.Context, messageID string) (string, error) {
	var id string
	err := s.db.R.QueryRowContext(ctx, `SELECT address_id FROM email_messages WHERE id = ?`, messageID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", message.ErrNotFound
	}
	return id, err
}

// DeleteMessages deletes the given messages that belong to the mailbox.
// IDs belonging to other mailboxes are silently ignored.
func (s *Store) DeleteMessages(ctx context.Context, mailboxID string, messageIDs []string) (int, error) {
	if len(messageIDs) == 0 {
		return 0, nil
	}
	args := []any{mailboxID}
	for _, id := range messageIDs {
		args = append(args, id)
	}
	res, err := s.db.W.ExecContext(ctx,
		// Only generated "?" placeholders are concatenated; IDs are bound.
		`DELETE FROM email_messages WHERE address_id = ? AND id IN (`+placeholders(len(messageIDs))+`)`, args...) //nolint:gosec // G202: placeholders only
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ClearMailbox deletes every message in the mailbox.
func (s *Store) ClearMailbox(ctx context.Context, mailboxID string) (int, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM email_messages WHERE address_id = ?`, mailboxID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// InsertMessage stores a message idempotently. The INSERT ... SELECT only
// produces a row while the mailbox is active and unexpired, so a message
// can never land in an expired or deleted mailbox, even under races with
// expiry or deletion (all writes are serialised through one connection and
// this runs in a single transaction).
func (s *Store) InsertMessage(ctx context.Context, m message.New) (string, bool, error) {
	var id string
	var dup bool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM email_messages WHERE address_id = ? AND ingest_key = ?`, m.MailboxID, m.IngestKey).Scan(&id)
		if err == nil {
			dup = true
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO email_messages (id, address_id, ingest_key, from_address, from_name, to_address,
				subject, snippet, text_body, html_body, message_id_header, sent_at, received_at, size_bytes)
			SELECT ?, a.id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			FROM temporary_addresses a JOIN email_domains d ON d.id = a.domain_id
			WHERE a.id = ? AND a.status = 'active' AND a.expires_at > ? AND d.accepts_mail = 1`,
			m.ID, m.IngestKey, m.FromAddress, m.FromName, m.ToAddress, m.Subject, m.Snippet,
			m.TextBody, m.HTMLBody, nullStr(m.MessageIDHeader), optMs(m.SentAt), ms(m.ReceivedAt), m.SizeBytes,
			m.MailboxID, ms(m.ReceivedAt))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return message.ErrMailboxInactive
		}
		id = m.ID
		// Domain availability tracking.
		_, err = tx.ExecContext(ctx, `
			UPDATE email_domains SET last_received_at = ?
			WHERE id = (SELECT domain_id FROM temporary_addresses WHERE id = ?)`, ms(m.ReceivedAt), m.MailboxID)
		return err
	})
	return id, dup, err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
