# Code review — Phase 13 final audit

**This is a self-review.** It was carried out by the same AI development
agent that wrote the code, using the code, automated tools and test runs.
It is not an independent third-party audit or penetration test, and it
does not show that Tempora is free of vulnerabilities. An external review
before handling sensitive traffic is recommended.

It covers the six review passes the project brief requires (architecture,
backend, frontend, security, deployment and operations, documentation).
Earlier reviews are not repeated here; this report builds on them:
[SECURITY_REVIEW.md](SECURITY_REVIEW.md) (Phase 9) and
[TEST_REPORT.md](TEST_REPORT.md) (Phase 10).

Reviewed: `develop` at `a294709` plus the fixes listed below
(branch `feature/phase-13-final-review`), 20 December 2026. About 14,600
lines of Go (non-test) and 4,300 lines of TypeScript.

## Summary

| Severity | Found in Phase 13 | Fixed | Open / accepted |
|---|---|---|---|
| Critical | 0 | — | — |
| High | 0 | — | — |
| Medium | 3 | 3 | 0 |
| Low | 3 | 3 | 0 |
| Informational | 2 | 0 | 2 |

Findings from earlier phases that remain open are listed under
[Carried forward](#carried-forward). None is release-blocking for a
deployment that follows the documentation; the
[production readiness report](PRODUCTION_READINESS.md) lists the
infrastructure steps that remain.

## Findings

### P13-1 — Admin lockout could be bypassed with parallel attempts · Medium · Fixed

**Pass:** backend, security. **Files:** `internal/api/admin/admin.go`,
`internal/api/store/sqlite/admin.go`.

`Login` decided whether to lock an account from the failure count it read
*before* recording the failure. Parallel wrong passwords all saw the same
stale count, so none of them set the lock: twelve simultaneous attempts
on a fresh account left it unlocked, and the right password then signed
in. The per-IP login rate limit and argon2id's cost limited how far this
could be pushed.

**Remediation:** the lock is decided in the same `UPDATE` that increments
the counter (`locked_until = CASE WHEN failed_attempts + 1 >= ? …`;
SQLite evaluates `SET` against the old row).
**Verification:** `TestLockoutUnderParallelFailures` failed before the
fix ("after 12 parallel failures the account is not locked") and passes
5/5 with `-race` after. PostgreSQL statement check: 70/70 still prepare.

### P13-2 — Subtle text below WCAG AA contrast · Medium · Fixed

**Pass:** frontend. **File:** `web/src/index.css`.

The light theme's subtle text colour measured 4.49:1 on the page and
4.27:1 on the selected message row (AA needs 4.5:1). It is used for the
footer, timestamps, message snippets and secondary labels, so axe-core
reported a serious violation on every light page at every width.

**Remediation:** token darkened (oklch lightness 0.56 → 0.52).
**Verification:** axe-core (WCAG 2.0/2.1 A and AA) at 360, 390, 768,
1024, 1440 (dark) and 1920 px on six pages reports no violations
([evidence](test-evidence/phase-13/design-accessibility.txt)).

### P13-3 — ZAP scan failed once the site served the documentation · Medium · Fixed

**Pass:** security, documentation. **Files:** `docs/CONFIGURATION.md`,
`docs/ADMIN_MANUAL.md`.

Serving `docs/` at `/docs` made the documentation part of the scanned
site. ZAP's "Private IP disclosure" rule flagged two example allowlists
that used private RFC 1918 ranges, failing CI.

**Remediation:** examples use documentation ranges (RFC 5737). The rule
stays enabled, because it also catches real leaks, and the docs build
now rejects private IPv4 addresses in any served page. (This report
itself first quoted the old examples and failed CI the same way.)
**Verification:** local baseline scan with CI's rules: 1 warning before,
0 after (three runs). See also P13-I1.

### P13-4 — An older release ran silently on a newer schema · Low · Fixed

**Pass:** deployment and operations. **File:**
`internal/platform/sqlitedb/sqlitedb.go`.

Found in Phase 12 and documented then: after a rollback without the
backup restore, an older release started on a schema it did not know.

**Remediation:** `Migrate` refuses a database whose version is above the
latest embedded migration, so both services exit at startup with
`database schema is newer than this release (database at version 7, this
release knows up to 6): run the newer release, or restore the backup
taken before the update`.
**Verification:** `TestMigrateRefusesNewerSchema`; the real `tempora-api`
binary on a database with an added version-7 row exits 1 for both
`migrate` and a normal start. Releases before this one do not check; the
rollback docs say so.

### P13-5 — Address broke mid-word on small phones · Low · Fixed

**Pass:** frontend. **File:** `web/src/components/AddressCard.tsx`.

At 360 px `break-all` split the address anywhere (`…alpha.e2e.tes` /
`t`). **Remediation:** a break opportunity after the `@` with
`overflow-wrap: anywhere`, so a part is only split when it cannot fit on
its own. **Verification:** the address renders as `local@` / `domain` at
360 px with unchanged text content; home, mobile and mail end-to-end
tests pass.

### P13-6 — CI hid which ZAP rule failed · Low · Fixed

**Pass:** deployment and operations. **File:** `.github/workflows/ci.yml`.

The DAST step failed with exit code 2 and the warning was only in the job
log and report artifact, which need more than read access. The step now
publishes ZAP's WARN/FAIL lines as a check annotation.

### P13-I1 — ZAP identified the admin sign-in request · Informational · Accepted

**Pass:** security. **File:** `deploy/zap/baseline-rules.tsv`.

After P13-3 the CI scan still failed, and three local scans with the same
image and rules passed. The annotation from P13-6 named the cause: rule
10111, *Authentication Request Identified*, for
`POST /api/v1/admin/session` (401). The documentation now served in the
app links to `/admin`, so CI's spider reached and submitted the sign-in
form; the local crawls did not get that far. The rule only recognises a
login request so that ZAP can be configured to authenticate; it reports
no weakness. Accepted in the rules file with this reason, like rule 10112
(session management response). The sign-in itself is covered by P13-1
and Phase 9 (L-1, L-2).

### P13-I2 — Malformed messages are retried before failing · Informational · Accepted

**Pass:** backend. **File:** `internal/mailer/worker/worker.go`.

A local parse error is classified as retryable, so a message the parser
cannot handle is retried up to `TEMPORA_MAILER_MAX_ATTEMPTS` (12, with
backoff) before it is marked failed and kept for recovery. Nothing is
lost; the cost is wasted work for rare malformed mail. Accepted.

## Review passes

### 1. Architecture

Checked: complexity, scalability, coupling, performance, resource use,
service boundaries, failure isolation.

- **Boundaries hold.** Three components (web, core API, mail engine);
  only `tempora-api` opens the core database; the mailer reaches it over
  an authenticated internal API on its own port and network. `depguard`
  rules in CI fail on cross-component imports.
- **Failure isolation.** The mailer commits each message to its own
  queue database before acknowledging Postfix, so an API outage queues
  mail instead of losing it (Phase 10 queue-recovery tests). Postfix
  fails closed: if recipient validation cannot run, mail is deferred
  (4xx), never accepted blindly.
- **Scale.** One SQLite writer with WAL and a read pool, measured in
  Phase 11 ([BENCHMARKS.md](BENCHMARKS.md)). This is a deliberate
  single-server design; PostgreSQL readiness is documented, not
  implemented.
- No new findings.

### 2. Backend

Checked: business logic, database integrity, concurrency, resource leaks,
error handling, API authorization. Read again in full: mailbox
credentials, HTTP authorization helpers, cookie handling, attachment
storage and download, the mailer queue and worker, retention, admin
authentication.

- Mailbox tokens: 256-bit, HMAC-SHA256 bound to the mailbox ID, compared
  in constant time; every probe-able failure is the same 404; failures
  are rate limited per client and network.
- Message and attachment requests resolve the owning mailbox and then
  require that mailbox's own valid cookie.
- Concurrent extensions: the `expires_at < newExpiry` guard makes the
  second of two simultaneous extensions a no-op (no double counting).
- Queue: leased claims (5 min lease vs 2 min upload timeout); duplicates
  resolved by the ingest key; spool files removed only when no job
  references them.
- Attachment storage paths come only from server-generated, validated
  IDs; sender file names never reach the filesystem.
- Findings: P13-1, P13-4, P13-I2.

### 3. Frontend

Checked: interaction defects, accessibility, responsive layout, state
management, content security, preview isolation.

- Six widths × six pages: no horizontal overflow in any of 36
  combinations; keyboard order is logical, starts at "Skip to content",
  and every control shows a focus indicator; animations honour
  `prefers-reduced-motion`.
- Content security: strict CSP (no inline scripts or styles); the in-app
  documentation is generated at build time with raw HTML escaped.
- Preview isolation verified in production mode (below).
- Findings: P13-2, P13-5.

### 4. Security

Checked: attack surface, authorization, data isolation, email parsing,
SMTP security, preview origin, infrastructure configuration.

- Production-mode run (HTTPS with a local CA, secure cookies, TLS preview
  origin) in a real browser: `__Host-` cookie Secure, HttpOnly,
  SameSite=Strict, no other cookies; HSTS; CSP frames only the preview
  origin; the HTML email loads from the separate origin in a sandbox
  without scripts, its `<script>` did not run, the remote image was
  stripped, and the single-use preview ticket answered 404 on reuse
  ([evidence](test-evidence/phase-13/https-production-mode.txt)).
- Gates: gosec through golangci-lint, govulncheck, npm audit, gitleaks,
  Trivy image scans, ZAP baseline (CI).
- Findings: P13-1, P13-3, P13-I1.

### 5. Deployment and operations

Checked: Docker, DNS, SMTP, TLS, persistence, startup ordering, health
checks, monitoring, alerts, backup restoration.

- Clean install from a fresh clone (Phase 12, after fixing
  `.env.example`); CI now starts from `.env.example` on every run.
- HTTPS, HTTP→HTTPS redirect and HTTP/2 verified with Caddy's local CA;
  a publicly trusted certificate needs public DNS and was not tested.
- Alerts: stopping the mailer sent a `critical` `mailer.unreachable`
  webhook within 10 s and a `resolved` one 8 s after it restarted, both
  logged ([evidence](test-evidence/phase-13/alerts-webhook.txt)).
- Backup and restore re-tested on the final code: deleted message and
  byte-identical attachment restored; new-server restore with secrets
  ([evidence](test-evidence/phase-13/backup-restore.txt)).
- Findings: P13-4, P13-6.

### 6. Documentation

Checked: accuracy, completeness, working commands, actual screenshots,
troubleshooting coverage, domain setup, monitoring and migration
instructions.

- Every relative link and anchor resolves (238), and the web build now
  fails on a broken link, anchor, image or unrendered diagram.
- Commands were run where practical (Phase 12 list); host steps (VPS,
  firewall, Docker install, public DNS, certbot) are marked untested.
- Screenshots are real Playwright captures, recaptured from the final
  Phase 13 application (after the contrast and address fixes).
- Rollback, troubleshooting and database docs updated for P13-4.
- Findings: P13-3.

## Carried forward

Open or accepted items from earlier phases, re-checked:

| Item | Status |
|---|---|
| L-2: used TOTP steps are kept in memory, so one replay is possible right after a restart | Accepted, documented ([MONITORING.md](MONITORING.md)) |
| L-6, L-7, L-8, L-9 (limiter tables under large botnets, log age by size, images pinned by tag, admin on the public origin) | Accepted ([SECURITY_REVIEW.md](SECURITY_REVIEW.md)) |
| I-7: SPF/DKIM/DMARC results are not shown to users | Open (feature) |
| Busybox CVE exceptions in `.trivyignore.yaml` | Expire 2027-01-19; CI fails after that until re-reviewed |
| Benchmarks ran on Docker Desktop (Apple M3 Pro), not a Linux VPS | Open: repeat on the target VPS |
| Frontend code coverage is not measured | Open |
