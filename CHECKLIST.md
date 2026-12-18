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

## Phase 3 — Database and mailbox foundation
- [ ] Schema: domains, addresses, credentials, messages, attachments, settings, audit, metrics
- [ ] Secure address generation (CSPRNG) + uniqueness
- [ ] Mailbox credentials (HMAC-hashed, `__Host-` cookies), authorization on every operation
- [ ] Expiration + extension
- [ ] Cross-mailbox authorization tests

## Phase 4 — Multiple domain management
- [ ] Domain CRUD, activation/deactivation, per-domain limits
- [ ] Health checks (DNS MX/A, canary), health-aware selection, rotation strategies
- [ ] DNS documentation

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
