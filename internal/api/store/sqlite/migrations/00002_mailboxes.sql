-- Core mailbox schema: receiving domains, temporary addresses, mailbox
-- credentials, messages and attachment metadata.
--
-- Portability (PostgreSQL readiness): TEXT ids (random, never sequential),
-- INTEGER epoch-milliseconds timestamps (-> BIGINT), 0/1 INTEGER booleans
-- (-> BOOLEAN via the dialect layer), BLOB (-> BYTEA). Partial indexes and
-- RETURNING are supported by both engines.

-- +goose Up
CREATE TABLE email_domains (
    id                TEXT    PRIMARY KEY,
    name              TEXT    NOT NULL UNIQUE
                      CHECK (name = lower(name) AND length(name) BETWEEN 3 AND 253),
    status            TEXT    NOT NULL DEFAULT 'active'
                      CHECK (status IN ('active', 'disabled')),
    user_selectable   INTEGER NOT NULL DEFAULT 1 CHECK (user_selectable IN (0, 1)),
    weight            INTEGER NOT NULL DEFAULT 100 CHECK (weight BETWEEN 0 AND 10000),
    health_status     TEXT    NOT NULL DEFAULT 'unknown'
                      CHECK (health_status IN ('unknown', 'healthy', 'degraded', 'failing')),
    health_detail     TEXT,
    health_checked_at INTEGER,
    max_message_bytes INTEGER CHECK (max_message_bytes IS NULL OR max_message_bytes > 0),
    last_assigned_at  INTEGER,
    last_received_at  INTEGER,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
) STRICT;

-- A row outlives its mailbox as a tombstone (status expired/deleted, content
-- purged) for the configured retention so an address is never reissued and
-- late mail can be rejected as "expired". Tombstones are then purged.
CREATE TABLE temporary_addresses (
    id              TEXT    PRIMARY KEY,
    local_part      TEXT    NOT NULL CHECK (local_part = lower(local_part) AND length(local_part) BETWEEN 1 AND 64),
    domain_id       TEXT    NOT NULL REFERENCES email_domains (id) ON DELETE RESTRICT,
    address         TEXT    NOT NULL UNIQUE,
    status          TEXT    NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active', 'expired', 'deleted')),
    created_at      INTEGER NOT NULL,
    expires_at      INTEGER NOT NULL,
    extension_count INTEGER NOT NULL DEFAULT 0 CHECK (extension_count >= 0),
    ended_at        INTEGER,
    CHECK (expires_at > created_at),
    CHECK ((status = 'active') = (ended_at IS NULL))
) STRICT;

CREATE INDEX temporary_addresses_status_expiry ON temporary_addresses (status, expires_at);
CREATE INDEX temporary_addresses_ended ON temporary_addresses (ended_at) WHERE ended_at IS NOT NULL;
CREATE INDEX temporary_addresses_domain ON temporary_addresses (domain_id);

-- Keyed hash of the mailbox access token: HMAC-SHA256(key[key_version],
-- mailbox id || token). The plaintext token is never stored.
CREATE TABLE mailbox_credentials (
    address_id  TEXT    PRIMARY KEY REFERENCES temporary_addresses (id) ON DELETE CASCADE,
    token_hash  BLOB    NOT NULL CHECK (length(token_hash) = 32),
    key_version INTEGER NOT NULL CHECK (key_version > 0),
    created_at  INTEGER NOT NULL,
    revoked_at  INTEGER
) STRICT;

CREATE TABLE email_messages (
    id                TEXT    PRIMARY KEY,
    address_id        TEXT    NOT NULL REFERENCES temporary_addresses (id) ON DELETE CASCADE,
    ingest_key        TEXT    NOT NULL,
    from_address      TEXT    NOT NULL DEFAULT '',
    from_name         TEXT    NOT NULL DEFAULT '',
    to_address        TEXT    NOT NULL,
    subject           TEXT    NOT NULL DEFAULT '',
    snippet           TEXT    NOT NULL DEFAULT '',
    text_body         TEXT,
    html_body         TEXT,
    message_id_header TEXT,
    sent_at           INTEGER,
    received_at       INTEGER NOT NULL,
    size_bytes        INTEGER NOT NULL CHECK (size_bytes >= 0),
    has_attachments   INTEGER NOT NULL DEFAULT 0 CHECK (has_attachments IN (0, 1)),
    is_read           INTEGER NOT NULL DEFAULT 0 CHECK (is_read IN (0, 1)),
    -- Idempotency: a redelivered message maps to the same row.
    UNIQUE (address_id, ingest_key)
) STRICT;

CREATE INDEX email_messages_inbox ON email_messages (address_id, received_at DESC, id DESC);

CREATE TABLE email_attachments (
    id           TEXT    PRIMARY KEY,
    message_id   TEXT    NOT NULL REFERENCES email_messages (id) ON DELETE CASCADE,
    filename     TEXT    NOT NULL,
    content_type TEXT    NOT NULL,
    size_bytes   INTEGER NOT NULL CHECK (size_bytes >= 0),
    storage_key  TEXT    NOT NULL UNIQUE,
    sha256       TEXT    NOT NULL,
    content_id   TEXT,
    is_inline    INTEGER NOT NULL DEFAULT 0 CHECK (is_inline IN (0, 1)),
    created_at   INTEGER NOT NULL
) STRICT;

CREATE INDEX email_attachments_message ON email_attachments (message_id);

-- +goose Down
DROP TABLE email_attachments;
DROP TABLE email_messages;
DROP TABLE mailbox_credentials;
DROP TABLE temporary_addresses;
DROP TABLE email_domains;
