package sqlite

import (
	"context"
	"database/sql"

	"github.com/nlunga/tempora/internal/api/domain"
)

const domainColumns = `id, name, status, user_selectable, weight, health_status,
	COALESCE(health_detail, ''), health_checked_at, max_message_bytes,
	last_assigned_at, last_received_at, created_at, updated_at`

func scanDomain(row interface{ Scan(...any) error }) (domain.Domain, error) {
	var d domain.Domain
	var selectable int
	var checked, assigned, received sql.NullInt64
	var maxBytes sql.NullInt64
	var created, updated int64
	err := row.Scan(&d.ID, &d.Name, &d.Status, &selectable, &d.Weight, &d.HealthStatus,
		&d.HealthDetail, &checked, &maxBytes, &assigned, &received, &created, &updated)
	if err != nil {
		return d, err
	}
	d.UserSelectable = selectable == 1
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

// EnsureDomain inserts d unless a domain with the same name exists.
func (s *Store) EnsureDomain(ctx context.Context, d domain.Domain) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, `
		INSERT INTO email_domains (id, name, status, user_selectable, weight, health_status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (name) DO NOTHING`,
		d.ID, d.Name, d.Status, boolInt(d.UserSelectable), d.Weight, d.HealthStatus, ms(d.CreatedAt), ms(d.UpdatedAt))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
