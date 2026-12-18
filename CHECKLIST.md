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
- [x] Resource profiles 1gb / 2gb / 4gb (starting values; to be measured in Phase 11)
- [x] Makefile, `.env.example`, secret generation, smoke test script
- [x] golangci-lint with depguard component-boundary rules (violation detection verified)
- [x] CI workflow (validated with actionlint; **not yet executed on GitHub**)

### Open items carried forward
- [ ] **Security (Phase 9):** Trivy reports HIGH findings in third-party layers — Caddy 2.11.9 upstream binary (Go stdlib 1.27.3, `golang.org/x/net`, `klauspost/compress`) and Alpine busybox/ssl_client in web and postfix images. Plan: build Caddy from source with a patched Go toolchain; re-evaluate busybox. CI blocks on our own images, reports these.
- [ ] CI run on GitHub after first push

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
- Attachment download endpoint arrives with attachment storage in Phase 5.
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
- Postfix does not yet consult the domain list; recipient/domain validation and per-domain size enforcement are wired in Phase 5.
- Admin web UI/API for domains arrives with admin authentication (Phase 8), on the same services.
- STARTTLS certificate checks arrive with Postfix TLS configuration (deployment phase).

## Phase 5 — Real email infrastructure
- [ ] Postfix socketmap recipient validation (fail-closed) + LMTP hand-off
- [ ] Durable spool + job queue, bounded workers, retries, idempotency
- [ ] Streaming MIME parsing, attachments, limits
- [ ] Ingest contract to API; integration tests with real SMTP

## Phase 6 — Frontend
## Phase 7 — Email preview isolation
## Phase 8 — Administration and monitoring
## Phase 9 — Security and privacy
## Phase 10 — Testing
## Phase 11 — Optimisation and database readiness
## Phase 12 — Documentation
## Phase 13 — Final review
