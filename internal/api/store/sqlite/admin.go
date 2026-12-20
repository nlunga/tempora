package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"
)

const adminUserCols = `id, username, role, password_hash, totp_secret, failed_attempts, locked_until, last_login_at, created_at`

func scanAdminUser(row interface{ Scan(...any) error }) (admin.StoredUser, error) {
	var u admin.StoredUser
	var locked, last sql.NullInt64
	var created int64
	if err := row.Scan(&u.ID, &u.Username, &u.Role, &u.PasswordHash, &u.TOTPSecret, &u.FailedAttempts, &locked, &last, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return u, admin.ErrNotFound
		}
		return u, err
	}
	u.LockedUntil, u.LastLoginAt, u.CreatedAt = nullMs(locked), nullMs(last), fromMs(created)
	u.MFAEnabled = len(u.TOTPSecret) > 0
	return u, nil
}

// CreateAdminUser inserts an administrator account.
func (s *Store) CreateAdminUser(ctx context.Context, u admin.StoredUser) error {
	_, err := s.db.W.ExecContext(ctx, `
		INSERT INTO admin_users (id, username, role, password_hash, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`, u.ID, u.Username, u.Role, u.PasswordHash, ms(u.CreatedAt), ms(u.CreatedAt))
	if isUniqueViolation(err) {
		return admin.ErrExists
	}
	return err
}

// AdminUserByName loads an account by (normalized) username.
func (s *Store) AdminUserByName(ctx context.Context, username string) (admin.StoredUser, error) {
	return scanAdminUser(s.db.R.QueryRowContext(ctx, `SELECT `+adminUserCols+` FROM admin_users WHERE username = ?`, username))
}

// AdminUserByID loads an account by ID.
func (s *Store) AdminUserByID(ctx context.Context, id string) (admin.StoredUser, error) {
	return scanAdminUser(s.db.R.QueryRowContext(ctx, `SELECT `+adminUserCols+` FROM admin_users WHERE id = ?`, id))
}

// ListAdminUsers returns all accounts (without secrets), by username.
func (s *Store) ListAdminUsers(ctx context.Context) ([]admin.User, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+adminUserCols+` FROM admin_users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []admin.User
	for rows.Next() {
		u, err := scanAdminUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u.User)
	}
	return out, rows.Err()
}

func (s *Store) updateAdmin(ctx context.Context, query string, args ...any) error {
	res, err := s.db.W.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return admin.ErrNotFound
	}
	return nil
}

// UpdateAdminPassword replaces the password hash.
func (s *Store) UpdateAdminPassword(ctx context.Context, id, hash string, at time.Time) error {
	return s.updateAdmin(ctx, `UPDATE admin_users SET password_hash = ?, failed_attempts = 0, locked_until = NULL, updated_at = ? WHERE id = ?`,
		hash, ms(at), id)
}

// UpdateAdminTOTP sets (or, with nil, clears) the sealed TOTP secret.
func (s *Store) UpdateAdminTOTP(ctx context.Context, id string, sealed []byte, at time.Time) error {
	var v any
	if len(sealed) > 0 {
		v = sealed
	}
	return s.updateAdmin(ctx, `UPDATE admin_users SET totp_secret = ?, totp_last_step = NULL, updated_at = ? WHERE id = ?`, v, ms(at), id)
}

// ConsumeAdminTOTPStep stores step as the last accepted TOTP time step if
// it is later than the stored one. The condition and the write are one
// statement, so parallel sign-ins with the same code cannot both succeed.
func (s *Store) ConsumeAdminTOTPStep(ctx context.Context, id string, step uint64) (bool, error) {
	if step > math.MaxInt64 {
		return false, nil
	}
	res, err := s.db.W.ExecContext(ctx, `
		UPDATE admin_users SET totp_last_step = ?
		WHERE id = ? AND (totp_last_step IS NULL OR totp_last_step < ?)`, int64(step), id, int64(step))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 1 {
		return true, nil
	}
	// No row changed: an older or replayed step, or no such account.
	var exists int
	if err := s.db.W.QueryRowContext(ctx, `SELECT 1 FROM admin_users WHERE id = ?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return false, admin.ErrNotFound
	} else if err != nil {
		return false, err
	}
	return false, nil
}

// UpdateAdminRole changes the role.
func (s *Store) UpdateAdminRole(ctx context.Context, id, role string, at time.Time) error {
	return s.updateAdmin(ctx, `UPDATE admin_users SET role = ?, updated_at = ? WHERE id = ?`, role, ms(at), id)
}

// RecordAdminLoginFailure increments the failure count, locks the
// account once it reaches maxFailures, and returns the new count.
func (s *Store) RecordAdminLoginFailure(ctx context.Context, id string, maxFailures int, lockUntil, at time.Time) (int, error) {
	var n int
	// SET expressions see the row's old values, so the lock decision and
	// the increment happen together.
	err := s.db.W.QueryRowContext(ctx, `
		UPDATE admin_users SET failed_attempts = failed_attempts + 1,
			locked_until = CASE WHEN failed_attempts + 1 >= ? THEN ? ELSE locked_until END, updated_at = ?
		WHERE id = ? RETURNING failed_attempts`, maxFailures, ms(lockUntil), ms(at), id).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, admin.ErrNotFound
	}
	return n, err
}

// RecordAdminLoginSuccess resets failures and lockout and stamps the login.
func (s *Store) RecordAdminLoginSuccess(ctx context.Context, id string, at time.Time) error {
	return s.updateAdmin(ctx, `UPDATE admin_users SET failed_attempts = 0, locked_until = NULL, last_login_at = ?, updated_at = ? WHERE id = ?`,
		ms(at), ms(at), id)
}

// DeleteAdminUser removes an account (its sessions cascade).
func (s *Store) DeleteAdminUser(ctx context.Context, id string) error {
	return s.updateAdmin(ctx, `DELETE FROM admin_users WHERE id = ?`, id)
}

// CreateAdminSession stores a session.
func (s *Store) CreateAdminSession(ctx context.Context, se admin.Session) error {
	_, err := s.db.W.ExecContext(ctx, `
		INSERT INTO admin_sessions (id, user_id, created_at, last_seen_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		se.ID, se.UserID, ms(se.CreatedAt), ms(se.LastSeen), ms(se.ExpiresAt))
	return err
}

// AdminSession loads a session by ID (the token hash).
func (s *Store) AdminSession(ctx context.Context, id string) (admin.Session, error) {
	var se admin.Session
	var created, seen, exp int64
	err := s.db.R.QueryRowContext(ctx, `
		SELECT id, user_id, created_at, last_seen_at, expires_at FROM admin_sessions WHERE id = ?`, id).
		Scan(&se.ID, &se.UserID, &created, &seen, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return se, admin.ErrNotFound
	}
	se.CreatedAt, se.LastSeen, se.ExpiresAt = fromMs(created), fromMs(seen), fromMs(exp)
	return se, err
}

// TouchAdminSession records activity and the new expiry.
func (s *Store) TouchAdminSession(ctx context.Context, id string, lastSeen, expires time.Time) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE admin_sessions SET last_seen_at = ?, expires_at = ? WHERE id = ?`,
		ms(lastSeen), ms(expires), id)
	return err
}

// DeleteAdminSession removes one session.
func (s *Store) DeleteAdminSession(ctx context.Context, id string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM admin_sessions WHERE id = ?`, id)
	return err
}

// DeleteAdminSessionsForUser removes all of a user's sessions.
func (s *Store) DeleteAdminSessionsForUser(ctx context.Context, userID string) (int, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM admin_sessions WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// DeleteExpiredAdminSessions purges expired sessions.
func (s *Store) DeleteExpiredAdminSessions(ctx context.Context, now time.Time) (int, error) {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at <= ?`, ms(now))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
