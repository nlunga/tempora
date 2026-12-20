package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/nlunga/tempora/internal/api/mailbox"
)

const mailboxColumns = `a.id, a.local_part, a.domain_id, d.name, a.address, a.status,
	a.created_at, a.expires_at, a.extension_count`

func scanMailbox(row interface{ Scan(...any) error }, extra ...any) (mailbox.Mailbox, error) {
	var m mailbox.Mailbox
	var created, expires int64
	dest := append([]any{&m.ID, &m.LocalPart, &m.DomainID, &m.Domain, &m.Address, &m.Status,
		&created, &expires, &m.ExtensionCount}, extra...)
	if err := row.Scan(dest...); err != nil {
		return m, err
	}
	m.CreatedAt, m.ExpiresAt = fromMs(created), fromMs(expires)
	return m, nil
}

// CreateMailbox inserts a mailbox and its credential atomically.
func (s *Store) CreateMailbox(ctx context.Context, m mailbox.Mailbox, c mailbox.Credential) error {
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO temporary_addresses (id, local_part, domain_id, address, status, created_at, expires_at)
			VALUES (?, ?, ?, ?, 'active', ?, ?)`,
			m.ID, m.LocalPart, m.DomainID, m.Address, ms(m.CreatedAt), ms(m.ExpiresAt)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO mailbox_credentials (address_id, token_hash, key_version, created_at)
			VALUES (?, ?, ?, ?)`, m.ID, c.TokenHash, c.KeyVersion, ms(m.CreatedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE email_domains SET last_assigned_at = ? WHERE id = ?`,
			ms(m.CreatedAt), m.DomainID)
		return err
	})
	if isUniqueViolation(err) {
		return mailbox.ErrAddressTaken
	}
	return err
}

// GetMailbox returns a mailbox in any status with its credential.
func (s *Store) GetMailbox(ctx context.Context, id string) (mailbox.Mailbox, mailbox.Credential, error) {
	var c mailbox.Credential
	var revoked sql.NullInt64
	row := s.db.R.QueryRowContext(ctx, `
		SELECT `+mailboxColumns+`, c.token_hash, c.key_version, c.revoked_at
		FROM temporary_addresses a
		JOIN email_domains d ON d.id = a.domain_id
		JOIN mailbox_credentials c ON c.address_id = a.id
		WHERE a.id = ?`, id)
	m, err := scanMailbox(row, &c.TokenHash, &c.KeyVersion, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return m, c, mailbox.ErrNotFound
	}
	c.Revoked = revoked.Valid
	return m, c, err
}

// ExtendMailbox conditionally updates the expiry. The WHERE clause makes
// the check-and-set atomic, so concurrent extensions cannot exceed the limit.
func (s *Store) ExtendMailbox(ctx context.Context, id string, newExpiry, now time.Time, maxExtensions int) (mailbox.Mailbox, error) {
	var out mailbox.Mailbox
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE temporary_addresses
			SET expires_at = ?, extension_count = extension_count + 1
			WHERE id = ? AND status = 'active' AND expires_at > ? AND expires_at < ?
			  AND extension_count < ?`,
			ms(newExpiry), id, ms(now), ms(newExpiry), maxExtensions)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return mailbox.ErrNotFound
		}
		out, err = scanMailbox(tx.QueryRowContext(ctx, `
			SELECT `+mailboxColumns+` FROM temporary_addresses a
			JOIN email_domains d ON d.id = a.domain_id WHERE a.id = ?`, id))
		return err
	})
	return out, err
}

// EndMailbox purges content and revokes access for an active mailbox.
func (s *Store) EndMailbox(ctx context.Context, id, status string, now time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE temporary_addresses SET status = ?, ended_at = ?
			WHERE id = ? AND status = 'active'`, status, ms(now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return mailbox.ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM email_messages WHERE address_id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE mailbox_credentials SET revoked_at = ? WHERE address_id = ?`, ms(now), id)
		return err
	})
}
