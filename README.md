# Tempora

Tempora is a privacy-first disposable email platform: visit the site, get an
instant temporary address, and receive genuine email in a live inbox that
expires automatically.

> **Status: under active development (Phase 7 of 13 complete).**
> The secure mailbox API, real email reception, the public web app and
> isolated HTML email previews are in place. Administration, hardening and
> production deployment are still to come. See
> [CHECKLIST.md](CHECKLIST.md) for exactly what is implemented and verified.

## Architecture at a glance

Tempora is three independently deployable components:

| Component | Path | Role |
|---|---|---|
| **A — Frontend** | `web/` | React + TypeScript + Vite + Tailwind, served by Caddy |
| **B — Core backend** | `cmd/tempora-api`, `internal/api` | Go modular monolith; sole owner of the database; public REST API and internal API |
| **C — Email engine** | `deploy/postfix`, `cmd/tempora-mailer`, `internal/mailer` | Postfix SMTP edge + Go processing engine with its own durable queue |

The components share only `internal/contract` (the versioned internal API)
and `internal/platform` (infrastructure helpers). Import boundaries are
enforced by `depguard` in CI. Details: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Quick start (local, Docker)

Requirements: Docker with Compose v2, GNU Make.

```sh
make setup          # creates .env from .env.example, generates ./secrets, installs web deps
make up             # builds and starts web, api, mailer, postfix (PROFILE=2gb by default)
make ps             # all four services should report "healthy"
make smoke          # probes the running stack
```

Create the first administrator, then sign in at `/admin`:

```sh
make admin ARGS="users add alice --role=admin"   # prints a generated password once
```

Upgrading an existing checkout: run `make secrets` once to add
`secrets/admin_key` (existing secrets are kept).

Defaults publish ports 80, 443 and 25. To avoid clashes locally, set e.g.
`TEMPORA_HTTP_PORT=8088` and `TEMPORA_SMTP_PORT=2525` in `.env`, then run
`TEMPORA_HTTP_PORT=8088 TEMPORA_SMTP_PORT=2525 make smoke`.

## Local development without Docker

Requirements: Go (the toolchain in `go.mod` is fetched automatically), Node 22+.

```sh
make secrets
make dev-api        # terminal 1 — public :8080, internal :8081
make dev-mailer     # terminal 2 — health/status :8082
make dev-web        # terminal 3 — http://localhost:5173 (proxies /api to :8080)
```

## Quality gates

```sh
make fmt-check lint test vuln build
```

CI (`.github/workflows/ci.yml`) runs formatting, linting, race-enabled tests,
`govulncheck`, `npm audit`, secret scanning, image builds and Trivy scans.

## Documentation

| Document | Contents |
|---|---|
| [ARCHITECTURE.md](docs/ARCHITECTURE.md) | Components, networks, boundaries, security model |
| [API_REFERENCE.md](docs/API_REFERENCE.md) | Public and administration API (spec: [api/openapi.yaml](api/openapi.yaml)) |
| [DATABASE.md](docs/DATABASE.md) | Schema, indexes, retention |
| [EMAIL_PIPELINE.md](docs/EMAIL_PIPELINE.md) | Receiving mail: guarantees, limits, queue operations, recovery |
| [SECURITY.md](docs/SECURITY.md) | Threat model, controls, privacy, secure deployment checklist, security tooling |
| [SECURITY_REVIEW.md](docs/SECURITY_REVIEW.md) | Phase 9 security review: classified findings, fixes, tool results |
| [TESTING.md](docs/TESTING.md) | Test layers and how to run unit, end-to-end and load tests |
| [TEST_REPORT.md](docs/TEST_REPORT.md) | Phase 10 results: end-to-end, security, recovery and load measurements |
| [BENCHMARKS.md](docs/BENCHMARKS.md) | Phase 11 measurements per deployment profile (1gb, 2gb, 4gb), optimisations and profile sizing |
| [POSTGRESQL_MIGRATION.md](docs/POSTGRESQL_MIGRATION.md) | What is verified about PostgreSQL compatibility (not supported today) and the migration procedure |
| [EMAIL_PREVIEW_SECURITY.md](docs/EMAIL_PREVIEW_SECURITY.md) | HTML email isolation: preview origin, tickets, sanitiser, CSP, sandbox |
| [ADMIN_MANUAL.md](docs/ADMIN_MANUAL.md) | Administrator accounts, MFA, the `/admin` console, runtime settings, emergency procedures |
| [MONITORING.md](docs/MONITORING.md) | Metrics, alerts and webhook, Prometheus endpoints, backups and restore |
| [DOMAINS.md](docs/DOMAINS.md) | Managing receiving domains, rotation, health |
| [DNS_SETUP.md](docs/DNS_SETUP.md) | DNS records per domain; inbound vs outbound requirements |
| [ENVIRONMENT_VARIABLES.md](docs/ENVIRONMENT_VARIABLES.md) | Every configuration option |
| [CHECKLIST.md](CHECKLIST.md) | Implementation progress |

## Repository layout

```
cmd/                 service entrypoints (tempora-api, tempora-mailer)
internal/api/        Component B (httpapi, domain, mailbox, store, admincli, …)
internal/mailer/     Component C Go engine (apiclient, queue, …)
internal/contract/   versioned internal API between B and C
internal/platform/   config, logging, HTTP, SQLite, service auth
web/                 Component A
deploy/              Caddy, Postfix, resource profiles, scripts
docs/                documentation
```

## License

To be decided by the project owner.
