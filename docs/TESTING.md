# Testing

Tempora has five layers of tests. All of them run in CI on every push;
the load tests run on demand because they take about 20 minutes. Results
from the Phase 10 run are in [TEST_REPORT.md](TEST_REPORT.md).

| Layer | Where | Run with | Needs |
|---|---|---|---|
| Go unit and integration tests | `internal/**/*_test.go` | `make test` | Go |
| Frontend unit tests | `web/src/**/*.test.ts(x)` | `make test` | Node |
| Stack smoke and security checks | `deploy/scripts/smoke.sh` | `make smoke` (against a running stack) | Docker stack |
| End-to-end browser tests | `tests/e2e` (Playwright) | `make e2e` | Docker, Node, built images |
| Load, throughput and recovery | `tests/load` (k6 and `smtpload`) | `make load` | Docker, Go |

The DAST scan (OWASP ZAP baseline) and container and configuration scans
(Trivy) are described in [SECURITY.md](SECURITY.md#security-tooling).

## Go tests

`make test` runs `go test -race ./...`. Integration tests use real SQLite
databases in temporary directories and real HTTP servers
(`httptest`); nothing is mocked below the HTTP boundary except the clock
and, in mailer tests, the core API client. Notable suites:

- `internal/api/httpapi`: every public, admin and internal endpoint,
  including ownership checks, CSRF, rate limits (also IPv6 prefix
  rotation), injection and path traversal (`security_test.go`).
- `internal/mailer/...`: SMTP gate (socketmap, policy), LMTP intake,
  spool, durable queue (leases, retries, crash recovery), MIME parsing
  limits and malformed input.
- `internal/e2e`: the mailer and core API wired together in one process.

## End-to-end tests

`tests/e2e/stack.sh up` starts an **isolated** copy of the stack (compose
project `tempora-e2e`, ports 8188/2625/8189, its own volumes and throwaway
secrets) from the images tagged `TEMPORA_VERSION` (default `dev`). It
never touches a development or production stack. `stack.sh down` deletes
it.

The tests deliver real mail over SMTP to that stack's Postfix and drive
Chromium through the UI:

| Spec | Covers |
|---|---|
| `home.spec.ts` | Homepage, address generation, copy, domain selection, reload without localStorage credentials, dark mode, API error state and recovery |
| `mail.spec.ts` | Live inbox update, plain-text and sanitised HTML views, preview origin isolation and sandbox, single-use preview tickets, attachment download, delete, search and bulk delete, delivery on every domain |
| `access.spec.ts` | Cross-mailbox access (read, list, delete, preview, attachment), CSRF, forged credentials |
| `smtp-security.spec.ts` | Oversized message refused at SMTP; malformed MIME, markup in sender names and traversal filenames handled safely |
| `expiry.spec.ts` | Expiry in real time (5-minute lifetime), expired access denied, SMTP refusal after expiry, new address afterwards |
| `mobile.spec.ts` | Pixel 7 viewport: no horizontal scroll, menu, read and back |
| `serial.spec.ts` | Run last, one at a time: admin sign-in, admin overview numbers match real activity, domain disable and enable, mail during a core API outage, address-creation rate limit |

```sh
make images      # or docker compose build
make e2e         # starts the isolated stack, runs everything, deletes the stack
```

To iterate: `cd tests/e2e && sh stack.sh up && npx playwright test specs/mail.spec.ts`.
Reports are written to `tests/e2e/playwright-report` (HTML) and
`tests/e2e/test-results/results.json`.

## Load tests

`make load` (`tests/load/run.sh`) starts another isolated stack
(`tempora-load`, ports 8288/2725) with the **2 GB deployment profile**
and runs four phases:

| Phase | What | Tool |
|---|---|---|
| A | 1,000 messages with 16 KiB attachments from 20 concurrent SMTP senders to 50 mailboxes; waits until every message is stored and checks none is duplicated | `smtpload` |
| B | 2 minutes of mixed HTTP load: 20 visitors/s, 5 new addresses/s, 100 open inboxes refreshing every 2 s, 20 message+attachment reads/s | k6 |
| C | 600 messages from 30 senders; the mailer is killed with SIGKILL half way and restarted; checks every message arrives exactly once | `smtpload` |
| D | Light traffic continues while the mailboxes from A and B expire and the retention worker deletes them and their files | k6 |

CPU and memory per container (`docker stats`) and the mailer queue depth
are sampled throughout. Results go to `tests/load/results/<timestamp>/`.

All traffic comes from one machine, so the load stack raises the
per-client limits that would otherwise stop it (address creation, API
requests, and Postfix's connection limits via
`TEMPORA_SMTP_LIMIT_EXCEPTIONS`). The limits themselves are tested by the
Go and end-to-end suites. Never point `smtpload` or the k6 script at a
production stack.

Useful variables: `PHASES="A B"` runs selected phases (B and D need A),
`KEEP_STACK=1` leaves the stack running, `LOAD_MAILBOX_LIFETIME` changes
the expiry used by phase D (default `10m`).
