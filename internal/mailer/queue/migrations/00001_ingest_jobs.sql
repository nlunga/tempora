-- Durable ingestion queue owned by tempora-mailer. A row is committed
-- (after the raw message is fsynced to the spool) BEFORE the mailer
-- answers 250 to Postfix, so accepted mail is never lost.
--
-- state: queued -> processing -> delivered | retry -> ... | failed
-- ingest_key: idempotency key = hash(postfix queue id, recipient, sha256)

-- +goose Up
CREATE TABLE ingest_jobs (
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

CREATE INDEX ingest_jobs_due ON ingest_jobs (state, next_attempt_at);
CREATE INDEX ingest_jobs_updated ON ingest_jobs (updated_at);

-- +goose Down
DROP TABLE ingest_jobs;
