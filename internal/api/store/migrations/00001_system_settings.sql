-- System-wide configurable settings (retention, limits, generation
-- controls). Values are JSON documents validated by the application.
-- Portable to PostgreSQL: TEXT -> TEXT, INTEGER epoch-ms -> BIGINT.

-- +goose Up
CREATE TABLE system_settings (
    key        TEXT    PRIMARY KEY CHECK (length(key) BETWEEN 1 AND 128),
    value      TEXT    NOT NULL CHECK (json_valid(value)),
    updated_at INTEGER NOT NULL,
    updated_by TEXT
) STRICT;

-- +goose Down
DROP TABLE system_settings;
