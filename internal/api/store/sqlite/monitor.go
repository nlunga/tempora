package sqlite

import (
	"context"
	"time"

	"github.com/nlunga/tempora/internal/api/monitor"
)

// OperationalCounts returns volume figures for the admin console. It
// reads counts and sums only, never message content.
func (s *Store) OperationalCounts(ctx context.Context, now time.Time) (monitor.Counts, error) {
	var c monitor.Counts
	hourAgo := ms(now.Add(-time.Hour))
	err := s.db.R.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM temporary_addresses WHERE status = 'active' AND expires_at > ?),
			(SELECT COUNT(*) FROM temporary_addresses WHERE created_at > ?),
			(SELECT COUNT(*) FROM email_messages),
			(SELECT COUNT(*) FROM email_messages WHERE received_at > ?),
			(SELECT COALESCE(SUM(size_bytes), 0) FROM email_messages),
			(SELECT COUNT(*) FROM email_attachments),
			(SELECT COALESCE(SUM(size_bytes), 0) FROM email_attachments)`,
		ms(now), hourAgo, hourAgo).
		Scan(&c.ActiveMailboxes, &c.MailboxesLastHour, &c.Messages, &c.MessagesLastHour, &c.MessageBytes,
			&c.Attachments, &c.AttachmentBytes)
	return c, err
}
