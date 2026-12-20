package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/nlunga/tempora/internal/api/audit"
)

// GetSettings returns the stored JSON values for the given keys (missing
// keys are absent from the map).
func (s *Store) GetSettings(ctx context.Context, keys []string) (map[string]string, error) {
	out := map[string]string{}
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	rows, err := s.db.R.QueryContext(ctx,
		`SELECT key, value FROM system_settings WHERE key IN (`+placeholders(len(keys))+`)`, args...) //nolint:gosec // G202: placeholders only
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// PutSettings upserts JSON values in one transaction.
func (s *Store) PutSettings(ctx context.Context, values map[string]string, actor string, at time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for k, v := range values {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO system_settings (key, value, updated_at, updated_by) VALUES (?, ?, ?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value,
					updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
				k, v, ms(at), actor); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteSettings removes stored values.
func (s *Store) DeleteSettings(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	_, err := s.db.W.ExecContext(ctx,
		`DELETE FROM system_settings WHERE key IN (`+placeholders(len(keys))+`)`, args...) //nolint:gosec // G202: placeholders only
	return err
}

// InsertAuditEvent stores one administrative audit event.
func (s *Store) InsertAuditEvent(ctx context.Context, e audit.Event, detailsJSON string) error {
	_, err := s.db.W.ExecContext(ctx, `
		INSERT INTO administrative_audit_events (id, actor, action, target, details, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, e.ID, e.Actor, e.Action, e.Target, detailsJSON, ms(e.CreatedAt))
	return err
}

// ListAuditEvents returns recent audit events, newest first.
func (s *Store) ListAuditEvents(ctx context.Context, q audit.Query) ([]audit.Event, error) {
	// Empty filters are disabled by the "? = ''" guards; the statement is fixed.
	rows, err := s.db.R.QueryContext(ctx, `
		SELECT id, actor, action, target, details, created_at FROM administrative_audit_events
		WHERE (?1 = '' OR (created_at, id) < (SELECT created_at, id FROM administrative_audit_events WHERE id = ?1))
		  AND (?2 = '' OR actor = ?2)
		  AND (?3 = '' OR substr(action, 1, length(?3)) = ?3)
		ORDER BY created_at DESC, id DESC LIMIT ?4`, q.Before, q.Actor, q.ActionPrefix, q.Limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []audit.Event
	for rows.Next() {
		var e audit.Event
		var details string
		var at int64
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Target, &details, &at); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(details), &e.Details); err != nil {
			return nil, err
		}
		e.CreatedAt = fromMs(at)
		out = append(out, e)
	}
	return out, rows.Err()
}
