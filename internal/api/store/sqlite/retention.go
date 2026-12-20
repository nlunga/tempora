package sqlite

import (
	"context"
	"database/sql"
	"time"
)

// ExpireMailboxes ends up to `limit` active mailboxes whose expiry has
// passed: content is purged and credentials revoked, leaving a tombstone.
// Work is batched to keep each write transaction short.
func (s *Store) ExpireMailboxes(ctx context.Context, now time.Time, limit int) (int, error) {
	due, err := s.dueMailboxes(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	if len(due) == 0 {
		return 0, nil
	}
	n := 0
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		for _, id := range due {
			// Re-checked inside the transaction: a mailbox extended or
			// deleted since the read above is skipped (idempotent).
			res, err := tx.ExecContext(ctx, `
				UPDATE temporary_addresses SET status = 'expired', ended_at = ?
				WHERE id = ? AND status = 'active' AND expires_at <= ?`, ms(now), id, ms(now))
			if err != nil {
				return err
			}
			if c, _ := res.RowsAffected(); c != 1 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM email_messages WHERE address_id = ?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE mailbox_credentials SET revoked_at = ? WHERE address_id = ?`, ms(now), id); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

func (s *Store) dueMailboxes(ctx context.Context, now time.Time, limit int) ([]string, error) {
	rows, err := s.db.R.QueryContext(ctx, `
		SELECT id FROM temporary_addresses
		WHERE status = 'active' AND expires_at <= ?
		ORDER BY expires_at LIMIT ?`, ms(now), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var due []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		due = append(due, id)
	}
	return due, rows.Err()
}

// PurgeTombstones permanently deletes up to `limit` ended mailboxes whose
// end time is before `before` (cascading to credentials).
func (s *Store) PurgeTombstones(ctx context.Context, before time.Time, limit int) (int, error) {
	res, err := s.db.W.ExecContext(ctx, `
		DELETE FROM temporary_addresses WHERE id IN (
			SELECT id FROM temporary_addresses
			WHERE ended_at IS NOT NULL AND ended_at < ?
			ORDER BY ended_at LIMIT ?)`, ms(before), limit)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
