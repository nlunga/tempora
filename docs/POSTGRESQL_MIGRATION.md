# PostgreSQL migration readiness

Tempora runs on SQLite. This document records what has been verified
about a future move of the **core database** to PostgreSQL, what has not,
and the procedure for doing it.

## Status

**Tempora does not support PostgreSQL today.** There is no PostgreSQL
store implementation, and the application has never run against
PostgreSQL. What *has* been tested, with `sh tests/postgres/check.sh`
against PostgreSQL 17.11 and 16.15 (2026-12-19), is:

| Check | Result |
|---|---|
| All 6 core and 2 queue migrations, up, after 4 mechanical translation rules | Applied without errors on both versions |
| All down migrations, in reverse | Applied; no tables left |
| Every SQL statement in the core store (57) and the queue (13), prepared against the translated schema | All prepared (syntax, column names and types resolve) |
| Data round trip on the core schema (inserts, upsert, keyset paging, search, `RETURNING`, cascades, constraint violations) | Passed, with the `LIKE` difference below confirmed |

`PREPARE` proves that PostgreSQL parses each statement and resolves it
against the schema; it does not prove the statement returns the same
rows. The round trip covers the queries whose semantics matter most. A
PostgreSQL store still has to be written and pass the store test suite
(below) before PostgreSQL can be called supported.

**Should Tempora move?** Not on current evidence. On a 1-vCPU, 1 GB
profile, SQLite served ~360 inbox refreshes per second within the
500 ms p95 target, and stored mail at 160 messages per second (see
[BENCHMARKS.md](BENCHMARKS.md)), while writes are serialised in-process
with negligible lock waiting. PostgreSQL becomes worth its extra
service and memory when the core API has to run as more than one
process or on more than one host, or when the write rate approaches the
single-writer limit measured there.

## What makes the move contained

- **Persistence is behind interfaces.** Business packages (`domain`,
  `mailbox`, `message`, `retention`, `admin`, `settings`, `audit`,
  `monitor`) define the `Store` interfaces they need; only
  `internal/api/store/sqlite` implements them and contains SQL.
- **One place for engine behaviour.** Connection setup, pragmas,
  migrations, backups and size reporting live in
  `internal/platform/sqlitedb`.
- **Portable data types.** Identifiers are random 26-character text, never
  sequences; timestamps are integer Unix milliseconds in UTC; booleans are
  `0/1` integers with `CHECK`; JSON settings are text with a validity
  check. All have direct PostgreSQL equivalents.
- **Explicit transactions.** Every multi-statement operation runs in one
  function (`db.Tx`) with a clear boundary.
- **A migration system.** goose, with embedded SQL files and up/down
  sections; goose also supports PostgreSQL.
- **Idempotency in the schema.** Duplicate deliveries are prevented by
  `UNIQUE (address_id, ingest_key)`, not by application locking, so the
  guarantee carries over.

## Schema translation

The migrations are written for SQLite. These four rules produce a schema
that PostgreSQL 16+ accepts (`tests/postgres/pgcheck.py`):

| SQLite | PostgreSQL | Why |
|---|---|---|
| `) STRICT;` | `);` | STRICT tables are SQLite-only; PostgreSQL is always strictly typed |
| `INTEGER` | `BIGINT` | SQLite integers are 64-bit; PostgreSQL `INTEGER` is 32-bit and **millisecond timestamps overflow it** (verified: "integer out of range") |
| `BLOB` | `BYTEA` | Binary type name |
| `json_valid(x)` | `x IS JSON` | SQL:2023 predicate, PostgreSQL 16+ |

For the real migration, write PostgreSQL migrations as separate goose
files (`migrations/postgres/`) rather than translating at runtime, so
each engine's schema is reviewed as written. Optional improvements that
are not needed for correctness: `BOOLEAN` for flags, `JSONB` for
settings and audit details, `timestamptz` for timestamps (requires a
conversion in the store).

## Code that needs a PostgreSQL implementation

| Area | SQLite today | PostgreSQL |
|---|---|---|
| Driver and placeholders | `modernc.org/sqlite`, `?` | `pgx` (stdlib mode), `$1, $2…` |
| Unique violation detection | Error text `UNIQUE constraint failed` (`sqlite.go`, marked `PG:`) | SQLSTATE `23505` |
| Inbox search | `LIKE … ESCAPE '\'`, ASCII case-insensitive (`messages.go`, marked `PG:`) | `ILIKE … ESCAPE '\'` (verified) |
| Write serialisation | One writer connection with `BEGIN IMMEDIATE`; readers in a separate `query_only` pool | Normal pool; rely on row locks and constraints. The settings and domain updates are single statements or short transactions and need no change |
| Connection pragmas | WAL, `synchronous=NORMAL`, `foreign_keys`, `busy_timeout` | None needed (foreign keys always on); set `statement_timeout` |
| Backups | `VACUUM INTO` a file (`sqlitedb.Backup`), scheduled by `internal/api/backup` | `pg_dump --format=custom`, or managed snapshots; the admin "backup now" action needs a new implementation or removal |
| Database size on the admin page | Size of the file and WAL (`sqlitedb.SizeBytes`) | `pg_database_size(current_database())` |
| Statistics | `PRAGMA optimize` on close | autovacuum/autoanalyze (default) |
| Integrity checks | `PRAGMA integrity_check`, `foreign_key_check` in tests | Constraints are enforced; `amcheck` for index verification |
| Readiness (`/api/v1/ready`) | Ping + pending migrations | Same, through goose's PostgreSQL dialect |

The **mailer's queue database** should stay on SQLite. It is a local,
durable buffer owned by one process, and the queue claim relies on a
single process (`RecoverInterrupted` at startup). If the mailer ever ran
as several processes, the claim would need `FOR UPDATE SKIP LOCKED` and
startup recovery would have to go back to lease expiry only.

## Migration procedure

The plan assumes a single server with Docker Compose, as deployed today,
and a maintenance window of minutes (the database is small: mailboxes
live for hours, so it holds only current mail).

1. **Schema compatibility.** Add the PostgreSQL migrations and the
   PostgreSQL store; run the existing store tests
   (`internal/api/store/sqlite/store_test.go`, made engine-agnostic) and
   the end-to-end suite against PostgreSQL. Run `tests/postgres/check.sh`
   for the translated schema.
2. **Data export.** Stop the `api` and `mailer` containers (Postfix
   answers 4xx while the API is down, so senders retry; nothing is lost).
   Take a final SQLite backup with `make admin ARGS="backup create"`
   (or `VACUUM INTO`).
3. **Data transformation.** None for values: identifiers, integer
   timestamps, `0/1` flags, JSON text and binary hashes load unchanged
   into the translated types. If optional types (`BOOLEAN`, `JSONB`,
   `timestamptz`) were adopted, convert during import.
4. **Data import.** Load table by table in foreign-key order
   (`email_domains`, `system_settings`, `admin_users`,
   `temporary_addresses`, `mailbox_credentials`, `email_messages`,
   `email_attachments`, `domain_health_events`,
   `administrative_audit_events`, `admin_sessions`), for example with
   `sqlite3 -csv … | psql -c "\copy … FROM STDIN CSV"`, or with pgloader.
   Attachment files stay on disk; their `storage_key` values do not change.
5. **Integrity validation.** Compare row counts per table, the sum of
   `size_bytes` in messages and attachments, and the set of active
   mailbox IDs between the two databases. All constraints are checked on
   insert.
6. **Index creation.** Create the secondary indexes after the bulk load
   (they are in the migrations; for large data, load first and create
   them afterwards), then run `ANALYZE`.
7. **Application configuration.** A new setting selects the engine and
   connection string (for example `TEMPORA_DATABASE_URL`), supplied as a
   Docker secret, plus a `postgres` service in Compose with its own
   memory limit (measure it; plan for 256 MB or more), volume and backup.
8. **Cutover.** Start `api` with the PostgreSQL configuration; check
   `/api/v1/ready`, run `make smoke`, then start `mailer`. Mailbox
   credentials keep working: they are verified against stored hashes,
   independent of the engine.
9. **Rollback.** Until new mail has arrived, roll back by starting the
   previous release against the untouched SQLite file. After cutover,
   rolling back loses mail received since then (acceptable for disposable
   mail, but state it in the maintenance notice) unless it is exported
   back with the reverse of step 4.
10. **Backup and restoration.** Replace the SQLite backup schedule with
    `pg_dump` (custom format) on the same schedule and retention, test a
    restore into a scratch database, and update
    [ADMIN_MANUAL.md](ADMIN_MANUAL.md).
11. **Performance comparison.** Run `make load` against both engines with
    the same profile and compare the figures in
    [BENCHMARKS.md](BENCHMARKS.md) (inbox p95, SMTP-to-stored throughput,
    retention sweep time, memory including the PostgreSQL service).

## Reproducing the checks

```sh
sh tests/postgres/check.sh                                # PostgreSQL 17
PG_IMAGE=postgres:16-alpine sh tests/postgres/check.sh    # PostgreSQL 16
```

The script starts a throwaway container, applies the translated
migrations, prepares every extracted statement, runs
`tests/postgres/roundtrip.sql` and applies the down migrations. It needs
Docker and Python 3, and exits non-zero on any error.
