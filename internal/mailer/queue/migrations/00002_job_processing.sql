-- Job processing: a 'dropped' outcome for recipients that stopped
-- accepting mail before processing (not a failure), leases so jobs held
-- by a crashed worker are retried, and the stored message ID.
--
-- state: queued -> processing -> delivered | dropped
--                             -> retry -> processing ...
--                             -> failed (kept for operator recovery)
--
-- SQLite cannot alter a CHECK constraint, so the table is rebuilt.

-- +goose Up
CREATE TABLE ingest_jobs_new (
    id              TEXT    PRIMARY KEY,
    -- queue_key = sha256(raw message) || ':' || recipient. A redelivery of
    -- the same message by Postfix maps to the same rows.
    queue_key       TEXT    NOT NULL UNIQUE,
    recipient       TEXT    NOT NULL,
    spool_path      TEXT    NOT NULL,
    size_bytes      INTEGER NOT NULL CHECK (size_bytes >= 0),
    sha256          TEXT    NOT NULL CHECK (length(sha256) = 64),
    state           TEXT    NOT NULL DEFAULT 'queued'
                    CHECK (state IN ('queued', 'processing', 'retry', 'delivered', 'dropped', 'failed')),
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at INTEGER NOT NULL,
    locked_until    INTEGER,
    last_error      TEXT,
    message_id      TEXT,
    received_at     INTEGER NOT NULL,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
) STRICT;

INSERT INTO ingest_jobs_new (id, queue_key, recipient, spool_path, size_bytes, sha256, state, attempts,
    next_attempt_at, last_error, received_at, created_at, updated_at)
SELECT id, ingest_key, recipient, spool_path, size_bytes, sha256, state, attempts,
    next_attempt_at, last_error, created_at, created_at, updated_at
FROM ingest_jobs;

DROP TABLE ingest_jobs;
ALTER TABLE ingest_jobs_new RENAME TO ingest_jobs;

CREATE INDEX ingest_jobs_due ON ingest_jobs (state, next_attempt_at);
CREATE INDEX ingest_jobs_updated ON ingest_jobs (updated_at);
CREATE INDEX ingest_jobs_spool ON ingest_jobs (spool_path);

-- +goose Down
CREATE TABLE ingest_jobs_old (
    id              TEXT    PRIMARY KEY,
    ingest_key      TEXT    NOT NULL UNIQUE,
    recipient       TEXT    NOT NULL,
    spool_path      TEXT    NOT NULL,
    size_bytes      INTEGER NOT NULL CHECK (size_bytes >= 0),
    sha256          TEXT    NOT NULL,
    state           TEXT    NOT NULL DEFAULT 'queued'
                    CHECK (state IN ('queued', 'processing', 'retry', 'delivered', 'failed')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    last_error      TEXT,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
) STRICT;

INSERT INTO ingest_jobs_old (id, ingest_key, recipient, spool_path, size_bytes, sha256, state, attempts,
    next_attempt_at, last_error, created_at, updated_at)
SELECT id, queue_key, recipient, spool_path, size_bytes, sha256,
    CASE state WHEN 'dropped' THEN 'delivered' ELSE state END, attempts,
    next_attempt_at, last_error, created_at, updated_at
FROM ingest_jobs;

DROP TABLE ingest_jobs;
ALTER TABLE ingest_jobs_old RENAME TO ingest_jobs;

CREATE INDEX ingest_jobs_due ON ingest_jobs (state, next_attempt_at);
CREATE INDEX ingest_jobs_updated ON ingest_jobs (updated_at);
