# Tempora architecture

This document records the architecture approved in Phase 1 and how each
phase implemented it. Everything described here exists in the repository.
Diagrams of each part are in [diagrams/](diagrams/README.md); deployment is
in [DEPLOYMENT.md](DEPLOYMENT.md).

## Principles

- Smallest practical topology: four containers on one VPS, no broker, no
  orchestrator, SQLite.
- Three components with strict boundaries, each independently deployable.
- Fail closed: if recipient validation cannot run, mail is temporarily
  deferred (4xx), never accepted blindly.
- Accepted mail is never silently discarded.
- Privacy by default: minimal logs, automatic expiry, no third-party resources.

## Components

```mermaid
flowchart LR
  subgraph Internet
    B[Browser]
    S[External SMTP sender]
  end
  subgraph Host["VPS (docker compose)"]
    W["web — Caddy + static SPA<br/>Component A"]
    A["tempora-api<br/>Component B"]
    M["tempora-mailer<br/>Component C"]
    P["Postfix<br/>Component C"]
    DB[(core SQLite)]
    Q[(queue SQLite + spool)]
  end
  B -- "HTTPS /api/v1" --> W
  W -- "public API :8080" --> A
  S -- "SMTP :25" --> P
  P -- "socketmap, policy, LMTP" --> M
  M -- "internal API :8081<br/>service token" --> A
  A -. "status :8082<br/>(monitoring)" .-> M
  A --- DB
  M --- Q
```

| Component | Responsibilities | Must never |
|---|---|---|
| A — Frontend (`web/`) | Public site, generator, inbox, viewer, admin UI | Talk to the DB, Postfix or the internal API |
| B — Core API (`tempora-api`) | Business logic, mailbox authorization, domains, retention, abuse controls, admin, monitoring; **sole owner of the core DB** | Expose internal endpoints through the proxy |
| C — Email engine (Postfix + `tempora-mailer`) | SMTP reception, recipient validation, durable queue, MIME parsing, limits, retries | Serve public traffic or make access-control decisions |

### Why the API is the only database owner

SQLite allows one writer at a time. Giving the core database a single owner
keeps writes serialised in one process (see `internal/platform/sqlitedb`),
lets the API push live inbox updates the moment a message is stored, and makes
the mailer truly independent: it reaches the API only over HTTP, so it can be
moved to another host. The cost is one internal HTTP hop per message.

The mailer keeps its **own** database (`ingest_jobs`) and spool so that mail
keeps being accepted and queued while the API restarts. This was verified in
Phase 2: the mailer starts before the API, reports it unreachable and
reconnects automatically.

## Internal communication

- Separate listener (`:8081`) on the `core` Docker network only; not published
  and not routed by Caddy (verified by `deploy/scripts/smoke.sh`).
- Every request carries `Authorization: Bearer <token>` (Docker secret,
  compared in constant time over SHA-256 digests), `X-Tempora-Service` and
  `X-Tempora-Contract`. Wrong token → 401; unsupported contract → 426.
- Contract types live in `internal/contract`. Additive changes keep the
  version; breaking changes bump it and the API serves both during rollout.
- Endpoints: `GET /internal/v1/health`, `GET /internal/v1/domains/{name}`,
  `GET /internal/v1/recipients/{address}` (404 = cannot receive) and
  `POST /internal/v1/messages` (multipart: a `metadata` JSON part, then one
  `attachment` part per declared attachment, in order). Ingest replies:
  201 stored, 200 duplicate, 422 `mailbox_inactive`, 413 `too_large`,
  400 `invalid_message`.
- The one call in the other direction is monitoring: the API reads the
  mailer's `GET /internal/v1/status` on `:8082` (queue, traffic counters,
  SMTP probe, recent warnings), with the same token and headers. Both
  services also serve `GET /internal/v1/metrics` (Prometheus text) behind
  the token. The mailer still never depends on the API for anything but
  recipient checks and ingest.
- The internal traffic stays on Docker networks of one host and is not
  encrypted. Running the mailer on another host is possible because it
  reaches the API only over HTTP, but it is not packaged or tested; it
  would need TLS (ideally mutual TLS) between the hosts in addition to the
  service token.

## Networks and exposure

| Network | Members | Internet egress |
|---|---|---|
| `edge` | web, postfix | yes (ACME, published ports) |
| `egress` | api | yes, outbound only (DNS for domain health checks) |
| `app` | web, api | no |
| `core` | api, mailer | no |
| `mail` | postfix, mailer | no |

Published ports: 80/443 (web), 25 (postfix). Nothing else.

## Code boundaries

```
internal/platform  ← shared infrastructure (no business logic, imports no component)
internal/contract  ← shared internal API types
internal/api       ← Component B (may not import internal/mailer)
internal/mailer    ← Component C (may not import internal/api)
```

Enforced by `depguard` rules in `.golangci.yml` (production code; tests may
import across boundaries to run cross-component integration tests).

## Domain management (implemented in Phase 4)

```mermaid
flowchart LR
  CLI["tempora-api domains …<br/>(admin CLI)"] --> Admin["domain.Admin"]
  Admin --> Audit[(audit events)]
  Admin --> DB[(email_domains)]
  Settings["settings.Service<br/>env defaults + DB overrides"] --> Pick
  Worker["domainhealth.Worker<br/>every 15m"] -->|MX / A / AAAA| DNS((DNS))
  Worker --> DB
  API["POST /addresses"] --> Pick["domain.Service.Pick"]
  Pick --> DB
```

- **One selection path.** Every new mailbox goes through `domain.Service.Pick`.
  It never returns a disabled, non-receiving or failing domain. Within the
  eligible set it prefers healthy over degraded, then applies the
  configured strategy.
- **Configuration is data.** Domains and selection settings live in the
  database and are read on every use. The admin CLI (a separate process)
  changes them and the running server picks up the change on the next
  request, with no restart and no cache to invalidate.
- **Health** is checked from DNS (MX → this server; MX host → expected
  IPs). Temporary DNS errors degrade but never fail a domain. SPF/DMARC
  are reported for information only.
- **Audit.** Every administrative change writes an audit event.
- **No public exposure.** The public API lists only eligible, selectable
  domain names. Health and infrastructure details are admin-only.

## Persistence

- SQLite in WAL mode, `foreign_keys=ON`, `synchronous=NORMAL`, `busy_timeout`.
- Writer pool limited to one connection with `BEGIN IMMEDIATE`; separate
  read-only pool (`query_only`) for concurrent reads.
- Migrations: embedded SQL run by goose's instance-based provider.
- Portability rules for PostgreSQL readiness: TEXT random IDs (never exposed
  sequential integers), INTEGER epoch-milliseconds timestamps (→ BIGINT),
  STRICT tables, no FTS5, all SQL confined to store packages.

## Email flow (implemented in Phase 5)

```mermaid
sequenceDiagram
  participant S as Sender
  participant P as Postfix
  participant M as tempora-mailer
  participant A as tempora-api
  S->>P: RCPT TO
  P->>M: socketmap (domains, recipients)
  M->>A: GET /internal/v1/recipients/{addr}
  A-->>M: active / unknown
  M-->>P: OK, NOTFOUND (550 5.1.1) or TEMP (451)
  P->>M: policy (declared SIZE vs domain limit)
  S->>P: DATA
  P->>M: policy at end of data (actual size)
  P->>M: LMTP
  M->>M: stream to spool, fsync, one job per recipient
  M-->>P: 250 (only after durable write)
  M->>M: worker: parse MIME (bounded)
  M->>A: POST /internal/v1/messages (multipart, ingest_key = sha256)
  A->>A: tx insert, UNIQUE(address_id, ingest_key)
```

Delivery guarantees, limits, failure handling and operator recovery are in
[EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md).

## Mailbox authorization (implemented in Phase 3)

```mermaid
sequenceDiagram
  participant B as Browser
  participant A as tempora-api
  participant D as core DB
  B->>A: POST /api/v1/addresses (X-Tempora-Request: 1)
  A->>A: pick eligible domain, random local part, random id, 256-bit token
  A->>D: INSERT address + HMAC(key, id‖token) (one tx)
  A-->>B: 201 {id, address, expires_at} + Set-Cookie __Host-tm_<id>=<token>
  B->>A: GET /api/v1/messages/{mid} (cookie)
  A->>D: owner = mailbox of mid
  A->>D: load mailbox + credential hash
  A->>A: constant-time compare, status and expiry check
  A->>D: SELECT … WHERE id = mid AND address_id = owner
  A-->>B: 200, or an identical 404 for any failure
```

- The public address and mailbox ID are separate from the 256-bit access
  token. Only `HMAC-SHA256(key[version], id ‖ 0x00 ‖ token)` is stored, and
  the key can be rotated.
- The token is delivered only in a `__Host-tm_<id>` cookie (HttpOnly,
  Secure, SameSite=Strict, Path=/, no Domain). It never appears in bodies,
  URLs or logs.
- Unknown IDs, wrong tokens and deleted mailboxes all return the same 404.
  Only the token holder learns that a mailbox expired (410).
- Every store query is additionally scoped by mailbox ID, so a bug in the
  HTTP layer cannot expose another mailbox's data. Mutation tests confirmed
  the test suite catches removal of each authorization check.
- CSRF: SameSite=Strict, plus a required `X-Tempora-Request` header, plus
  Origin and `Sec-Fetch-Site` checks on unsafe methods.
- Abuse: per-client token buckets for creation, general API use and
  authorization failures, keyed by an HMAC of the IPv4 address or IPv6 /64;
  a per-browser active-mailbox cap; and an emergency generation switch.

## Web application (implemented in Phase 6)

A React single-page app served as static files by Caddy, with no runtime
third-party requests (fonts are self-hosted, no analytics). It holds no
mailbox credentials: the per-mailbox HttpOnly cookies are sent by the browser,
and the app learns which mailboxes it has from `GET /addresses`. Session
storage keeps only the selected mailbox id, and local storage only the theme
choice. A small external `/theme.js` applies the theme before first paint
because the CSP forbids inline scripts.

Live updates use one Server-Sent Events stream per browser:

```mermaid
sequenceDiagram
  participant B as Browser
  participant A as tempora-api (events broker)
  participant M as tempora-mailer
  B->>A: GET /api/v1/events (cookies)
  A-->>B: ready {address_ids}
  M->>A: POST /internal/v1/messages
  A-->>B: message {address_id, message_id}
  B->>A: GET /api/v1/inbox/{id}
```

- The broker is in memory (no extra infrastructure); delivery is best effort.
  Each subscriber has a small buffer, and a slow client drops events rather
  than blocking ingest. The client resyncs on reconnect, so a lost event only
  delays an update.
- Limits: 2 000 streams server-wide, 6 per client key, 20 mailboxes per
  stream. Streams are closed on shutdown and at the earliest mailbox expiry.
- Client (`web/src/lib/live.ts`): SSE first, with adaptive fallback to
  15-second polling after repeated failures or a `429`, retrying SSE every
  2 minutes. Hidden tabs disconnect after 30 s, offline devices disconnect
  immediately, and both resync when they return.

## Preview isolation (implemented in Phase 7)

Email HTML is sanitised server-side and served from a **separate origin**
(a different host; a separate registrable domain is recommended) that never
receives cookies. Access uses single-use tickets scoped to one message, valid
for 60 seconds. The document is rendered in an iframe sandboxed without
`allow-scripts` or `allow-same-origin`, under a `default-src 'none'` CSP that
also carries the `sandbox` directive. Plain text is the default view, and
remote images stay off until the user opts in. The API serves previews on a
dedicated listener (`:8082`) that shares no routes with the public or internal
APIs. Full details are in [EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md).

## Administration and monitoring (implemented in Phase 8)

- **Accounts and sessions** (`internal/api/admin`): administrators are
  created with the CLI only (no sign-up). Passwords use argon2id, MFA is
  optional TOTP with secrets sealed by AES-GCM under `TEMPORA_ADMIN_KEY`,
  and accounts lock out after repeated failures. Server-side sessions are
  stored as SHA-256 of the cookie token, with idle and absolute timeouts.
  There are two roles: `admin` (changes) and `viewer` (read-only).
- **Admin API** (`/api/v1/admin/*`, `internal/api/httpapi/admin.go`): every
  request passes the network allowlist (else `404`), the session check and
  the role check. It reuses the existing services (domains, settings, audit,
  backups), so the CLI and the console can never disagree. Changes are
  audited with the administrator's name.
- **Runtime settings** (`internal/api/settings`): mailbox lifetimes,
  extensions, the per-browser limit and the generation switch live in
  `system_settings` over environment defaults, and the mailbox service
  reads them on every use, so changes apply without a restart.
- **Monitoring** (`internal/api/monitor`): one read-only snapshot built
  from database counts, connection-pool stats, `statfs`, the retention and
  backup state, in-process HTTP metrics (`internal/platform/metrics`,
  fixed-size rolling windows, no external dependency), and the mailer's
  status. A failing source is reported in the snapshot instead of failing
  it.
- **Alerts** (`internal/api/alerts`): rules over the snapshot, evaluated
  on an interval. Transitions are logged and optionally posted to a
  webhook, and active alerts and history are kept in memory.
- **Recent logs** (`internal/platform/logring`): each service keeps its
  last warnings and errors in a ring buffer wrapped around its `slog`
  handler. Log records are already free of sensitive data, so the ring adds
  no new exposure.
- **Backups** (`internal/api/backup`): `VACUUM INTO` snapshots on a
  schedule and on demand, with atomic rename and pruning.
- **Console** (`web/src/admin`): a separate lazily loaded chunk at
  `/admin`, so the public bundle doesn't grow.

Details: [ADMIN_MANUAL.md](ADMIN_MANUAL.md), [MONITORING.md](MONITORING.md).
