package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/platform/ids"
)

const domainColumns = `id, name, status, user_selectable, accepts_mail, health_check_enabled, weight,
	health_status, COALESCE(health_detail, ''), health_checked_at, max_message_bytes,
	last_assigned_at, last_received_at, created_at, updated_at`

func scanDomain(row interface{ Scan(...any) error }) (domain.Domain, error) {
	var d domain.Domain
	var selectable, accepts, checkEnabled int
	var checked, assigned, received, maxBytes sql.NullInt64
	var created, updated int64
	err := row.Scan(&d.ID, &d.Name, &d.Status, &selectable, &accepts, &checkEnabled, &d.Weight,
		&d.HealthStatus, &d.HealthDetail, &checked, &maxBytes, &assigned, &received, &created, &updated)
	if err != nil {
		return d, err
	}
	d.UserSelectable, d.AcceptsMail, d.HealthCheckEnabled = selectable == 1, accepts == 1, checkEnabled == 1
	d.HealthCheckedAt = nullMs(checked)
	d.LastAssignedAt = nullMs(assigned)
	d.LastReceivedAt = nullMs(received)
	if maxBytes.Valid {
		v := maxBytes.Int64
		d.MaxMessageBytes = &v
	}
	d.CreatedAt, d.UpdatedAt = fromMs(created), fromMs(updated)
	return d, nil
}

// ListDomains returns all domains ordered by name.
func (s *Store) ListDomains(ctx context.Context) ([]domain.Domain, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+domainColumns+` FROM email_domains ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Domain
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetDomainByName returns one domain or domain.ErrNotFound.
func (s *Store) GetDomainByName(ctx context.Context, name string) (domain.Domain, error) {
	d, err := scanDomain(s.db.R.QueryRowContext(ctx, `SELECT `+domainColumns+` FROM email_domains WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return d, domain.ErrNotFound
	}
	return d, err
}

func maxBytesArg(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

const insertDomain = `INSERT INTO email_domains (id, name, status, user_selectable, accepts_mail,
	health_check_enabled, weight, health_status, max_message_bytes, created_at, updated_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

func domainArgs(d domain.Domain) []any {
	return []any{d.ID, d.Name, d.Status, boolInt(d.UserSelectable), boolInt(d.AcceptsMail),
		boolInt(d.HealthCheckEnabled), d.Weight, d.HealthStatus, maxBytesArg(d.MaxMessageBytes),
		ms(d.CreatedAt), ms(d.UpdatedAt)}
}

// EnsureDomain inserts d unless a domain with the same name exists.
func (s *Store) EnsureDomain(ctx context.Context, d domain.Domain) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, insertDomain+` ON CONFLICT (name) DO NOTHING`, domainArgs(d)...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// CreateDomain inserts d, or returns domain.ErrExists.
func (s *Store) CreateDomain(ctx context.Context, d domain.Domain) error {
	_, err := s.db.W.ExecContext(ctx, insertDomain, domainArgs(d)...)
	if isUniqueViolation(err) {
		return domain.ErrExists
	}
	return err
}

// UpdateDomain saves configuration fields (not health or usage timestamps).
func (s *Store) UpdateDomain(ctx context.Context, d domain.Domain) error {
	res, err := s.db.W.ExecContext(ctx, `
		UPDATE email_domains SET status = ?, user_selectable = ?, accepts_mail = ?,
			health_check_enabled = ?, weight = ?, max_message_bytes = ?, updated_at = ?
		WHERE id = ?`,
		d.Status, boolInt(d.UserSelectable), boolInt(d.AcceptsMail), boolInt(d.HealthCheckEnabled),
		d.Weight, maxBytesArg(d.MaxMessageBytes), ms(d.UpdatedAt), d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteDomain removes a domain that no address (active or tombstone)
// references.
func (s *Store) DeleteDomain(ctx context.Context, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM temporary_addresses WHERE domain_id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return domain.ErrInUse
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM email_domains WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return domain.ErrNotFound
		}
		return nil
	})
}

// RecordHealth saves a check result; a history event is added only when the
// status changes.
func (s *Store) RecordHealth(ctx context.Context, id, status, detail string, at time.Time) (bool, error) {
	changed := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var prev string
		if err := tx.QueryRowContext(ctx, `SELECT health_status FROM email_domains WHERE id = ?`, id).Scan(&prev); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.ErrNotFound
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE email_domains SET health_status = ?, health_detail = ?, health_checked_at = ? WHERE id = ?`,
			status, detail, ms(at), id); err != nil {
			return err
		}
		if prev == status {
			return nil
		}
		changed = true
		_, err := tx.ExecContext(ctx, `
			INSERT INTO domain_health_events (id, domain_id, status, detail, created_at) VALUES (?, ?, ?, ?, ?)`,
			ids.NewTimeOrdered(at), id, status, detail, ms(at))
		return err
	})
	return changed, err
}

// DomainHealthEvents returns a domain's recent status changes, newest first.
func (s *Store) DomainHealthEvents(ctx context.Context, id string, limit int) ([]domain.HealthEvent, error) {
	rows, err := s.db.R.QueryContext(ctx, `
		SELECT status, detail, created_at FROM domain_health_events
		WHERE domain_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.HealthEvent
	for rows.Next() {
		var e domain.HealthEvent
		var at int64
		if err := rows.Scan(&e.Status, &e.Detail, &at); err != nil {
			return nil, err
		}
		e.CreatedAt = fromMs(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PurgeHealthEvents deletes history older than before.
func (s *Store) PurgeHealthEvents(ctx context.Context, before time.Time) (int, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM domain_health_events WHERE created_at < ?`, ms(before))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ActiveAddressCounts maps domain ID to its number of active mailboxes.
func (s *Store) ActiveAddressCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.R.QueryContext(ctx, `
		SELECT domain_id, COUNT(*) FROM temporary_addresses WHERE status = 'active' GROUP BY domain_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
