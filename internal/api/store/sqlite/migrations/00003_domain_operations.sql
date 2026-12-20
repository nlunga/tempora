-- Domain operations: receiving switch, per-domain health-check toggle,
-- health history and the administrative audit log.

-- +goose Up
-- accepts_mail = 0 rejects all mail for the domain (emergency stop);
-- status = 'disabled' only stops new addresses being created on it.
ALTER TABLE email_domains ADD COLUMN accepts_mail INTEGER NOT NULL DEFAULT 1 CHECK (accepts_mail IN (0, 1));
-- health_check_enabled = 0 for domains whose DNS is managed out of band
-- (e.g. local test domains); their health is left as set by an operator.
ALTER TABLE email_domains ADD COLUMN health_check_enabled INTEGER NOT NULL DEFAULT 1 CHECK (health_check_enabled IN (0, 1));

-- One row per health status change (not per check), for availability
-- history. Purged after the configured retention.
CREATE TABLE domain_health_events (
    id         TEXT    PRIMARY KEY,
    domain_id  TEXT    NOT NULL REFERENCES email_domains (id) ON DELETE CASCADE,
    status     TEXT    NOT NULL CHECK (status IN ('unknown', 'healthy', 'degraded', 'failing')),
    detail     TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;

CREATE INDEX domain_health_events_domain ON domain_health_events (domain_id, created_at DESC);
CREATE INDEX domain_health_events_created ON domain_health_events (created_at);

-- Privileged configuration changes. details is JSON and never contains
-- secrets or message content.
CREATE TABLE administrative_audit_events (
    id         TEXT    PRIMARY KEY,
    actor      TEXT    NOT NULL,
    action     TEXT    NOT NULL,
    target     TEXT    NOT NULL DEFAULT '',
    details    TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(details)),
    created_at INTEGER NOT NULL
) STRICT;

CREATE INDEX administrative_audit_events_created ON administrative_audit_events (created_at DESC);

-- +goose Down
DROP TABLE administrative_audit_events;
DROP TABLE domain_health_events;
ALTER TABLE email_domains DROP COLUMN health_check_enabled;
ALTER TABLE email_domains DROP COLUMN accepts_mail;
