# Phase 10 test report

Date of the runs: 2026-12-19. Every number below comes from a run on that
day; the raw data is in [`test-evidence/phase-10/`](test-evidence/phase-10/).
How to run each suite is described in [TESTING.md](TESTING.md).

**Test environment.** One laptop: Apple Silicon (arm64), Docker 28.0.4
with 11 CPUs and 7.7 GiB of memory available to containers. The stack
ran with the **2 GB deployment profile** (`deploy/profiles/2gb.env`:
memory limits api 256 MiB, mailer 192 MiB, web 128 MiB, Postfix 128 MiB;
2 mailer workers). The load generators ran on the same machine. Results
show what this build sustains on that machine; they are not a
measurement of a production server, whose CPU, disk and network will
differ.

## Summary

| Suite | Result |
|---|---|
| Go unit and integration tests (`go test -race ./...`) | All pass. Statement coverage of `internal/...`: **82.8 %** (81.6 % before this phase) |
| Frontend unit tests (Vitest) | **41 / 41** pass (coverage not measured: the coverage plugin is not installed) |
| End-to-end tests (Playwright, real SMTP, Chromium) | **20 / 20** pass, 0 flaky, 0 skipped (5.5 min) |
| Stack smoke and security checks (`smoke.sh`) | 20 / 20 (Phase 9; also run in CI) |
| Load: SMTP throughput | 1,000 messages with attachments accepted in 2.29 s (**436 msg/s**), all stored after 3.61 s (**277 msg/s**), 0 errors, 0 duplicates |
| Load: HTTP (2 min, mixed) | **21,007 requests, 174 req/s, 0 % errors, p95 9.0 ms** |
| Queue growth and crash recovery | 600 messages, mailer killed with SIGKILL mid-run: **all 600 stored exactly once after 30.0 s** |
| Cleanup under load | 925 mailboxes expired and 1,000 attachment files removed while traffic continued: 0 errors, p95 7.5 ms |
| Static checks | go vet, golangci-lint (0 issues), govulncheck (no vulnerabilities), `tsc`, npm audit (0), gitleaks (no leaks) |

Three defects were found and fixed (below). None was in the request
path; two affected how quickly mail recovers after the mailer restarts.

## Defects found and fixed

| # | Severity | Found by | Defect | Fix | Verified |
|---|---|---|---|---|---|
| T-1 | Medium | Load phase C | After the mailer was killed, jobs it had claimed stayed locked until their 5-minute lease expired, delaying that mail by up to 5 minutes (one run: last message stored after **301 s**). | At startup the mailer returns *every* in-progress job to the queue (`queue.RecoverInterrupted`): only one mailer process uses a queue database, so such jobs belong to the dead process. Lease expiry still covers a stuck worker in a running process. | Unit test fails with the old behaviour and passes with the fix; three repeated runs: 19.7 s, 20.2 s, 20.5 s; final full run: 30.0 s, with the mailer logging `recovered interrupted jobs` |
| T-2 | Medium | Load phase C | Messages Postfix was handing to the mailer when it died were deferred and retried only after Postfix's internet-scale defaults (5-minute backoff and queue scan): last message stored after **464 s**. | `queue_run_delay = 15s`, `minimal_backoff_time = 15s`, `maximal_backoff_time = 5m` in `deploy/postfix/main.cf`. The only delivery is the local LMTP hand-off, so fast retries cost nothing. | Postfix logs show the deferred messages delivered 18–28 s after the kill instead of 8 min |
| T-3 | Low | Writing the load harness | 25 documented settings (API rate limit, failed-auth limit, trusted proxies, alert thresholds, retention interval, admin session timeouts, mailer retention and limits, shutdown grace) were not passed through `docker-compose.yml`, so `.env` values for them were silently ignored. | Passed through as `${VAR:-}`; an empty value means the built-in default, so defaults are not duplicated. | `docker compose config` validates; the load stack sets `TEMPORA_RATE_API_PER_MINUTE` through it |

Also added while testing: `TEMPORA_SMTP_LIMIT_EXCEPTIONS`, which exempts
listed networks from Postfix's per-client connection limits (needed
because one load generator otherwise hits the 30-connections-a-minute
limit, which is the protection working as intended). Its input check
first accepted `; rm -rf /`; that was caught by a container test before
commit and fixed. The value was always quoted and never run by a shell.

## End-to-end tests

Real messages were delivered over SMTP to an isolated stack and checked
in Chromium (desktop) and a Pixel 7 viewport. All 20 passed in the final
run ([`e2e-results.json`](test-evidence/phase-10/e2e-results.json)).

| Brief item | Test |
|---|---|
| 1 Homepage loads | `home` › homepage loads with a generated address |
| 2, 12 Address generation, new address | `home` › new address with a chosen domain; `expiry` › new address after expiry |
| 3 Address copying | `home` › copy puts the address on the clipboard (reads the clipboard back) |
| 4 Domain selection | `home` › new address with a chosen domain; `mail` › delivery on every domain |
| 5, 6 Real email received, inbox updates | `mail` › arrives live without a refresh |
| 7, 8 Message opens, HTML safely displayed | `mail` › script, event handler, form and tracking image absent from the preview; no message posted to the parent; title unchanged |
| 9 Preview origin isolated | `mail` › iframe served from the preview origin, sandbox without `allow-scripts` or `allow-same-origin`, ticket single use |
| 10 Attachment downloads | `mail` › downloaded bytes equal the sent attachment |
| 11 Message deletion | `mail` › single delete and select-all delete |
| 13, 14 Expiration, expired access denied | `expiry` › page shows the expiry by itself at 5 min; address, inbox and message requests are refused; SMTP refuses mail to the expired address |
| 15 Cross-mailbox access denied | `access` › a second browser gets 401/403/404 for address, inbox, message, attachment, delete and preview; nothing leaks in the body |
| 16 Rate limiting | `serial` › 429 with `Retry-After` after the burst, and the page shows the message |
| 17 Mobile | `mobile` › no horizontal scroll, menu, read and back |
| 18 Dark mode | `home` › switches and persists across reload |
| 19 Error states | `home` › API failure shows the error and recovers on retry |
| 20 Admin shows real data | `serial` › overview numbers equal the admin API and move by exactly the activity the test causes |
| 21 Domain health and disable controls | `serial` › disabling removes the domain from visitors and new addresses; enabling restores it |

Also covered: mail during a core API outage is answered with a temporary
4xx (the sender retries) and arrives after the API returns; credentials
are not kept in localStorage or sessionStorage; forged cookies are
ignored.

## Security regression tests

| Brief item | Where |
|---|---|
| Unauthorised and cross-mailbox access | `access.spec.ts`; Go `httpapi` ownership tests |
| Invalid and expired credentials | `access.spec.ts` (forged cookie), `expiry.spec.ts`; Go `mailbox` tests |
| Malformed email | `smtp-security.spec.ts` (unterminated multipart, unknown charset and encoding, NUL bytes); Go `parse` tests |
| Oversized payloads | `smtp-security.spec.ts` (11 MiB message refused with a permanent size error); Go limits tests |
| Dangerous HTML and attachments | `mail.spec.ts`; Go `htmltext` and `preview` sanitiser tests; runnable-attachment warning (web unit test) |
| Preview origin isolation | `mail.spec.ts`; Go `preview` tests |
| Injection and path traversal | Go `security_test.go`; traversal filename in `smtp-security.spec.ts` |
| Rate-limit bypass | Go `TestIPv6PrefixRotationDoesNotBypassCreateLimit`; `serial.spec.ts` |
| Resource exhaustion | Go bounded-reader tests (socketmap, policy), limiter table limits |
| SMTP relay restrictions | `smoke.sh` (relay refused, unknown recipient, VRFY off) |
| Internal service authorisation | Go `svcauth` and internal API tests |

## Multi-domain tests

The end-to-end stack serves two domains. Mail to an address on each
domain was delivered to the right inbox only; the same local part on the
other domain was refused with 550. Disabling a domain removed it from the
public list and from new addresses; re-enabling restored it. Go tests
cover domain selection strategies, rotation and health.

## Queue recovery tests

- **Go:** jobs claimed by a crashed process are recovered at pool start
  even with a live lease (`TestRunRecoversInterruptedJobsAndWakesOnNotify`,
  `TestRecoverInterruptedIgnoresLeases`); lease expiry, retries with
  backoff, give-up and idempotent redelivery have their own tests.
- **Stack, mailer killed (load phase C):** 600 messages from 30 senders;
  the mailer was killed with SIGKILL after 300 were accepted and
  restarted. Senders saw 32 temporary failures and retried; Postfix
  deferred 363 messages it was handing over and delivered them 28 s
  later; the mailer
  recovered 2 claimed jobs at startup. All 600 were stored once, 30.0 s
  after the first was sent. Before fixes T-1 and T-2 the same test took
  301 s and 464 s.
- **Stack, core API stopped (`serial.spec.ts`):** mail is refused with a
  temporary 4xx while the API is down and delivered once it is back.

## Load tests

Final run `20261219T171503Z`, all phases on the same stack.

### A: SMTP throughput

1,000 messages, each with a 16 KiB attachment, from 20 concurrent senders
to 50 mailboxes ([`smtp-throughput.json`](test-evidence/phase-10/load/smtp-throughput.json)).

| Metric | Value |
|---|---|
| Accepted by Postfix | 1,000 / 1,000 in 2.29 s (436 msg/s) |
| SMTP transaction time | average 45.5 ms, p95 79.5 ms |
| All stored and visible through the API | 3.61 s after the first message (277 msg/s end to end) |
| Errors, duplicates, missing | 0, 0, 0 |
| Peak mailer queue depth | 614 queued (2 workers), drained by the end |

### B: HTTP load

Two minutes: 20 visitors/s (page, script bundle, domain list, address
list), 5 new addresses/s, 100 open inboxes refreshing every 2 s, and 20
message reads with attachment downloads per second
([`k6-http.json`](test-evidence/phase-10/load/k6-http.json)).

| Scenario | Avg | Median | p95 | Max |
|---|---|---|---|---|
| Visitors | 2.4 ms | 1.7 ms | 6.2 ms | 28.1 ms |
| Address creation | 4.9 ms | 4.8 ms | 8.0 ms | 61.8 ms |
| Inbox refresh | 5.8 ms | 4.0 ms | 16.2 ms | 63.1 ms |
| Message and attachment reads | 3.6 ms | 3.5 ms | 6.1 ms | 56.8 ms |
| **All requests** | **3.7 ms** | **2.8 ms** | **9.0 ms** | **63.1 ms** |

21,007 requests (174 req/s), 0 failed, 16,204 checks passed, 0 failed;
840 MB transferred. Every scenario met its threshold (p95 < 500 ms,
errors < 1 %).

### C: queue growth and recovery

See *Queue recovery tests* above ([`queue-recovery.json`](test-evidence/phase-10/load/queue-recovery.json)).
The SMTP p95 of 1.03 s in this phase is the senders' retry pause while
the mailer was down.

### D: cleanup under load

Traffic (10 visitors/s, 2 new addresses/s) ran for 12 minutes while the
mailboxes from phases A and B reached their 10-minute lifetime
([`k6-cleanup.json`](test-evidence/phase-10/load/k6-cleanup.json),
[`retention-sweeps.log`](test-evidence/phase-10/load/retention-sweeps.log)).

| Metric | Value |
|---|---|
| Mailboxes expired by the retention worker | 925 over five one-minute sweeps (269, 300, 116, 120, 120) |
| Attachment files removed by the orphan sweep | 1,000 |
| Requests during the sweeps | 31,291, 0 failed, p95 7.5 ms, max 55 ms |

### Resources

Peak and average from `docker stats`, sampled every 2 seconds. Phase A
lasted 4 s, so it has one sample.

| Phase | api | mailer | Postfix | web |
|---|---|---|---|---|
| A SMTP | CPU 54 %, 51 MiB | CPU 173 %, 21 MiB | CPU 284 %, 66 MiB | idle, 14 MiB |
| B HTTP | CPU peak 29 % (avg 13 %), 51 MiB | 22 MiB | 78 MiB | CPU peak 17 % (avg 12 %), 39 MiB |
| C recovery | peak 19 %, 51 MiB | 17 MiB | peak 85 %, **105 MiB** | 38 MiB |
| D cleanup | peak 5 %, 57 MiB | 20 MiB | **104 MiB** | 45 MiB |

CPU percentages are of one core. The Go services stayed far below their
memory limits (api 57 of 256 MiB, mailer 22 of 192 MiB).

### Database

SQLite in WAL mode with a single writer. The core database was 7.1 MB
after the run. Database work is part of every timing above: address
creation (write), inbox refresh (indexed read) and ingest (write with
attachments) stayed under 10 ms at p95 at these rates, and the retention
worker deleted up to 300 mailboxes a minute without affecting request
latency. Writer lock waits are reported on the admin overview; they were
not sampled by the load harness.

## Observations not fixed in this phase

- **Postfix memory.** Postfix peaked at 105 MiB of its 128 MiB limit in
  the 2 GB profile under the queue-recovery load. Below the limit, but
  with little headroom. To be reviewed in Phase 11 (optimisation).
- **Mailbox key rotation** (`TEMPORA_MAILBOX_PREVIOUS_KEY*`,
  `TEMPORA_MAILBOX_KEY_VERSION`) is not wired into `docker-compose.yml`;
  rotating the key under Compose needs a manual secret. Documented in
  ENVIRONMENT_VARIABLES.md; to be addressed with deployment documentation
  in Phase 12.
- **Frontend coverage** is not measured.
- **Load source.** All load came from one host, so the per-client limits
  were raised for the load stack; behaviour with many real clients
  depends on those limits, which the Go and end-to-end suites test
  separately.
