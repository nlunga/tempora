// Package queue implements the mailer's durable, database-backed ingestion
// queue. The queue lives in the mailer's own SQLite database, independent
// of the core backend's database.
//
// Delivery guarantee: at-least-once from Postfix to the core API, made
// effectively exactly-once by idempotency keys. A job row is committed
// before the mailer acknowledges a message to Postfix, so accepted mail is
// never lost. Jobs are claimed with a lease, so work held by a crashed
// worker is retried, and duplicates are resolved by the API's ingest key.
package queue

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/nlunga/tempora/internal/platform/ids"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the embedded migrations for the mailer database.
func Migrations() fs.FS {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

// Job states.
const (
	StateQueued     = "queued"
	StateProcessing = "processing"
	StateRetry      = "retry"
	StateDelivered  = "delivered"
	StateDropped    = "dropped"
	StateFailed     = "failed"
)

// States lists every state, in lifecycle order.
var States = []string{StateQueued, StateProcessing, StateRetry, StateDelivered, StateDropped, StateFailed}

// ErrNotFound is returned for unknown jobs.
var ErrNotFound = errors.New("job not found")

// Job is one message to deliver to one recipient.
type Job struct {
	ID          string
	Recipient   string
	SpoolPath   string
	SizeBytes   int64
	SHA256      string
	State       string
	Attempts    int
	NextAttempt time.Time
	LastError   string
	MessageID   string
	ReceivedAt  time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Queue is the job store.
type Queue struct {
	db *sqlitedb.DB
}

// New returns a queue over an opened, migrated database.
func New(db *sqlitedb.DB) *Queue { return &Queue{db: db} }

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMs(v int64) time.Time { return time.UnixMilli(v).UTC() }

// Message is a spooled message accepted for one or more recipients.
type Message struct {
	SpoolPath  string
	SizeBytes  int64
	SHA256     string
	Recipients []string
	ReceivedAt time.Time
}

// Enqueue records one job per recipient in a single transaction and
// returns how many were new. Recipients already queued for the same message
// content (a redelivery by Postfix) are skipped.
func (q *Queue) Enqueue(ctx context.Context, m Message) (int, error) {
	tx, err := q.db.W.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	added := 0
	now := ms(m.ReceivedAt)
	for _, rcpt := range m.Recipients {
		res, err := tx.ExecContext(ctx, `
			INSERT INTO ingest_jobs (id, queue_key, recipient, spool_path, size_bytes, sha256, state,
				next_attempt_at, received_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 'queued', ?, ?, ?, ?)
			ON CONFLICT (queue_key) DO NOTHING`,
			ids.NewTimeOrdered(m.ReceivedAt), m.SHA256+":"+rcpt, rcpt, m.SpoolPath, m.SizeBytes, m.SHA256,
			now, now, now, now)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		added += int(n)
	}
	return added, tx.Commit()
}

const jobColumns = `id, recipient, spool_path, size_bytes, sha256, state, attempts, next_attempt_at,
	COALESCE(last_error, ''), COALESCE(message_id, ''), received_at, created_at, updated_at`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var next, received, created, updated int64
	err := row.Scan(&j.ID, &j.Recipient, &j.SpoolPath, &j.SizeBytes, &j.SHA256, &j.State, &j.Attempts,
		&next, &j.LastError, &j.MessageID, &received, &created, &updated)
	j.NextAttempt, j.ReceivedAt, j.CreatedAt, j.UpdatedAt = fromMs(next), fromMs(received), fromMs(created), fromMs(updated)
	return j, err
}

// Claim takes the next due job, marking it processing until now+lease.
// It returns ErrNotFound when nothing is due.
func (q *Queue) Claim(ctx context.Context, now time.Time, lease time.Duration) (Job, error) {
	row := q.db.W.QueryRowContext(ctx, `
		UPDATE ingest_jobs SET state = 'processing', attempts = attempts + 1, locked_until = ?, updated_at = ?
		WHERE id = (
			SELECT id FROM ingest_jobs
			WHERE state IN ('queued', 'retry') AND next_attempt_at <= ?
			ORDER BY next_attempt_at, id LIMIT 1)
		RETURNING `+jobColumns, ms(now.Add(lease)), ms(now), ms(now))
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

// finish moves a processing job to a final or retry state.
func (q *Queue) finish(ctx context.Context, id, state, lastErr, messageID string, next, now time.Time) error {
	res, err := q.db.W.ExecContext(ctx, `
		UPDATE ingest_jobs SET state = ?, last_error = NULLIF(?, ''), message_id = NULLIF(?, ''),
			next_attempt_at = ?, locked_until = NULL, updated_at = ?
		WHERE id = ? AND state = 'processing'`,
		state, lastErr, messageID, ms(next), ms(now), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("%w: %s is not processing", ErrNotFound, id)
	}
	return nil
}

// Delivered records success.
func (q *Queue) Delivered(ctx context.Context, id, messageID string, now time.Time) error {
	return q.finish(ctx, id, StateDelivered, "", messageID, now, now)
}

// Dropped records that the recipient could no longer receive mail.
func (q *Queue) Dropped(ctx context.Context, id, reason string, now time.Time) error {
	return q.finish(ctx, id, StateDropped, reason, "", now, now)
}

// Retry schedules another attempt.
func (q *Queue) Retry(ctx context.Context, id, reason string, next, now time.Time) error {
	return q.finish(ctx, id, StateRetry, reason, "", next, now)
}

// Failed records a permanent failure; the job and its spool file are kept
// for operator recovery.
func (q *Queue) Failed(ctx context.Context, id, reason string, now time.Time) error {
	return q.finish(ctx, id, StateFailed, reason, "", now, now)
}

// RecoverExpired returns jobs whose worker lease expired (a worker stuck
// or lost mid-processing) to the retry state.
func (q *Queue) RecoverExpired(ctx context.Context, now time.Time) (int, error) {
	return q.recover(ctx, now, true)
}

// RecoverInterrupted returns every job marked as processing to the retry
// state, due immediately, whatever its lease. Only one mailer process uses
// a queue database, so at startup any such job belongs to a previous
// process that crashed or was killed; waiting for its lease to expire
// would delay that mail by up to the lease length.
func (q *Queue) RecoverInterrupted(ctx context.Context, now time.Time) (int, error) {
	return q.recover(ctx, now, false)
}

func (q *Queue) recover(ctx context.Context, now time.Time, expiredOnly bool) (int, error) {
	query := `UPDATE ingest_jobs SET state = 'retry', locked_until = NULL, next_attempt_at = ?, updated_at = ?,
			last_error = 'processing interrupted'
		WHERE state = 'processing'`
	args := []any{ms(now), ms(now)}
	if expiredOnly {
		query += ` AND locked_until < ?`
		args = append(args, ms(now))
	}
	res, err := q.db.W.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// Requeue moves failed (or retrying) jobs back to queued for an immediate
// attempt. With no IDs it requeues every failed job.
func (q *Queue) Requeue(ctx context.Context, now time.Time, jobIDs ...string) (int, error) {
	var res sql.Result
	var err error
	if len(jobIDs) == 0 {
		res, err = q.db.W.ExecContext(ctx, `
			UPDATE ingest_jobs SET state = 'queued', attempts = 0, next_attempt_at = ?, updated_at = ?
			WHERE state = 'failed'`, ms(now), ms(now))
	} else {
		total := 0
		for _, id := range jobIDs {
			r, err := q.db.W.ExecContext(ctx, `
				UPDATE ingest_jobs SET state = 'queued', attempts = 0, next_attempt_at = ?, updated_at = ?
				WHERE id = ? AND state IN ('failed', 'retry')`, ms(now), ms(now), id)
			if err != nil {
				return total, err
			}
			n, _ := r.RowsAffected()
			if n == 0 {
				return total, fmt.Errorf("%w: %s (only failed or retrying jobs can be requeued)", ErrNotFound, id)
			}
			total++
		}
		return total, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// SpoolInUse reports whether any job still needs the spool file: anything
// not yet delivered or dropped, including failed jobs awaiting recovery.
func (q *Queue) SpoolInUse(ctx context.Context, spoolPath string) (bool, error) {
	var n int
	err := q.db.W.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM ingest_jobs WHERE spool_path = ? AND state NOT IN ('delivered', 'dropped')`,
		spoolPath).Scan(&n)
	return n > 0, err
}

// SpoolReferenced reports whether any job row refers to the spool file.
func (q *Queue) SpoolReferenced(ctx context.Context, spoolPath string) (bool, error) {
	var n int
	err := q.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingest_jobs WHERE spool_path = ?`, spoolPath).Scan(&n)
	return n > 0, err
}

// Pending is the number of jobs not yet finished (queued, processing,
// retry). LMTP refuses new mail with a temporary error above a limit.
func (q *Queue) Pending(ctx context.Context) (int, error) {
	var n int
	err := q.db.R.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ingest_jobs WHERE state IN ('queued', 'processing', 'retry')`).Scan(&n)
	return n, err
}

// Stats counts jobs per state and reports the oldest unfinished job.
type Stats struct {
	Counts        map[string]int
	OldestPending *time.Time
}

// Stats returns queue statistics.
func (q *Queue) Stats(ctx context.Context) (Stats, error) {
	st := Stats{Counts: map[string]int{}}
	for _, s := range States {
		st.Counts[s] = 0
	}
	rows, err := q.db.R.QueryContext(ctx, `SELECT state, COUNT(*) FROM ingest_jobs GROUP BY state`)
	if err != nil {
		return st, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return st, err
		}
		st.Counts[s] = n
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	var oldest sql.NullInt64
	if err := q.db.R.QueryRowContext(ctx,
		`SELECT MIN(received_at) FROM ingest_jobs WHERE state IN ('queued', 'processing', 'retry')`).Scan(&oldest); err != nil {
		return st, err
	}
	if oldest.Valid {
		t := fromMs(oldest.Int64)
		st.OldestPending = &t
	}
	return st, nil
}

// List returns jobs, newest first, optionally filtered by state.
func (q *Queue) List(ctx context.Context, state string, limit int) ([]Job, error) {
	query := `SELECT ` + jobColumns + ` FROM ingest_jobs`
	args := []any{}
	if state != "" {
		query += ` WHERE state = ?`
		args = append(args, state)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := q.db.R.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// Get returns one job.
func (q *Queue) Get(ctx context.Context, id string) (Job, error) {
	j, err := scanJob(q.db.R.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM ingest_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

// PurgeFinished deletes delivered and dropped jobs last updated before
// doneBefore, and failed jobs last updated before failedBefore. It returns
// the spool paths of deleted jobs so the caller can remove files no longer
// referenced.
func (q *Queue) PurgeFinished(ctx context.Context, doneBefore, failedBefore time.Time) ([]string, error) {
	rows, err := q.db.W.QueryContext(ctx, `
		DELETE FROM ingest_jobs
		WHERE (state IN ('delivered', 'dropped') AND updated_at < ?) OR (state = 'failed' AND updated_at < ?)
		RETURNING spool_path`, ms(doneBefore), ms(failedBefore))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return paths, rows.Err()
}
