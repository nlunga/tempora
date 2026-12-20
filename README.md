# Tempora

Tempora is a privacy-first disposable email platform: visit the site, get an
instant temporary address, and receive genuine email in a live inbox that
expires automatically.

> **Status: all 13 phases complete.** Mailboxes, real email reception on
> multiple domains, the web app, isolated HTML previews, administration and
> monitoring, security hardening, tests, benchmarks and documentation are in
> place. It has not yet been deployed to a public server. See
> [CHECKLIST.md](CHECKLIST.md) for exactly what is implemented and verified,
> and the [production readiness report](docs/PRODUCTION_READINESS.md) for
> the infrastructure steps that remain.

![The Tempora inbox](docs/screenshots/04-inbox.png)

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

## Server setup (Linux)

On a fresh Ubuntu or Debian server, `setup.sh` checks the requirements,
installs what is missing (Docker, Compose, git, make, …), prepares the
project in `/opt/tempora` and starts it once `.env` is configured:

```sh
git clone https://github.com/nlunga/tempora.git /opt/tempora
cd /opt/tempora
sudo ./setup.sh --check       # report only
sudo ./setup.sh               # install, prepare, start when ready
```

Details: [INSTALLATION.md](docs/INSTALLATION.md#automated-server-setup).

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

Upgrading an existing checkout: run `make secrets` once; it adds any
secret file a newer version needs and keeps existing ones (see
[CHANGELOG.md](CHANGELOG.md)).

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

Start at the [documentation index](docs/README.md); a running site also
serves all of it at `/docs`. The most used:

| Document | For |
|---|---|
| [INSTALLATION.md](docs/INSTALLATION.md) | Trying it locally, installing on a server |
| [DEPLOYMENT.md](docs/DEPLOYMENT.md) | A complete production deployment on a VPS |
| [USER_MANUAL.md](docs/USER_MANUAL.md) | Using the site |
| [ADMIN_MANUAL.md](docs/ADMIN_MANUAL.md) | Running it day to day |
| [TROUBLESHOOTING.md](docs/TROUBLESHOOTING.md) | When something goes wrong |
| [ARCHITECTURE.md](docs/ARCHITECTURE.md) and [diagrams](docs/diagrams/README.md) | How it works |
| [CHANGELOG.md](CHANGELOG.md) | What changed, and upgrade steps |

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
