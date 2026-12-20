# Changelog

Notable changes, newest first. There are no tagged releases yet: entries
follow the development phases merged into `develop`, with the merge
commit. **Upgrade steps** marks anything an existing installation must do.
What each phase verified is recorded in [CHECKLIST.md](CHECKLIST.md).

## Unreleased: single-use authenticator codes across restarts

### Fixed
- An admin authenticator (TOTP) code used in the 90 seconds before an API
  restart could be used once more after it: the record of used codes was
  kept in memory. It is now stored per account and consumed atomically,
  so each code works once, also after a restart and when sign-ins arrive
  in parallel (security review L-2 residual).

### Upgrade steps
- None. Core migration 00007 adds a column to `admin_users` and runs
  automatically at startup. Rolling back to an earlier release needs the
  pre-update backup restored (it refuses the newer schema).

## Unreleased: automated server setup

### Added
- `setup.sh`: checks that a Linux server meets the requirements, installs
  missing software (Docker from Docker's repository, git, make, curl, …),
  makes sure the project is in `/opt/tempora`, creates the operator user,
  prepares `.env` and the secrets, validates the production settings and
  starts the stack. See
  [INSTALLATION.md](docs/INSTALLATION.md#automated-server-setup).

### Upgrade steps
- None.

## Unreleased: Phase 13, final review

### Added
- [Production readiness report](docs/PRODUCTION_READINESS.md) and the
  [Phase 13 audit](docs/CODE_REVIEW.md) (six review passes).
- CI publishes ZAP findings as a check annotation when the scan fails.

### Fixed
- Admin accounts were not locked when wrong passwords arrived in
  parallel: the lock is now decided in the same update that counts the
  failure.
- Both services refuse to start on a database a newer release migrated
  (`database schema is newer than this release …`), instead of running on
  a schema they do not know after a rollback.
- Subtle text met WCAG AA contrast nowhere in the light theme (4.27–4.49:1);
  it is darker now, and axe reports no WCAG 2.1 A/AA violations at
  360–1920 px.
- On small phones the address no longer breaks mid-word; it wraps after
  the `@`.
- Documentation examples use documentation IP ranges, and the admin
  sign-in that the docs link to is an accepted informational ZAP finding.

### Upgrade steps
- None. Rolling back to a release before this one across a migration
  still needs the pre-update backup restored first.

## Unreleased: Phase 12, documentation

### Added
- Complete documentation set under [`docs/`](docs/README.md): installation,
  deployment (fresh VPS to monitored production), configuration, backup
  and restore, maintenance, troubleshooting, performance, user manual,
  admin manual with screenshots, FAQ, threat model, contributing guide.
- The documentation is served by the site itself at `/docs`, replacing
  the short help page: every document, with screenshots and diagrams,
  rendered at build time. Broken links, missing anchors or images, and
  diagrams without their pre-rendered SVG fail the build. The built
  frontend grows from 0.9 MB to 5.0 MB on disk (screenshots, diagrams,
  page chunks and their compressed copies); visitors download a page's
  files only when they open it, and the main bundle is unchanged.
- Twelve Mermaid architecture diagrams in [`docs/diagrams/`](docs/diagrams/README.md),
  each checked by rendering it.
- Real screenshots captured with Playwright (`sh tests/e2e/docs/capture.sh`).
- `deploy/scripts/backup.sh` and `restore.sh`: full backups (database
  snapshot, attachments, secrets, `.env`) and restores, tested end to end.
- Mailbox key rotation wired into Docker Compose: `TEMPORA_MAILBOX_KEY_VERSION`,
  `TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION` and the `mailbox_previous_key`
  secret. An empty secret file means "no previous key".

### Fixed
- A fresh install from `.env.example` did not start: its
  `TEMPORA_MX_HOSTNAME=localhost` became the expected MX target, which the
  API rejects (`invalid domain name "localhost"`). The example now uses
  `mx.tempora.example.com`, and CI starts from `.env.example` so the
  example is exercised on every run. Found by following INSTALLATION.md in
  a fresh clone.
- The inbox list overflowed its card on phones: long snippets widened the
  list, pushing the sort button and *Clear inbox* out of view. Found in the
  documentation screenshots; an end-to-end check now covers it.
- Documentation: the claim that lost queue data is retried by Postfix
  (it is not: Postfix deletes mail once the mailer accepts it); TOTP replay
  described inconsistently; orphaned table rows in ENVIRONMENT_VARIABLES.md.

### Changed
- `docs/EMAIL_PIPELINE.md` → `docs/EMAIL_INFRASTRUCTURE.md`,
  `docs/DOMAINS.md` → `docs/DOMAIN_MANAGEMENT.md`; the threat model moved
  from SECURITY.md into THREAT_MODEL.md.

### Upgrade steps
- Run `make secrets` once before `make up`. It creates the empty
  `secrets/mailbox_previous_key`; without it Compose stops with
  `bind source path does not exist: …/mailbox_previous_key`.

## Phase 11: optimisation and database readiness (`4c4e18c`, 2026-12-20)
- Indexes for the admin overview (core migration 00006) and the queue
  claim (queue migration 00003), measured before and after.
- Deployment profiles set from measured peaks; Caddy `GOMEMLIMIT`; web
  memory raised after an OOM kill at overload; compose defaults equal 2gb.
- Configurable Postfix process limit (`TEMPORA_SMTP_PROCESS_LIMIT`).
- Lazy-loaded docs and legal pages; brotli and gzip assets built ahead.
- PostgreSQL readiness check against PostgreSQL 16 and 17 (not supported:
  there is no PostgreSQL store).
- Benchmarks per profile with evidence ([BENCHMARKS.md](docs/BENCHMARKS.md)).
- Follow-up fixes to two end-to-end tests (`2900ccd`, `24a2322`) and
  Playwright failure annotations in CI (`9c4b10b`).

## Phase 10: testing (`3a107cb`, 2026-12-19)
- Playwright end-to-end suite on an isolated stack with real SMTP; load
  tests (k6, `smtpload`); queue crash-recovery tests.
- Fixed: the mailer waited up to 5 minutes for leases of a crashed
  process; Postfix retry timers delayed recovery; 25 documented settings
  were not passed by compose.
- CI image and end-to-end job moved to Ubuntu 24.04 (`756daad`).

## Phase 9: security and privacy (`04d3f4f`, 2026-12-19)
- Threat model and security review (0 critical, 0 high; 2 medium fixed).
- IPv6 /48 rate-limit tiers; single-use TOTP codes; bounded mailer
  protocol readers; runnable attachments flagged.
- Opportunistic SMTP STARTTLS when a certificate is mounted.
- Dependabot, Caddy rebuilt with patched dependencies, blocking Trivy
  scans, OWASP ZAP baseline in CI.

## Phase 8: administration and monitoring (`7a2c4f2`, 2026-12-18)
- Admin accounts (CLI only), argon2id, lockout, optional TOTP MFA, roles,
  network allowlist; admin console at `/admin`.
- Runtime mailbox settings and generation switch; monitoring snapshot,
  17 alert rules with webhook; Prometheus metrics; scheduled backups.
- **Upgrade steps:** run `make secrets` once to create `secrets/admin_key`.

## Phase 7: email preview isolation (`9c0f5a2`, 2026-12-18)
- HTML email sanitised and served from a separate origin with single-use
  tickets, a sandboxing CSP and a sandboxed iframe; remote images opt-in.

## Phase 6: frontend (`ae3067c`, 2026-12-18)
- React app: generator, inbox, viewer, live updates (SSE with polling
  fallback), themes, legal pages, documentation page.

## Phase 5: real email infrastructure (`6e068de`, 2026-12-18)
- Postfix with live recipient validation, per-domain size policy, LMTP
  hand-off to a durable queue, bounded MIME parsing, idempotent ingest,
  attachment storage and downloads.

## Phase 4: multiple domain management (`896219b`, 2026-12-18)
- Domain administration, DNS health checks, health-aware selection with
  three strategies, audit log, admin CLI.

## Phase 3: database and mailbox foundation (`810c82e`, 2026-12-18)
- Core schema, capability-token mailbox access with HMAC storage,
  per-mailbox cookies, retention worker, public REST API with OpenAPI spec.

## Phase 2: foundation (`a226446`, 2026-12-18)
- Go module, platform packages, API and mailer skeletons, internal
  contract, SQLite setup, frontend scaffold, Docker images, Compose,
  hardening, CI.
