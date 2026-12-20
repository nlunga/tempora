# Contributing

How the code is organised, how to work on it, and what a change needs
before it is merged.

## Layout and boundaries

```
cmd/tempora-api, cmd/tempora-mailer   service entry points
internal/api/        Component B: core backend (HTTP, mailboxes, domains, admin, monitoring, store)
internal/mailer/     Component C: email engine (SMTP gate, LMTP, queue, MIME parsing)
internal/contract/   versioned internal API types shared by B and C
internal/platform/   infrastructure helpers (config, logging, HTTP, SQLite, service auth)
web/                 Component A: React + TypeScript + Vite + Tailwind frontend
deploy/              Caddy, Postfix, profiles, scripts
tests/e2e, tests/load, tests/postgres   end-to-end, load and PostgreSQL checks
docs/                documentation
```

The rules that keep the three components independent
([ARCHITECTURE.md](ARCHITECTURE.md#code-boundaries)):

- `internal/api` must not import `internal/mailer`, and the other way
  round. They talk only through `internal/contract` over HTTP. `depguard`
  in `.golangci.yml` enforces this for production code.
- `internal/platform` contains no business logic and imports no component.
- Only the API touches the core database; only the mailer touches the queue
  database. All SQL lives in the store packages.
- The frontend talks only to the public API.

## Setting up

Requirements: Go (the toolchain in `go.mod` is fetched automatically),
Node.js 22+, Docker with Compose v2, GNU Make.

```sh
make setup          # .env from the example, ./secrets, frontend dependencies
make up             # full stack in Docker
```

Or run the services directly while developing:

```sh
make dev-api        # :8080 public, :8081 internal
make dev-mailer     # :8082 status
make dev-web        # http://localhost:5173, proxies /api to :8080
```

## Before you push

```sh
make fmt-check lint test vuln build
```

| Gate | What it runs |
|---|---|
| `fmt-check` | `gofmt`; also keep imports grouped as `goimports -local github.com/nlunga/tempora` produces |
| `lint` | golangci-lint (gosec, errorlint, noctx, bodyclose, sqlclosecheck, depguard, …) and oxlint |
| `test` | `go test -race -count=1 ./...` and Vitest |
| `vuln` | govulncheck and `npm audit --omit=dev` |
| `build` | Go binaries and the frontend production build (TypeScript strict) |

Changes to the UI, the HTTP API, mail handling or the deployment should
also pass the end-to-end suite on a built stack:

```sh
make images && make e2e
```

CI (`.github/workflows/ci.yml`) runs all of the above plus gitleaks,
container builds, Trivy image and configuration scans, the OWASP ZAP
baseline and the smoke test. Every job must pass.

## Writing changes

- **Tests with the change.** New behaviour needs tests at the lowest layer
  that can show it works; bugs get a test that fails without the fix.
  [TESTING.md](TESTING.md) describes the layers.
- **Security-relevant code** (authorization, CSRF, rate limits, parsing,
  sanitising, file handling) needs a regression test for the attack it
  prevents. Mailbox access must keep returning the same `404` for "not
  found" and "not yours".
- **Public API changes** go into `api/openapi.yaml`; a test fails if a
  route is undocumented.
- **Internal contract changes**: additive changes keep the version;
  breaking ones bump `contract.Version` and the API serves both during a
  rollout.
- **Database changes** are new numbered migrations with a working `Down`
  ([DATABASE.md](DATABASE.md#migrations)).
- **Configuration**: new variables are validated at startup, passed
  through `docker-compose.yml`, and documented in
  [ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md).
- **Privacy**: never log message content, mailbox tokens, cookies, email
  addresses or client IPs. Mailbox credentials never go into URLs,
  analytics, referrers or `localStorage`.
- **No secrets in the repository.** `.env` and `secrets/` are ignored;
  gitleaks runs in CI.
- **Documentation** changes with the code. If a screenshot changes,
  regenerate them all: `sh tests/e2e/docs/capture.sh` (needs built images;
  about 8 minutes, most of it waiting for a test mailbox to expire).
  Diagrams are Mermaid blocks in the Markdown. After adding or editing
  one, run `npm run docs:diagrams` in `web/` (needs Docker): it renders
  the SVGs the site uses into `docs/diagrams/rendered/` and removes stale
  ones. Commit them with the change.
- **The site serves `docs/` at `/docs`.** The web build renders the
  Markdown (`web/build/docs.ts`) and fails on a broken link or anchor, a
  missing image, or a diagram without its SVG, so `npm run build` is also
  the documentation link check. Raw HTML in Markdown is shown as text.
  Navigation follows the sections of [docs/README.md](README.md).

## Branches and commits

- `main` receives releases; `develop` integrates finished work.
- Work on a `feature/…` or `fix/…` branch from `develop`, and merge back
  with `--no-ff` after CI passes.
- Commit messages follow Conventional Commits
  (`feat(api): …`, `fix(web): …`, `docs: …`, `test(e2e): …`), with a body
  explaining why when it isn't obvious.
- Keep commits focused: each should build and pass tests on its own.

## Reporting issues

Bugs and feature requests go in GitHub issues. Report security
vulnerabilities privately to the maintainers, not in a public issue.
