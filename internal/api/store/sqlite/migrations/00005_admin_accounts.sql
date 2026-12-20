-- Administrator accounts and sessions for the admin interface.
-- Accounts are created with the tempora-api CLI; there is no sign-up.

-- +goose Up
CREATE TABLE admin_users (
    id              TEXT    PRIMARY KEY,
    -- Stored lower-case; unique case-insensitively by construction.
    username        TEXT    NOT NULL UNIQUE CHECK (username = lower(username) AND length(username) BETWEEN 3 AND 64),
    role            TEXT    NOT NULL CHECK (role IN ('admin', 'viewer')),
    -- argon2id PHC string; never logged or returned by the API.
    password_hash   TEXT    NOT NULL,
    -- TOTP secret sealed with AES-256-GCM under TEMPORA_ADMIN_KEY; NULL
    -- when MFA is not enabled.
    totp_secret     BLOB,
    failed_attempts INTEGER NOT NULL DEFAULT 0 CHECK (failed_attempts >= 0),
    locked_until    INTEGER,
    last_login_at   INTEGER,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
) STRICT;

-- Server-side sessions. id is the SHA-256 of the session token held in the
-- admin's HttpOnly cookie; the token itself is never stored.
CREATE TABLE admin_sessions (
    id           TEXT    PRIMARY KEY,
    user_id      TEXT    NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
    created_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL
) STRICT;

CREATE INDEX admin_sessions_user ON admin_sessions (user_id);
CREATE INDEX admin_sessions_expires ON admin_sessions (expires_at);

-- +goose Down
DROP TABLE admin_sessions;
DROP TABLE admin_users;
