# Production readiness report

Phase 13, 20 December 2026. Branch `develop` after the Phase 13 merge.

## Verdict

**Tempora is ready for a first production deployment on a single VPS,
once the infrastructure steps below are done.** Every acceptance
criterion in the project brief is implemented and verified on this
machine with real SMTP delivery, real browsers and real containers. What
has **not** been verified is anything that needs infrastructure this
project does not have: a public server, public DNS and MX records, a
publicly trusted certificate, reverse DNS, and measurements on Linux VPS
hardware. Those steps are listed under
[Outstanding infrastructure](#outstanding-infrastructure) with the exact
requirements.

The reviews behind this report were done by the same AI agent that built
the project ([CODE_REVIEW.md](CODE_REVIEW.md),
[SECURITY_REVIEW.md](SECURITY_REVIEW.md)). They are not an independent
security audit, and no claim is made that the product is free of
vulnerabilities.

## Acceptance criteria

PART 26 of the brief. "Verified" means working behaviour was exercised,
not only that code exists.

| Area | Status | Evidence |
|---|---|---|
| Branding | Original Tempora identity (name, logo, palette, copy) | [Screenshots](screenshots/) |
| UI | Polished and responsive; no overflow at 360–1920 px; WCAG 2.1 AA (axe) clean | [design-accessibility.txt](test-evidence/phase-13/design-accessibility.txt) |
| Architecture | Three components (web, core API, mail engine); boundaries enforced by `depguard` in CI | [ARCHITECTURE.md](ARCHITECTURE.md) |
| Email generation | CSPRNG 60-bit local parts, uniqueness enforced by the database, chi-squared uniformity test | Go tests (`internal/platform/ids`, `internal/api/mailbox`) |
| SMTP | Real inbound SMTP through Postfix; every e2e mail test sends over SMTP | e2e `mail.spec.ts`, smoke test |
| Domains | Multiple receiving domains (configuration and admin console) | e2e multi-domain tests, [DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md) |
| Domain rotation | Health-aware, configurable strategies; disabled or failing domains never selected | Go tests (`internal/api/domain`), [TEST_REPORT.md](TEST_REPORT.md) |
| Inbox | Actual messages, live updates (SSE), search, sort, pagination | e2e `mail.spec.ts` |
| Viewer | Plain text by default; HTML sanitised and rendered only on the preview origin | e2e, [EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md) |
| Preview origin | Separate origin, sandboxed iframe, single-use tickets, no cookies; verified over HTTPS | [https-production-mode.txt](test-evidence/phase-13/https-production-mode.txt) |
| Attachments | Server-generated storage keys, size limits, forced download, safe content types | Go and e2e tests |
| Credentials | 256-bit tokens in `__Host-` HttpOnly SameSite=Strict cookies, HMAC-bound, constant-time; indistinguishable 404s | Go security tests, [https-production-mode.txt](test-evidence/phase-13/https-production-mode.txt) |
| Expiration | Enforced at request time and by the retention worker | e2e `expiry.spec.ts`, Go tests |
| Cleanup | Content purge, tombstones, orphan-file sweep, batched and idempotent | Go tests (`internal/api/retention`) |
| API | Versioned REST API, OpenAPI 3 spec (23 paths), tested | [API_REFERENCE.md](API_REFERENCE.md), `api/openapi.yaml` |
| Database | STRICT tables, constraints, indexes; 6 core and 3 queue migrations; startup refuses newer schemas | [DATABASE.md](DATABASE.md) |
| PostgreSQL readiness | Strategy documented; migrations and all 70 statements checked on PostgreSQL 16 and 17. **PostgreSQL is not supported** (no PostgreSQL store) | [POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md) |
| Security | Phase 9 review, Phase 13 review; CI runs gosec, govulncheck, npm audit, gitleaks, Trivy, ZAP | [SECURITY_REVIEW.md](SECURITY_REVIEW.md), [CODE_REVIEW.md](CODE_REVIEW.md) |
| Testing | Automated tests executed (below) | [TEST_REPORT.md](TEST_REPORT.md), [TESTING.md](TESTING.md) |
| Load | Actual results per profile, with the exact environment | [BENCHMARKS.md](BENCHMARKS.md) |
| Performance | Measured memory and CPU per service and profile | [BENCHMARKS.md](BENCHMARKS.md) |
| Docker | Hardened images (non-root, read-only, capabilities dropped); production mode (HTTPS, secure cookies, TLS preview) verified | [https-production-mode.txt](test-evidence/phase-13/https-production-mode.txt) |
| Deployment | Clean install from a fresh clone tested; production procedure documented, host steps marked untested | [clean-install.txt](test-evidence/phase-12/clean-install.txt), [DEPLOYMENT.md](DEPLOYMENT.md) |
| Backups | Full backup and restore tested end to end, including a new-server restore | [backup-restore.txt](test-evidence/phase-13/backup-restore.txt) |
| Monitoring | SMTP, API, database, storage, queue and abuse figures in the admin console and Prometheus metrics | [MONITORING.md](MONITORING.md) |
| Alerts | Configurable thresholds; webhook delivery verified (firing and resolved) | [alerts-webhook.txt](test-evidence/phase-13/alerts-webhook.txt) |
| Documentation | Complete set, served at `/docs`; links checked by the build | [README.md](README.md) |
| Screenshots | Real Playwright captures of the running application | [screenshots/](screenshots/) |
| Code review | Six review passes completed | [CODE_REVIEW.md](CODE_REVIEW.md) |
| Git | Logical commits, one merge per phase into `develop` | `git log --first-parent develop` |

## Deliverables

PART 27 of the brief.

| # | Deliverable | Where |
|---|---|---|
| 1 | Frontend source | `web/` |
| 2 | Core backend | `cmd/tempora-api`, `internal/api` |
| 3 | Independent email engine | `cmd/tempora-mailer`, `internal/mailer` |
| 4 | Real SMTP integration | `deploy/postfix` (Postfix with socketmap, policy and LMTP to the mailer) |
| 5 | Multiple-domain management | `internal/api/domain`, `internal/api/domainhealth`, admin console |
| 6 | Database schema | [DATABASE.md](DATABASE.md) |
| 7 | Database migrations | `internal/api/store/sqlite/migrations`, `internal/mailer/queue/migrations` |
| 8 | PostgreSQL migration strategy | [POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md), `tests/postgres` |
| 9 | REST API | `internal/api/httpapi` |
| 10 | OpenAPI specification | `api/openapi.yaml` |
| 11 | Docker configuration | `Dockerfile`, `deploy/postfix/Dockerfile`, `docker-compose.yml`, `deploy/profiles/` |
| 12 | Reverse proxy configuration | `deploy/caddy/Caddyfile` |
| 13 | Environment example | `.env.example` |
| 14 | Automated tests | Go `*_test.go`, `web/src/**/*.test.ts(x)`, `web/build/*.test.ts`, `tests/e2e` |
| 15 | CI configuration | `.github/workflows/ci.yml`, `.github/dependabot.yml` |
| 16 | Security scanning configuration | `.golangci.yml` (gosec, depguard), `.trivyignore.yaml`, `deploy/zap/baseline-rules.tsv`, gitleaks and govulncheck steps in CI |
| 17 | Load testing scripts | `tests/load` (k6, `smtpload`, `ssehold`, `run.sh`) |
| 18 | Deployment scripts | `Makefile`, `deploy/scripts/generate-secrets.sh`, `deploy/scripts/smoke.sh` |
| 19 | Backup scripts | `deploy/scripts/backup.sh`, built-in scheduled snapshots |
| 20 | Restore scripts | `deploy/scripts/restore.sh` |
| 21 | Monitoring configuration | `TEMPORA_MAILER_STATUS_URL`, metrics endpoint, Prometheus example in [MONITORING.md](MONITORING.md) |
| 22 | Alert configuration | `TEMPORA_ALERT_*` ([ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md)) |
| 23 | Technical documentation | [docs/](README.md), also served at `/docs` |
| 24 | User manual | [USER_MANUAL.md](USER_MANUAL.md) |
| 25 | Admin manual | [ADMIN_MANUAL.md](ADMIN_MANUAL.md) |
| 26 | Application screenshots | [screenshots/](screenshots/) |
| 27 | Architecture diagrams | [diagrams/](diagrams/README.md) |
| 28 | Code review report | [CODE_REVIEW.md](CODE_REVIEW.md) |
| 29 | Security review report | [SECURITY_REVIEW.md](SECURITY_REVIEW.md), [THREAT_MODEL.md](THREAT_MODEL.md) |
| 30 | Performance benchmark report | [BENCHMARKS.md](BENCHMARKS.md) |
| 31 | Production readiness checklist | This report and [CHECKLIST.md](../CHECKLIST.md) |

## Test results

Run on the final Phase 13 code (macOS host, Docker Desktop):

| Suite | Result |
|---|---|
| Go: `go test -race ./...` (229 test functions, 41 packages) | Passed |
| Go: `go vet`, golangci-lint v2.16.0 (incl. gosec, depguard) | 0 issues |
| Go: govulncheck | No vulnerabilities found |
| Frontend: typecheck, oxlint, Vitest (52 tests), build, `npm audit` | Passed; 2 accepted lint warnings; 0 vulnerabilities |
| End-to-end: Playwright, 22 tests on a 2-CPU stack (`CI=1 E2E_CPUSET=0,1`) | 22 passed |
| Smoke test on the development stack | 20 ok |
| PostgreSQL statement check (`tests/postgres/check.sh`) | 70 statements prepared, all checks passed |
| gitleaks | Only the git-ignored load-test results (mailbox cookies of throwaway test runs) |
| Accessibility (axe-core, 6 widths × 6 pages) | 0 WCAG 2.1 A/AA violations |
| Production-mode HTTPS run | All checks passed |
| Alert webhook | Firing and resolved delivered |
| Backup and restore | All checks passed |

Load and resource figures are in [BENCHMARKS.md](BENCHMARKS.md). In
short, on the reference machine: about 82 MiB of memory for all four
services at idle; SMTP stored 125 / 183 / 302 messages per second in the
1gb / 2gb / 4gb profiles with no duplicates or errors.

## CI

GitHub Actions runs four jobs on every push to `develop` and `main` and
on pull requests: Go (format, lint, tests, vulnerabilities), frontend,
secret scanning, and container build and scan (Trivy, a full stack
started from `.env.example`, smoke test, ZAP baseline, end-to-end tests).

The ZAP baseline step began failing after the documentation was served
in the app: first on private-IP examples in the docs (fixed, P13-3), then
on the informational *Authentication Request Identified* rule for the
admin sign-in, which the docs link to (accepted with a reason, P13-I1).
Failures now carry an annotation naming the ZAP rule (P13-6).

## Final report

### Product

Tempora gives visitors a private temporary email address on arrival, with
no sign-up. Mail sent to it arrives over real SMTP and appears in the
browser within moments; the address and everything in it delete
themselves when it expires. Operators run it on one small VPS with Docker
Compose and manage it from an admin console. See the
[user manual](USER_MANUAL.md) and [admin manual](ADMIN_MANUAL.md).

### Technology stack

Go 1.26 for both services (standard library HTTP, modernc SQLite with
WAL, goose migrations); React 19, TypeScript and Tailwind CSS 4, built
with Vite; Postfix for SMTP; Caddy as reverse proxy and TLS terminator;
Docker Compose. No message broker, no orchestrator, no external database
server.

### Architecture and the three components

| Component | Runs | Owns |
|---|---|---|
| A. Web | Caddy serving the React app; proxies `/api` | Nothing persistent but TLS certificates |
| B. Core API (`tempora-api`) | Public API, admin API, internal API, preview origin backend, retention, monitoring, alerts, backups | The only database with mailboxes and messages; attachment files |
| C. Mail engine (Postfix + `tempora-mailer`) | SMTP reception, recipient checks, parsing, durable queue, delivery to B | Its own queue database and spool |

C talks to B only over an authenticated internal HTTP API on a separate
port and network. Details: [ARCHITECTURE.md](ARCHITECTURE.md) and the
[diagrams](diagrams/README.md).

### Email receiving

Postfix accepts a message only after asking the mailer (socketmap) whether
the recipient is an active mailbox; if the check cannot run, it defers
(4xx). The mailer stores each accepted message in its spool and queue
database before acknowledging Postfix, parses it with size and count
limits, and delivers it to the core API with an idempotency key, retrying
with backoff. See [EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md).

### Multiple domains

Receiving domains come from `TEMPORA_DOMAINS` and the admin console. Each
has a status and DNS health (MX, A records); new addresses are assigned
by a configurable strategy (least recently assigned, random, weighted)
among enabled, healthy domains only. See
[DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md) and [DNS_SETUP.md](DNS_SETUP.md).

### Security architecture and preview isolation

Mailbox access is a 256-bit bearer token in a per-mailbox `__Host-`
cookie; only its HMAC is stored. Every failure answers the same 404 and
counts against per-client limits. HTML email is never rendered on the
application origin: the API sanitises it and serves it through
single-use tickets on a separate origin (a separate registrable domain in
production), inside a sandboxed iframe without scripts, with remote
images blocked until the visitor allows them. See [SECURITY.md](SECURITY.md),
[THREAT_MODEL.md](THREAT_MODEL.md) and
[EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md).

### Privacy and retention

No accounts, no analytics, no third-party resources. Logs omit message
content, tokens, cookies, addresses and client IPs (Postfix's own mail
log is the documented exception). Mailboxes default to 2 hours, can be
extended up to a configurable maximum, and their content is purged on
expiry; tombstones that prevent address reuse are purged after 30 days.
See the privacy policy in the app and [SECURITY.md](SECURITY.md).

### Database and PostgreSQL readiness

SQLite in WAL mode with one writer and a read-only pool; STRICT tables,
foreign keys, check constraints and indexes for every query path
([DATABASE.md](DATABASE.md)). The schema and all queries were checked on
PostgreSQL 16 and 17, and a migration procedure is written
([POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md)), but there is no
PostgreSQL store: **PostgreSQL is not supported today.**

### Monitoring and alerting

The admin console shows SMTP acceptance and rejections, queue depth and
age, delivery outcomes, API errors, database and disk size, domain
health, rate limiting and failed logins. The same figures are exported as
Prometheus metrics on the internal network. Alert rules with configurable
thresholds are logged, shown in the console and optionally posted to a
webhook. See [MONITORING.md](MONITORING.md).

### Installation and deployment

- Local: [INSTALLATION.md](INSTALLATION.md) (`make setup`, `make up`,
  `make smoke`), tested from a fresh clone.
- VPS: [DEPLOYMENT.md](DEPLOYMENT.md), from a fresh server to monitored
  production in 20 steps.

### Resource requirements

| Profile | Use | Notes |
|---|---|---|
| 2gb (default) | Recommended starting point: 2 GB RAM, 2 vCPU | Measured headroom in [BENCHMARKS.md](BENCHMARKS.md) |
| 1gb | Constrained profile: 1 GB RAM, 1 vCPU | Works, with lower throughput; not a capacity guarantee |
| 4gb | Extra headroom: 4 GB RAM, 4 vCPU | |

Disk grows with stored messages and attachments; the default limits and
retention keep it bounded (see [PERFORMANCE.md](PERFORMANCE.md)).

## Implemented, planned and outstanding

### Implemented and verified

Everything in the acceptance table above.

### Planned, not implemented

- PostgreSQL store (strategy and compatibility checks only).
- Showing SPF, DKIM and DMARC results to users (security review I-7).
- Frontend code coverage measurement.

### Outstanding infrastructure

Steps that need real infrastructure and were therefore not done or not
tested. Exact instructions are in [DEPLOYMENT.md](DEPLOYMENT.md).

| Step | Requirement |
|---|---|
| Server | A Linux VPS (2 GB RAM, 2 vCPU recommended) with Docker Engine and Compose v2, inbound TCP 25, 80 and 443 open, and outbound port 25 not needed (Tempora only receives) |
| Domains | A registered domain for the application, one or more receiving domains, and a **separate registrable domain** for the preview origin |
| DNS | A records for the application, preview and mail host; MX records for each receiving domain pointing at the mail host (IPv4: Postfix listens on IPv4 only) |
| Reverse DNS | PTR for the server IP matching the mail host name (requested from the VPS provider) |
| TLS | Publicly trusted certificates: automatic through Caddy once DNS points at the server; an SMTP certificate for STARTTLS (`secrets/smtp-tls/`) |
| Secrets and settings | `make secrets`, `.env` with the real origins, domains and `TEMPORA_ABUSE_EMAIL` |
| First administrator | `make admin ARGS="users add <name> --role=admin"`, then enable MFA |
| Alerts | A webhook URL (chat or incident tool) in `TEMPORA_ALERT_WEBHOOK_URL` |
| Off-site backups | Copy `deploy/scripts/backup.sh` archives off the server on a schedule |
| Measurements | Repeat the benchmarks on the target VPS (the published figures come from Docker Desktop on an Apple M3 Pro) |
| Optional | Prometheus scraping the internal metrics endpoint (example in MONITORING.md, untested) |

### Known limitations

- Single server by design: SQLite allows one writer; scaling out means
  the planned PostgreSQL store.
- Benchmarks are from Docker Desktop on macOS, not a Linux VPS; SMTP
  through Docker Desktop's port forwarder stalled some connections at the
  1gb process limit, which was not reproduced inside the Docker network.
- Used TOTP codes are remembered in memory, so one replay is possible
  immediately after a restart.
- Two accepted busybox CVE exceptions in `.trivyignore.yaml` expire on
  2027-01-19; CI fails after that date until the images are rebuilt with
  the fixed packages or the exceptions are re-reviewed.
- Releases before Phase 13 do not refuse a newer schema; rolling back to
  one of them across a migration still needs the backup restore first.

### Remaining work

None of the brief's critical items remain open. Recommended next steps:
deploy to a VPS following DEPLOYMENT.md, repeat the benchmarks there,
commission an independent security review, and add SPF/DKIM/DMARC
display.
