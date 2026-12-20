# Tempora implementation checklist

Legend: `[x]` implemented **and verified** · `[~]` partially done · `[ ]` not started.
A box is ticked only when working behaviour has been verified, not when code merely exists.

## Phase 1 — Discovery and planning ✅
- [x] Repository inspected (new, empty remote; no existing code)
- [x] Architecture, threat model, DB design, domain strategy, roadmap proposed
- [x] Approved decisions: API is sole DB owner; separate registrable preview domain; real domains/VPS deferred
- [x] Architecture recorded in `docs/ARCHITECTURE.md`

## Phase 2 — Foundation ✅
- [x] Git repository (`main`, `develop`, `feature/*`)
- [x] Go module; shared platform packages (config, logging, httpx, sqlitedb, svcauth)
- [x] Core backend skeleton: public (`/api/v1/health`, `/api/v1/ready`) and internal (`/internal/v1/health`) listeners
- [x] Email engine skeleton: own SQLite queue DB + migrations, spool dir, health/ready/status, API link monitor
- [x] Versioned internal contract + service-token auth (constant-time) + contract-version check
- [x] SQLite: WAL, foreign keys, single-writer pool + read-only pool, goose migrations
- [x] Frontend: Vite + React + TS + Tailwind v4 + Lucide; typed API client; dev proxy
- [x] Dockerfile (api / mailer / web targets), Postfix image, Caddy config, docker-compose
- [x] Container hardening: non-root, read-only rootfs, `cap_drop: ALL`, no-new-privileges (Postfix exception documented)
- [x] Network separation: only web (80/443) and postfix (25) publish ports; internal API unreachable from host
- [x] Postfix fail-closed: rejects every recipient, no relay, VRFY disabled (verified with a real SMTP session)
- [x] Resource profiles 1gb / 2gb / 4gb (measured and tuned in Phase 11)
- [x] Makefile, `.env.example`, secret generation, smoke test script
- [x] golangci-lint with depguard component-boundary rules (violation detection verified)
- [x] CI workflow (validated with actionlint; runs on GitHub)

### Open items carried forward
- [x] **Security (Phase 9):** Trivy HIGH findings in third-party layers. Caddy is now rebuilt from source with the current Go toolchain and patched `x/net`/`compress` (10 findings cleared); busybox fixes are not yet published by Alpine (dated exception in `.trivyignore.yaml`). All image scans now block CI.
- [x] CI run on GitHub after first push (passing; e.g. run 50519784828 on `756daad`)

## Phase 3 — Database and mailbox foundation ✅
- [x] Schema migration 00002: domains, addresses (with tombstones), credentials, messages, attachments — STRICT, CHECK and FK constraints, indexes
- [x] Store layer behind interfaces (`internal/api/store/sqlite`); PG-specific spots marked
- [x] Address generation: CSPRNG, 60-bit local parts, 128-bit IDs, chi-squared uniformity test, uniqueness enforced by DB + retry
- [x] Credentials: 256-bit tokens, HMAC-SHA256 bound to mailbox ID, constant-time verify, key versioning + rotation config
- [x] `__Host-` cookie per mailbox (HttpOnly, Secure, SameSite=Strict); token never in body/URL/logs
- [x] Authorization on every mailbox, inbox and message operation; indistinguishable 404s; store queries scoped by mailbox
- [x] Expiration enforced at request time; retention worker expires, purges content, revokes credentials, purges tombstones (batched, idempotent)
- [x] Extension with per-mailbox limit and max-lifetime cap (atomic; concurrency-tested)
- [x] Domain data model, config bootstrap, eligibility (never disabled/failing), least-recently-assigned rotation, user selection
- [x] Public API: domains, addresses (create/list/get/refresh/delete), inbox (list/search/sort/paginate/clear/bulk delete), messages (get/delete)
- [x] CSRF protection, per-client rate limits (create, API, auth failures), per-browser mailbox cap, generation kill switch
- [x] Message insert is idempotent (concurrency-tested) and refuses inactive mailboxes (ready for Phase 5 ingest)
- [x] OpenAPI 3.1 spec (`api/openapi.yaml`), validated with Redocly; test fails if a route is undocumented
- [x] Cross-mailbox authorization test matrix (4 attack variants × 7 endpoints) + mutation checks
- [x] Verified through the Docker stack (Caddy → API): lifecycle, isolation, rate limiting with real client IP, XFF spoofing resistance
- [x] `docs/DATABASE.md`, `docs/API_REFERENCE.md`, environment variables updated

### Notes
- Attachment download endpoint arrived with attachment storage in Phase 5.
- Admin/audit/metrics tables arrive with their features (Phase 8).

## Phase 4 — Multiple domain management ✅
- [x] Migration 00003: receiving switch, health-check toggle, health history, administrative audit log (down migration verified by round-trip test)
- [x] Domain configuration: add/update/enable/disable/remove, weight, selectability, per-domain size limit, validation with clear errors
- [x] Disable (no new addresses) vs stop receiving (reject all mail) — independently per domain
- [x] Remove refused while any address record (incl. tombstones) references the domain
- [x] DNS verification: MX present / not null / points at this server, MX host resolves (to expected IPs), SPF/DMARC informational
- [x] Health worker: periodic checks, status-change history, retention purge; temporary DNS errors never fail a domain
- [x] Health-aware selection: never disabled/non-receiving/failing; healthy before degraded; weight 0 drains from rotation
- [x] Rotation strategies: least_recently_used, weighted_random, preferred (with fallback)
- [x] Runtime settings (user selection, strategy, preferred) stored in DB over env defaults; apply live without restart
- [x] Admin CLI (`tempora-api domains …`, `tempora-api audit`), every change audited
- [x] Availability tracking: last assigned / last received per domain, active address counts
- [x] Docs: DNS_SETUP.md (inbound vs outbound), DOMAINS.md (operations); env, database, architecture updated
- [x] Tests: selection matrix, strategies, health checker (fake DNS), worker, settings, CLI, store; mutation checks

### Notes
- Postfix recipient/domain validation and per-domain size enforcement were wired in Phase 5.
- Admin web UI/API for domains arrives with admin authentication (Phase 8), on the same services.
- STARTTLS certificate checks arrive with Postfix TLS configuration (deployment phase). Postfix STARTTLS support was added in Phase 9.

## Phase 5 — Real email infrastructure ✅
- [x] Postfix validates domains and recipients live via the mailer's socketmap; unknown → 550 5.1.1, lookup failure → 451 (fail closed)
- [x] Per-domain size limits via a policy service (declared SIZE at RCPT, actual size at end of DATA); global limit in Postfix
- [x] LMTP hand-off: spool write + fsync + one queue job per recipient before 250; never a 5xx after acceptance (no backscatter); 452 when the queue is full
- [x] Durable queue (migration 00002): leases, crash recovery, exponential backoff, attempt cap, dropped vs failed, idempotent re-enqueue
- [x] Bounded worker pool; MIME parsing with limits on size, parts, depth and headers; charsets, RFC 2047, inline cid parts, attached messages, malformed input
- [x] Ingest contract (multipart, streamed): API re-validates, stores attachments (fsync + rename) and the message in one transaction; dedup on (mailbox, sha256)
- [x] Migration 00004: `omitted_attachments`, attachment `position`; attachment download endpoint with ownership check and safe headers
- [x] Orphan cleanup: attachment files (API) and spool files / work directories (mailer); job retention
- [x] Operator CLI: `tempora-mailer queue stats|list|show|retry`; status endpoint reports queue and API reachability
- [x] Tests: parser fixtures, queue (incl. concurrent claims), spool, socketmap/policy over TCP, LMTP sessions, worker outcomes, ingest API via the real client, in-process end-to-end pipeline; mutation checks
- [x] Verified with real SMTP into Postfix in Docker: delivery, attachments, 550/554/552, per-domain limits, API outage (451 at RCPT; queued mail delivered after recovery)
- [x] Docs: EMAIL_PIPELINE.md (guarantees, limits, recovery); architecture, database, environment, API reference updated

### Notes
- Reception from the internet needs a public server, port 25 and MX records: deployment phase.
- STARTTLS is available since Phase 9 (enabled by mounting a certificate). SPF/DKIM/DMARC verdicts on inbound mail and spam scoring are not implemented.
- HTML bodies are stored but only shown by the isolated preview origin (Phase 7).

## Phase 6 — Frontend ✅
- [x] Brand: original logo/favicon (envelope flap, hourglass and "T" in one mark), violet/cyan palette, self-hosted Inter, design tokens and components in `index.css`
- [x] Light, dark and system themes; no flash before first paint (external `/theme.js`, CSP-compatible); responsive layouts (mobile list/viewer switch, collapsing nav); reduced-motion support
- [x] Homepage: header nav, mobile menu, hero, live product as the preview, how it works, privacy, features, FAQ, footer
- [x] Generator: address, copy (with a fallback for blocked clipboard access), QR code (lazy-loaded, SVG), new address, domain selector when enabled, refresh, countdown ring, extend, delete, switching between multiple addresses up to the limit, expired-address notice
- [x] Inbox: sender, subject, preview, relative time, unread marker, attachment indicator, search (debounced), sort, pagination, single and bulk delete, clear, empty, loading and error states; unread count in the tab title; screen-reader announcements
- [x] Viewer: headers, plain text with safe links (`noopener noreferrer`, http(s)/mailto only), attachments with downloads, notice for omitted attachments, delete; deep links `/message/:id`; on mobile the viewer replaces the list
- [x] Live updates: `GET /api/v1/events` SSE (IDs only, all of a browser's mailboxes in one stream, limits, closed at expiry or shutdown) and a client with fallback to adaptive polling; disconnects when the tab is hidden or the device is offline
- [x] HTML-only emails shown as converted plain text (`text_from_html`) until Phase 7
- [x] Pages: privacy policy (honest about retention, logs, cookies and the limits of privacy), terms, abuse reporting (contact set via `TEMPORA_ABUSE_EMAIL`), documentation, 404
- [x] Tests: Go (broker, SSE endpoint incl. isolation between browsers and limits, HTML→text); web (API client, live controller, formatting, linkify, router, and UI flows against a fake API: auto-create, live event, viewer, bulk delete, search, theme, routing)
- [x] Verified in Docker through Caddy: SSE stream headers, live `message` event within ~1.5 s of real SMTP delivery, SPA routes, CSP

### Notes
- No visual browser check was done in this phase: browser automation wasn't available in this session. Layout and styling are covered only by build and DOM tests, so a manual look is recommended.
- The legal pages describe what the software does by default. Operators must review them for their jurisdiction and set `TEMPORA_ABUSE_EMAIL`.
- Two oxlint warnings (`set-state-in-effect`) remain, for the initial data fetches in the mailbox and inbox hooks; that is the intended use of an effect.
## Phase 7 — Email preview isolation ✅
- [x] Dedicated preview origin: separate Caddy site proxying only `/v/*` to a dedicated API listener (`:8082`); cookies and `Authorization` stripped, `Set-Cookie` removed; startup refuses a preview origin on the same host as the app
- [x] Single-use, 60-second, single-message tickets (hashed, in memory, capped), issued only to the credential holder through `POST /api/v1/messages/{id}/preview`; tickets never logged (route-pattern logging)
- [x] Allowlist HTML sanitiser on the HTML5 parser: elements, attributes, URL schemes, `cid:` inline images (raster only, same message), CSS property and value filtering, `<style>` rules and `@media` only, no overlays; nesting bounded
- [x] Restrictive CSP on previews (`default-src 'none'`, no scripts, CSP `sandbox`, `frame-ancestors` = app) and a sandboxed iframe (no scripts, opaque origin); app CSP `frame-src` limited to the preview origin
- [x] Remote images blocked by default; explicit opt-in per view, with the privacy consequence explained
- [x] Plain text stays the default; Text/HTML switch in the viewer; privacy policy, homepage and docs updated
- [x] Automated security tests: XSS corpus (40+ vectors), re-parse (mutation XSS), fuzzing, preview handler isolation, API authorisation and CSRF, config validation, UI sandbox checks
- [x] Verified in Docker with a real SMTP message: script, iframe, form, handlers, `javascript:` link, tracking pixel, `@import` and `position:fixed` removed; inline image served; ticket single use; correct CSP; no tickets in logs
- [x] Docs: EMAIL_PREVIEW_SECURITY.md; architecture, API reference, environment variables, README updated

### Notes
- Production needs a second domain (or at least a separate host) for previews, with DNS pointing at the server: deployment phase.
- Not verified in a real browser in this session (no browser automation available). The iframe sandbox and CSP behaviour are checked through headers, attributes and tests, not by observing a browser.
- Iframe height is fixed (no scripts to measure content); long messages scroll inside the frame.
## Phase 8 — Administration and monitoring ✅
- [x] Audit of Phases 3–5 before building; existing domain services, settings, audit log and CLI extended rather than duplicated
- [x] Migration 00005: administrator accounts and server-side sessions (down migration verified by round-trip test)
- [x] Accounts created by CLI only; argon2id passwords; lockout (5 failures → 15 min); optional TOTP MFA with AES-GCM-sealed secrets (`TEMPORA_ADMIN_KEY`); idle and absolute session timeouts; sessions ended by password change, MFA enrolment and removal
- [x] Roles: `admin` (changes) and `viewer` (read-only); optional network allowlist (`404` outside it); per-client sign-in rate limit; CSRF rule as the public API; `no-store`
- [x] Admin API: session, overview, logs, audit (filters, keyset paging), domains (list/add/update/remove/check), mailbox and domain settings, backups; documented in OpenAPI (route coverage test)
- [x] Runtime mailbox policy (lifetime, maximum lifetime, extensions, per-browser limit) and generation switch stored over env defaults; apply without restart; audited
- [x] Admin CLI: `admin users …` (add, passwd, role, mfa, unlock, revoke, remove), `mailboxes settings`, `backup run|status`
- [x] Monitoring snapshot: health, volume, API traffic/latency/errors, abuse signals, mail flow and queue (mailer status), SMTP probe, database size and lock waits, disk, retention, domains, backups; recent warnings and errors from both services
- [x] Alerts (17 rules, configurable thresholds) with logging and optional webhook; history in the console
- [x] Prometheus text metrics on both internal listeners, behind the service token
- [x] Scheduled and on-demand SQLite backups (`VACUUM INTO`, atomic, pruned, free-space check)
- [x] Admin console at `/admin` (lazy chunk, ~10 kB gzip): sign-in with MFA step, overview, domains, settings, activity; confirmations for disruptive changes; viewer mode
- [x] Tests: accounts and crypto (RFC 6238 vectors), admin API (auth, lockout, MFA, allowlist, roles, no leaks), settings, audit search, monitor, alerts, backups, metrics, mailer stats, CLI, console UI
- [x] Verified in Docker: CLI account creation; sign-in through Caddy (HttpOnly/SameSite cookie, CSRF 403); generation off → 503 and back; domain disable removes it from the public list; API and CLI backups; viewer 403 on changes; real SMTP mail moves the counters; stopping the mailer fires `mailer.unreachable` (18 s) and restarting resolves it; audit entries for every change; metrics endpoints 401 without the token
- [x] Docs: ADMIN_MANUAL.md, MONITORING.md; architecture, database, environment, API reference, email pipeline, domains, README updated

### Notes
- Upgrade: run `make secrets` once to create `secrets/admin_key`; Compose will not start without it.
- Docker verification found two bugs, both fixed with tests: the binary did not dispatch the new CLI commands, and domain-table misses (which include sender domains) were being counted as rejected recipients.
- SMTP activity is measured from Postfix's recipient checks and policy requests; Postfix does not report connections.
- In-memory counters restart with their service. TOTP codes are not replay-tracked within their 30-second window. Backups are on the same host until copied off. Message size limits remain environment-only (enforced by Postfix at startup).
- The admin console was tested with jsdom and the API with curl; it was not viewed in a real browser in this session.
## Phase 9 — Security and privacy ✅
- [x] Threat model: assets, trust boundaries, attack surface, threats and controls, privacy controls, deployment checklist (`docs/SECURITY.md`)
- [x] Security review report with classified findings, fixes and tool results (`docs/SECURITY_REVIEW.md`): 0 critical, 0 high, 2 medium (fixed), 9 low (5 fixed, 4 accepted), 8 informational
- [x] Rate limiting: limiters tiered per IPv6 /48 (16× client allowance) so /64 rotation cannot multiply limits or fill the table; throttled, opportunistic sweeps
- [x] Mailbox credentials and access controls reviewed (256-bit tokens, HMAC storage, cookie attributes, ownership checks on every path); new injection and traversal regression tests
- [x] Admin sign-in: single-use authenticator codes (replay refused); locked accounts take the same time as real checks
- [x] Email processing: bounded socketmap and policy reads; existing MIME, size, idempotency and queue limits reviewed
- [x] Attachments: files that can run code are flagged in the viewer (no virus scanning; documented)
- [x] Preview isolation and retention re-verified by the existing test suites
- [x] SMTP STARTTLS (opportunistic, TLS 1.2+, strong ciphers) enabled by mounting a certificate; verified in Docker with a test certificate (TLS 1.3; 1.0/1.1 refused)
- [x] Operational security: `Via` header removed; Dependabot for Go, npm, images and actions; Caddy rebuilt with patched dependencies; all Trivy image and config scans blocking with dated, reasoned exceptions
- [x] DAST: OWASP ZAP baseline (64 pass, 0 fail, 4 reviewed warnings) and `smoke.sh` security checks (relay, unknown recipient, VRFY, admin auth, headers, CSRF) run against the stack in CI
- [x] Gates: Go race tests, golangci-lint (0), govulncheck (none), web tests (41), npm audit (0), gitleaks (none), Trivy (4 images, config), ZAP, smoke 20/20

### Notes
- Accepted residual risks (details in SECURITY_REVIEW.md): large IPv4 botnets can still fill limiter tables (bounded, fail closed); log age bounded by size, not time; base images pinned by tag; admin console on the public origin (allowlist recommended); no virus scanning; inbound SPF/DKIM/DMARC not shown yet.
- A real certificate for the MX hostname, the firewall and time-based log rotation are deployment steps.
- CI's new DAST job runs for the first time with this merge.
## Phase 10 — Testing ✅
- [x] Unit and integration tests: gaps closed (retention worker loop, mailer worker loop and crash recovery, logging); Go coverage of `internal/...` 81.6 % → 82.8 %; web 41 tests
- [x] End-to-end tests (Playwright) on an isolated stack with real SMTP delivery: all 21 brief scenarios plus API outage, credential storage and forged cookies — 20/20 pass (`tests/e2e`, `make e2e`, in CI)
- [x] Security regression tests mapped to every brief item (Go, e2e, smoke), including oversized and malformed mail at SMTP
- [x] Multi-domain tests: delivery per domain, wrong-domain refusal, disable/enable
- [x] Queue recovery tests: Go (claimed jobs, leases, retries) and stack (mailer SIGKILL mid-load; core API outage)
- [x] Load tests (k6 + `smtpload`, `make load`): 436 msg/s accepted, 277 msg/s stored; 174 req/s HTTP at p95 9.0 ms with 0 errors; crash recovery 30 s with no loss or duplicates; 925 mailboxes expired under load
- [x] Fixed: mailer waited up to 5 min for leases of a crashed process (T-1); Postfix retry timers delayed recovery by ~8 min (T-2); 25 documented settings not passed by compose (T-3)
- [x] Report with evidence: `docs/TEST_REPORT.md`, `docs/test-evidence/phase-10/`; guide: `docs/TESTING.md`

### Notes
- Load ran on one laptop with the 2 GB profile; numbers describe that machine, not a production server.
- Postfix peaked at 105 of 128 MiB under load (review in Phase 11). Mailbox key rotation is not wired into compose (Phase 12). Frontend coverage is not measured.
## Phase 11 — Optimisation and database readiness ✅
- [x] Memory and CPU measured per container, idle and under each load phase, on all three profiles (1, 2 and 4 CPUs)
- [x] Database: query-plan review of every store query; indexes for the admin overview (core migration 00006: 87–146 ms → 3.7–6.8 ms at 60,000 messages) and the queue claim (queue migration 00003: 1.2 ms → 85 µs at 5,000 due jobs)
- [x] Frontend: docs and legal pages lazy-loaded; brotli/gzip files written at build time and served by Caddy (main bundle 79 KB brotli)
- [x] Email processing: SMTP throughput, 6 MiB attachments and crash recovery measured per profile; Postfix process limit configurable (`TEMPORA_SMTP_PROCESS_LIMIT`)
- [x] Low-resource tuning: profile limits set from measured peaks; Caddy `GOMEMLIMIT`; web OOM kill at overload found and fixed; compose defaults equal the 2gb profile
- [x] Concurrency: polling capacity ramp and 2,000 live-update streams per profile; SQLite writer/reader waits recorded; concurrency section in DATABASE.md
- [x] PostgreSQL readiness: migrations, all 70 statements and a data round trip checked on PostgreSQL 16 and 17 (`tests/postgres/check.sh`); migration procedure in POSTGRESQL_MIGRATION.md. **PostgreSQL is not supported**: there is no PostgreSQL store
- [x] Benchmark report with exact environment and evidence (`docs/BENCHMARKS.md`, `docs/test-evidence/phase-11/`)
- [x] Load tool fixes: SMTP session deadlines in `smtpload`; capacity ramp before cleanup; new phases (idle, large messages, capacity, streams)

### Open items carried forward
- Benchmarks ran on Docker Desktop (Apple M3 Pro); not repeated on a Linux VPS. SMTP through Docker Desktop's port forwarder stalled some connections at the 1gb process limit; not tested on Linux.
- Live streams and heavy polling were not measured at the same time; Caddy's per-stream memory is not measured.
- Mailbox key rotation is not wired into compose (done in Phase 12). Frontend coverage is not measured.
## Phase 12 — Documentation ✅
- [x] Documentation index (`docs/README.md`) and every PART 19 document: installation, deployment (all 20 topics), configuration, environment variables, database (with migrations), email infrastructure, domain management, API reference, security, threat model, preview security, backup and restore, maintenance, monitoring, troubleshooting, performance, testing, contributing, changelog, user manual, admin manual, FAQ, PostgreSQL migration
- [x] 19 real screenshots captured with Playwright from the running stack (`tests/e2e/docs/`), reviewed one by one; used in the user and admin manuals
- [x] 12 Mermaid diagrams in `docs/diagrams/`; all 18 diagrams in the docs render with mermaid-cli (`test-evidence/phase-12/diagrams-render.txt`)
- [x] Full backup and restore scripts (`deploy/scripts/backup.sh`, `restore.sh`), tested end to end including a new-server restore with secrets (`test-evidence/phase-12/backup-restore.txt`)
- [x] Mailbox key rotation wired into compose (previous-key secret, versions; empty file = no previous key), tested end to end: old mailboxes keep working during rotation and answer 404 once the previous key is removed
- [x] Documented commands tested where practical: local install, smoke test, admin CLI, migrate, backup/restore, key rotation, metrics endpoints, configuration validation, the missing-secret upgrade error; host steps (VPS, ufw, Docker install, public DNS, certbot) marked untested
- [x] Clean install: INSTALLATION.md followed in a fresh clone (`test-evidence/phase-12/clean-install.txt`). It found that `.env.example` did not start (`TEMPORA_MX_HOSTNAME=localhost` rejected as expected MX, since Phase 4); fixed, and CI now starts from `.env.example`
- [x] Fixed on the way: mobile inbox overflow (found in the screenshots; e2e check added and shown to fail without the fix); docs that said Postfix retries lost queue mail, that TOTP codes could be replayed, and suggested an AAAA record although Postfix listens on IPv4 only; orphaned rows in ENVIRONMENT_VARIABLES.md
- [x] Link check: 234 relative links and anchors resolve
- [x] Added after the phase review: the site serves the whole documentation at `/docs` (rendered at build time; diagrams pre-rendered to SVG because the CSP forbids inline styles). The build fails on broken links, anchors, images or unrendered diagrams; unit tests, a desktop and a mobile e2e test, and a browser check (no CSP or console errors, every image decodes)
- [x] Gates: Go race tests, golangci-lint (0), govulncheck (none), web 41 tests, build, npm audit (0), gitleaks (only ignored load-test results), e2e 20/20 on 2 CPUs

### Notes
- Upgrade: run `make secrets` once to create the empty `secrets/mailbox_previous_key`; Compose refuses to start without it.
- Verified: an older release starts against a newer schema without error, so rollbacks across a migration require restoring the pre-update backup (documented). Phase 13 added a startup check that refuses this.
- The Prometheus scrape example and running behind another reverse proxy are documented but not tested.
## Phase 13 — Final review ✅
- [x] Six review passes (architecture, backend, frontend, security, deployment and operations, documentation): [CODE_REVIEW.md](docs/CODE_REVIEW.md), a self-review, not an independent audit
- [x] Backend: admin lockout race under parallel wrong passwords found and fixed (test failed before, passes 5/5 with -race after)
- [x] Deployment: both services refuse to start on a schema migrated by a newer release (unit test and the real binary)
- [x] Design and accessibility (PART 20): six widths (360–1920 px) × six pages; no horizontal overflow; keyboard order and focus indicators; axe-core WCAG 2.1 A/AA violations fixed (subtle-text contrast) to 0; address wrapping on small phones fixed
- [x] Deployment verification in production mode: HTTPS (Caddy local CA), HTTP→HTTPS, HSTS, HTTP/2, `__Host-` secure cookies, TLS preview origin, sandboxed preview in a real browser
- [x] Monitoring verification: alert webhook fires (mailer.unreachable) within 10 s and resolves after recovery
- [x] Backup restoration re-tested on the final code
- [x] Documentation verification: 298 links and anchors resolve; build-time docs check; rollback and troubleshooting docs updated; screenshots recaptured from the final application
- [x] CI: ZAP findings published as annotations; the two ZAP warnings caused by serving the docs resolved (private-IP examples fixed; admin sign-in rule accepted as informational)
- [x] Production readiness report: [PRODUCTION_READINESS.md](docs/PRODUCTION_READINESS.md) (acceptance criteria with evidence, deliverables, outstanding infrastructure, limitations)

### After Phase 13
- [x] `setup.sh`: automated Linux server checks, installation and setup (tested in fresh Ubuntu 24.04 and Debian 12 containers; the start step not yet on a real server)
- [x] Admin TOTP codes single-use across API restarts: last accepted step stored per account (core migration 00007), consumed by one conditional `UPDATE`; the restart test fails against the old in-memory version and passes with the fix; parallel sign-ins with one code: exactly one succeeds

### Outstanding (external infrastructure, see the readiness report)
- VPS, public DNS and MX, reverse DNS, publicly trusted certificates, a separate registrable preview domain, alert webhook target, off-site backup copies, benchmarks on the target VPS.
- `.trivyignore.yaml` busybox exceptions expire 2027-01-19.
