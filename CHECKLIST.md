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
- STARTTLS certificate checks arrive with Postfix TLS configuration (deployment phase).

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
- STARTTLS, SPF/DKIM/DMARC verdicts on inbound mail and spam scoring are not implemented yet (planned with deployment and security hardening).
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
## Phase 8 — Administration and monitoring
## Phase 9 — Security and privacy
## Phase 10 — Testing
## Phase 11 — Optimisation and database readiness
## Phase 12 — Documentation
## Phase 13 — Final review
