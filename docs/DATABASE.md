# Database

Tempora uses two SQLite databases with separate owners:

| Database | Owner | File (Docker) | Purpose |
|---|---|---|---|
| Core | `tempora-api` (sole reader/writer) | `api_data:/data/tempora.db` | Domains, mailboxes, credentials, messages, settings |
| Queue | `tempora-mailer` | `mailer_data:/data/mailer.db` | Durable ingestion jobs |

## Engine configuration

Set in `internal/platform/sqlitedb`:

- `journal_mode=WAL` (readers never block the writer), `synchronous=NORMAL`.
- `foreign_keys=ON` on every connection; `busy_timeout=5000`.
- **One writer connection** with `BEGIN IMMEDIATE`, so writes are
  serialised in-process rather than contending for the file lock.
- A separate read pool with `query_only=1`.
- All tables are `STRICT` (column types enforced).
- Migrations are embedded SQL applied by goose at startup; `tempora-api
  migrate` applies them without starting the server. `/api/v1/ready` fails if
  migrations are pending.

## Concurrency

- Each database has one writing process: the core API and the mailer each
  serialise their own writes on one connection, so they never contend for a
  file lock with each other. The only other writer is the `tempora-api` CLI
  run inside the API container (operator commands), which waits up to
  `busy_timeout` (5 s) for the lock.
- Readers use WAL snapshots and never wait for the writer. Reader and writer
  pool waits are reported on the admin overview (`database.writer`,
  `database.readers`); the Phase 11 benchmarks record them under load
  ([BENCHMARKS.md](BENCHMARKS.md)).
- Write transactions are short: message ingestion is one transaction per
  message; retention works in batches of 200; backups use `VACUUM INTO` on
  their own connection and do not hold the write lock.
- WAL checkpoints use SQLite's default automatic checkpoint (1,000 pages).

## Conventions (PostgreSQL readiness)

| Concern | SQLite today | PostgreSQL mapping |
|---|---|---|
| Identifiers | `TEXT`, random 128-bit, Crockford base32 (26 chars). Never sequential. | `TEXT` (or `CHAR(26)`) |
| Timestamps | `INTEGER` Unix epoch **milliseconds**, UTC | `BIGINT` (PostgreSQL `INTEGER` is 32-bit and overflows), or `timestamptz` with conversion |
| Booleans | `INTEGER` with `CHECK (x IN (0,1))` | `BOOLEAN` |
| Binary | `BLOB` | `BYTEA` |
| Uniqueness errors | message match `UNIQUE constraint failed` | SQLSTATE `23505` |
| Case-insensitive search | `LIKE` (ASCII case-insensitive) | `ILIKE` |

All SQL lives in `internal/api/store/sqlite`; SQLite-specific spots are
marked `PG:` in comments. Business packages (`domain`, `mailbox`, `message`,
`retention`) depend only on interfaces. The verified state of PostgreSQL
compatibility and the migration procedure are in
[POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md).

## Core tables

### `email_domains`
Receiving domains.

| Column | Type | Constraints |
|---|---|---|
| `id` | TEXT | PK |
| `name` | TEXT | NOT NULL, UNIQUE, lowercase, 3–253 chars |
| `status` | TEXT | `active` \| `disabled` |
| `user_selectable` | INTEGER (bool) | visitors may choose it |
| `accepts_mail` | INTEGER (bool) | `0` rejects all mail for the domain (emergency stop) |
| `health_check_enabled` | INTEGER (bool) | automatic DNS checks run for it |
| `weight` | INTEGER | 0–10000; share under `weighted_random`; `0` = out of automatic assignment |
| `health_status` | TEXT | `unknown` \| `healthy` \| `degraded` \| `failing` |
| `health_detail`, `health_checked_at` | TEXT, INTEGER | admin-only detail |
| `max_message_bytes` | INTEGER NULL | per-domain size override |
| `last_assigned_at`, `last_received_at` | INTEGER NULL | rotation and monitoring |
| `created_at`, `updated_at` | INTEGER | |

- **Indexes:** UNIQUE(`name`).
- **Eligibility for new mailboxes:** `status = 'active' AND accepts_mail = 1 AND health_status <> 'failing'`.
- **Usage tracking:** `last_assigned_at` is set when a mailbox is created on it,
  `last_received_at` when a message is stored for it.
- **Retention:** permanent. Deletion is `RESTRICT`ed while addresses reference it.

### `temporary_addresses`
One row per mailbox. After a mailbox ends, the row stays as a **tombstone**
(content purged) so the address is never reissued and late mail can be
rejected as expired.

| Column | Type | Constraints |
|---|---|---|
| `id` | TEXT | PK (public, non-secret mailbox ID) |
| `local_part` | TEXT | lowercase, 1–64 chars |
| `domain_id` | TEXT | FK → `email_domains` (RESTRICT) |
| `address` | TEXT | NOT NULL, UNIQUE |
| `status` | TEXT | `active` \| `expired` \| `deleted` |
| `created_at`, `expires_at` | INTEGER | `expires_at > created_at` |
| `extension_count` | INTEGER | ≥ 0 |
| `ended_at` | INTEGER NULL | set exactly when status ≠ `active` (CHECK) |

- **Indexes:** UNIQUE(`address`); (`created_at`) for the overview's recent counts
  (migration 00006); (`status`, `expires_at`) for the expiry sweep;
  partial (`ended_at`) WHERE NOT NULL for the tombstone purge; (`domain_id`).
- **Retention:** active until `expires_at` (default 2h, extendable to 24h max).
  Tombstones are kept for `TEMPORA_MAILBOX_TOMBSTONE_RETENTION` (default 30
  days), then deleted.
- **Deletion:** cascades to credentials and messages.

### `mailbox_credentials`
The keyed hash of each mailbox's access token.

| Column | Type | Constraints |
|---|---|---|
| `address_id` | TEXT | PK, FK → `temporary_addresses` ON DELETE CASCADE |
| `token_hash` | BLOB | exactly 32 bytes: HMAC-SHA256(key[version], id ‖ 0x00 ‖ token) |
| `key_version` | INTEGER | > 0; supports key rotation |
| `created_at` | INTEGER | |
| `revoked_at` | INTEGER NULL | set when the mailbox ends |

- **Retention:** same as its address row.
- The plaintext token is never stored. Verification uses constant-time comparison.

### `email_messages`

| Column | Type | Constraints |
|---|---|---|
| `id` | TEXT | PK, time-ordered random ID |
| `address_id` | TEXT | FK → `temporary_addresses` ON DELETE CASCADE |
| `ingest_key` | TEXT | idempotency key from the email engine |
| `from_address`, `from_name`, `to_address`, `subject`, `snippet` | TEXT | |
| `text_body`, `html_body` | TEXT NULL | `html_body` is served only by the isolated preview origin |
| `message_id_header` | TEXT NULL | |
| `sent_at` | INTEGER NULL | from the Date header |
| `received_at` | INTEGER | |
| `size_bytes` | INTEGER | ≥ 0 |
| `has_attachments`, `is_read` | INTEGER (bool) | `has_attachments` counts non-inline and omitted attachments |
| `omitted_attachments` | INTEGER | ≥ 0; attachments not stored because of size/count limits |

- **Indexes:** UNIQUE(`address_id`, `ingest_key`) makes redelivery idempotent;
  (`address_id`, `received_at` DESC, `id` DESC) for keyset pagination;
  (`received_at`, `size_bytes`) for the admin overview and alert checks
  (migration 00006: summing stored sizes no longer reads every message row).
- **Insert rule:** a message is only inserted while its mailbox is active and
  unexpired. This is checked inside the INSERT itself, so it is race-free.
- **Retention:** deleted when the mailbox expires or is deleted, or by the user.

### `email_attachments`

| Column | Type | Constraints |
|---|---|---|
| `id` | TEXT | PK |
| `message_id` | TEXT | FK → `email_messages` ON DELETE CASCADE |
| `filename` | TEXT | sanitised display name |
| `content_type` | TEXT | |
| `size_bytes` | INTEGER | ≥ 0 |
| `storage_key` | TEXT | UNIQUE; generated file name (never user-supplied) |
| `sha256` | TEXT | |
| `content_id` | TEXT NULL | for inline `cid:` images |
| `is_inline` | INTEGER (bool) | |
| `position` | INTEGER | ≥ 0; order within the original message |
| `created_at` | INTEGER | |

- **Indexes:** (`message_id`), UNIQUE(`storage_key`).
- **Retention:** tied to its message. Files on disk whose rows are gone are
  removed by the orphan sweep (every 15 minutes, files older than 10 minutes,
  run by the retention worker).
- **Files:** `TEMPORA_API_ATTACHMENT_DIR/<key[0:2]>/<key>`, written to a
  temporary file, fsynced and renamed before the row is committed.

### `domain_health_events`
One row per health **status change** (not per check).

| Column | Type | Constraints |
|---|---|---|
| `id` | TEXT | PK |
| `domain_id` | TEXT | FK → `email_domains` ON DELETE CASCADE |
| `status` | TEXT | `unknown` \| `healthy` \| `degraded` \| `failing` |
| `detail` | TEXT | administrator-facing summary |
| `created_at` | INTEGER | |

- **Indexes:** (`domain_id`, `created_at` DESC), (`created_at`).
- **Retention:** `TEMPORA_DOMAIN_HEALTH_HISTORY` (default 90 days), purged by the health worker.

### `system_settings`
JSON values for settings an administrator can change at runtime (`value`
must be valid JSON). They override environment defaults and are read on
every use, so changes apply without a restart.

| Key | Value |
|---|---|
| `domains.user_selection` | boolean |
| `domains.strategy` | `"least_recently_used"` \| `"weighted_random"` \| `"preferred"` |
| `domains.preferred` | domain name or `""` |
| `mailbox.lifetime_seconds`, `mailbox.max_lifetime_seconds`, `mailbox.max_extensions`, `mailbox.max_per_client` | integers (Phase 8); a stored value outside the allowed bounds is ignored in favour of the default |
| `generation.enabled` | boolean (Phase 8) |
| `ops.backup.last` | operational state, not a setting: the last backup attempt (time, file, size, duration, error) |

### `administrative_audit_events`
Privileged configuration changes.

| Column | Type | Constraints |
|---|---|---|
| `id` | TEXT | PK, time-ordered |
| `actor` | TEXT | who made the change |
| `action` | TEXT | e.g. `domain.disable`, `settings.domains.update` |
| `target` | TEXT | e.g. the domain name |
| `details` | TEXT | JSON of changed values (`json_valid` CHECK); never secrets or message content |
| `created_at` | INTEGER | |

- **Indexes:** (`created_at` DESC).
- **Retention:** kept permanently for now; a configurable retention arrives with the admin interface (Phase 8).

### `admin_users` (migrations 00005, 00007)

Administrator accounts, created only with the CLI.

| Column | Notes |
|---|---|
| `id` | 26-char time-ordered ID |
| `username` | Unique, stored lower-case, 3–64 characters |
| `role` | `admin` or `viewer` |
| `password_hash` | argon2id PHC string; never logged or returned |
| `totp_secret` | MFA secret encrypted with AES-256-GCM under a key derived from `TEMPORA_ADMIN_KEY` (the user ID is bound as associated data); `NULL` without MFA |
| `totp_last_step` | Last accepted TOTP time step (migration 00007); a sign-in needs a later step, set by one conditional `UPDATE`, so each code works once, across restarts and parallel sign-ins. Reset to `NULL` when the secret changes |
| `failed_attempts`, `locked_until` | Lockout state (5 failures → 15 minutes) |
| `last_login_at`, `created_at`, `updated_at` | epoch ms |

### `admin_sessions` (migration 00005)

Server-side admin sessions. `id` is the SHA-256 of the token in the
admin's cookie; the token itself is never stored. `last_seen_at` (updated at
most once a minute) and `expires_at` enforce the idle and absolute
timeouts. Rows cascade when the account is deleted. Expired rows are
rejected on use and purged whenever an administrator signs in.

## Backups

The API writes consistent snapshots of this database with `VACUUM INTO`
on a dedicated connection, on a schedule and on demand. Files, full
backups with attachments and secrets, and restores are in
[BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md).

## Migrations

Each database has its own numbered, embedded SQL migrations, applied with
[goose](https://github.com/pressly/goose):

| Database | Directory | Current version |
|---|---|---|
| Core (`tempora-api`) | `internal/api/store/sqlite/migrations/` | 7 |
| Queue (`tempora-mailer`) | `internal/mailer/queue/migrations/` | 3 |

**Applying.** Both services apply pending migrations at startup, before
serving, so an update needs no separate step. To apply them without
starting the server (for example to check a restored backup):

```sh
docker compose exec api tempora-api migrate
# {"level":"INFO","msg":"database ready","schema_version":6}
```

**Checking.** `/api/v1/ready` fails while core migrations are pending, and
the console's *Database and storage* panel shows the schema version
(`schema v6`). goose records applied versions in `goose_db_version` in each
database.

**Writing one.** Add the next number in the directory (`00007_name.sql`)
with `-- +goose Up` and `-- +goose Down` sections:

- Follow the portability conventions above (TEXT IDs, INTEGER timestamps,
  STRICT tables, no SQLite-only features), so the PostgreSQL check keeps
  passing (`sh tests/postgres/check.sh`).
- Write a working `Down`. `TestMigrationsRoundTrip` applies every
  migration, rolls all back and applies them again, for both databases.
- Keep a migration compatible with the previous release where you can
  (add columns and indexes; avoid renames and drops in the same release
  that stops using them), because rolling back the code does not roll
  back the schema.
- Document new tables and columns in this file.

**Rolling back.** Down migrations exist for tests and development; there
is no command to run them in production. Since Phase 13 both services
refuse to start on a database a newer release has migrated, with
`database schema is newer than this release (database at version 7, this release knows up to 6)`, so rolling back across a
migration means restoring the backup taken before the update
([MAINTENANCE.md](MAINTENANCE.md#rolling-back)). Releases before Phase 13
do not check and start silently on the newer schema.

**Moving to PostgreSQL** is planned, not supported:
[POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md) and
[diagrams/postgresql-migration.md](diagrams/postgresql-migration.md).

## Queue database (`tempora-mailer`)

### `ingest_jobs`

One row per (message, recipient).

| Column | Notes |
|---|---|
| `id` | PK |
| `queue_key` | UNIQUE: `sha256:recipient`, so a Postfix redelivery adds nothing |
| `recipient`, `spool_path`, `size_bytes`, `sha256` | spooled raw message (shared by its recipients) |
| `state` | `queued` \| `processing` \| `retry` \| `delivered` \| `dropped` \| `failed` |
| `attempts`, `next_attempt_at`, `locked_until`, `last_error` | lease and retry bookkeeping |
| `message_id` | stored message ID once delivered |
| `received_at`, `created_at`, `updated_at` | |

- **Indexes:** (`state`, `next_attempt_at`, `id`) so a claim reads the next due
  job without sorting the backlog (queue migration 00003), (`updated_at`),
  (`spool_path`).
- **Retention:** delivered and dropped jobs after `TEMPORA_MAILER_JOB_RETENTION`
  (24 h), failed jobs after `TEMPORA_MAILER_FAILED_RETENTION` (72 h). A spool
  file is removed once no unfinished or failed job references it.

## Retention worker

`internal/api/retention` runs every `TEMPORA_RETENTION_INTERVAL` (default 1m):

1. **Expire.** Active mailboxes past `expires_at` become `expired`; their
   messages are deleted and credentials revoked. This runs in batches of 200,
   re-checked inside each transaction, and is idempotent.
2. **Purge.** Tombstones older than the tombstone retention are deleted,
   cascading to credentials.

Access control does not depend on the worker: authorization compares
`expires_at` with the current time on every request.

## Integrity checks

Tests assert that the CHECK/FK constraints reject invalid states, and that
`PRAGMA integrity_check` and `PRAGMA foreign_key_check` are clean
(`internal/api/store/sqlite/store_test.go`).
