# Benchmarks (Phase 11)

Measured on 19–20 December 2026. Every figure here comes from a run whose
raw output is under [`test-evidence/phase-11/`](test-evidence/phase-11/).
They describe one machine and one synthetic workload: use them to choose a
profile and to compare future changes, not as a capacity guarantee. The
1gb profile in particular is a constrained configuration.

## Test environment

| | |
|---|---|
| Host | Apple M3 Pro (11 cores), macOS 27.3 |
| Containers | Docker Desktop, Docker Engine 28.0.4, Linux VM with 11 CPUs and 7.7 GiB |
| Images | Built from this branch (`tempora/*:dev`, linux/arm64); IDs in each run's `images.json` |
| Load tools | k6 1.5.0 (`grafana/k6:1.5.0`), `tests/load/smtpload`, `tests/load/ssehold` |
| Isolation | The stack is pinned to its profile's CPUs (`docker update --cpuset-cpus`): 1gb → 1 CPU, 2gb → 2, 4gb → 4. k6 runs on 4 other CPUs. Memory limits come from `deploy/profiles/<profile>.env` |
| Command | `PROFILE=<1gb\|2gb\|4gb> sh tests/load/run.sh` (see [TESTING.md](TESTING.md)) |

**How this differs from a real server.** One M3 Pro core is faster than a
typical shared VPS vCPU, so expect lower throughput per CPU on a VPS.
Disk is the Mac's SSD behind the Docker VM. Traffic comes from the same
machine, without TLS and without real network latency. SMTP from the host
passes through Docker Desktop's port forwarder, which behaved differently
from a direct connection (see "SMTP connections through Docker Desktop").

## Results by profile

Final profile limits are in the last section. The main runs used the same
CPU, worker, read-connection and Postfix process settings, but smaller
web limits and larger mailer limits; the validation runs used the final
limits.

### Memory and CPU

Idle memory, 60 s after start, no traffic (docker stats):

| Service | 1gb | 2gb | 4gb |
|---|---|---|---|
| web (Caddy + frontend) | 16.0 MiB | 15.9 MiB | 14.1 MiB |
| api | 50.7 MiB | 49.8 MiB | 49.3 MiB |
| mailer | 9.1 MiB | 10.8 MiB | 9.2 MiB |
| postfix | 6.4 MiB | 6.4 MiB | 6.4 MiB |
| **Total** | **82.2 MiB** | **82.9 MiB** | **78.9 MiB** |

Peak memory observed under load (any phase, final limits where measured):

| Service | 1gb | 2gb | 4gb | Driven by |
|---|---|---|---|---|
| web | 104 MiB | 245 MiB | 290 MiB | open connections; peaks are at overload (2,000 / 4,000 / 4,000 clients) |
| api | 89 MiB | 131 MiB | 147 MiB | concurrent requests |
| mailer | 32 MiB | 42 MiB | 30 MiB | 6 MiB attachments |
| postfix | 87 MiB | 99 MiB | 100 MiB | SMTP bursts, large messages and the crash test |

CPU, as a share of one CPU (100 % = one CPU fully used), averaged over
each phase:

| Phase | 1gb (1 CPU) | 2gb (2 CPUs) | 4gb (4 CPUs) |
|---|---|---|---|
| SMTP burst (1,000 messages) | 82 % | 120 % | 339 % |
| Mixed HTTP load (172 req/s) | 15 % | 14 % | 15 % |
| 1,000 open inboxes polling (≈465 req/s) | 31 % | 32 % | 30 % |

In the SMTP burst Postfix uses the most CPU (44–186 %), then the mailer
and the API. Under HTTP load Caddy and the API use about the same.

### Email processing

1,000 messages with a 16 KiB attachment, 20 concurrent senders
(`smtp-throughput.json`):

| | 1gb | 2gb | 4gb |
|---|---|---|---|
| Accepted by SMTP | 127 msg/s | 196 msg/s | 310 msg/s |
| Stored and visible in inboxes | 125 msg/s | 183 msg/s | 302 msg/s |
| All 1,000 stored after | 8.0 s | 5.5 s | 3.3 s |
| SMTP p95 per message | 1,053 ms | 1,028 ms | 84 ms |
| Duplicates / errors | 0 / 0 | 0 / 0 | 0 / 0 |

The p95 of about one second on 1gb and 2gb matches Postfix's default
`in_flow_delay` (1 s), which slows SMTP clients when mail arrives faster
than it is delivered. This is the intended back-pressure; it was not
traced further.

40 messages with a 6 MiB attachment (8.2 MiB encoded), 10 concurrent
senders (`large-messages.json`): all 40 stored on every profile, in 18.5 s
(1gb), 7.7 s (2gb) and 3.9 s (4gb) in the main runs. Mailer memory stayed at 22–42 MiB: the mailer
streams each attachment to a temporary file and from there to the API.

### Queue behaviour and crash recovery

600 messages from 30 concurrent senders; the mailer is killed with
SIGKILL after 300 have been accepted and started again
(`queue-recovery.json`). On every profile all 600 were stored exactly once
(no duplicates, no losses), and the queue was empty at the end
(`queue-final.txt`). Senders saw temporary 4xx replies while the mailer
was down and retried, as real servers do.

| | 1gb | 2gb | 4gb |
|---|---|---|---|
| All 600 stored after | 122.3 s (see below) | 28.2 s | 19.5 s |

The 1gb result includes the 2-minute session timeout described next. From
inside the Docker network the same test took 16–30 s on 1gb.

### SMTP connections through Docker Desktop

With 30 concurrent senders and Postfix's process limit at 20 (1gb),
some connections made through Docker Desktop's host port forwarder were
accepted on the Mac but never reached Postfix: the client waited for a
greeting that never came. Postfix logged every connection it received as
closed normally. Six runs from the host and six from inside the Docker
network, same stack and same test (`forwarder/comparison.csv`):

| Senders | Runs stalled for the 2-minute session timeout | All stored after |
|---|---|---|
| Host, through the port forwarder | 4 of 6 | 28.9–121.4 s |
| Inside the Docker network | 0 of 6 | 16.3–29.7 s |

On a Linux server, external SMTP reaches the container through the
kernel's packet forwarding rather than Docker Desktop's forwarder, so this
should not apply there. **This has not been tested on a Linux host.** A
real sending server retries a stalled connection after its own timeout
(RFC 5321 suggests 5 minutes for the greeting).

### HTTP API

Mixed load for 2 minutes: 20 visitors/s loading the app, 5 mailbox
creations/s, 100 open inboxes refreshing every 1–3 s, 20 message and
attachment reads/s
(`k6-http.json`). No request failed on any profile.

| p95 | 1gb | 2gb | 4gb |
|---|---|---|---|
| All requests (≈172 req/s) | 4.8 ms | 3.8 ms | 3.6 ms |
| Create mailbox | 7.4 ms | 5.7 ms | 4.7 ms |
| Inbox list | 5.8 ms | 4.5 ms | 4.4 ms |
| Message and attachment reads | 5.2 ms | 4.0 ms | 3.7 ms |
| Visitor page loads | 3.4 ms | 2.9 ms | 3.0 ms |

### Concurrent users

The web app follows new mail over one live-update stream per tab and
falls back to polling every 15 s. Two measurements cover this.

**Polling capacity.** Clients refresh their inbox list every 1–3 s
(mean 2 s), far more often than the real 15 s fallback, so this is a
request-rate ceiling. The level passes when p95 ≤ 500 ms and fewer than
1 % of requests fail (45 s per level; `capacity.csv`):

| Clients | 1gb | 2gb | 4gb |
|---|---|---|---|
| 1,000 (≈465 req/s) | pass, p95 56–193 ms | pass, p95 167 ms | pass, p95 9 ms |
| 2,000 (≈930 req/s) | **fail**: p95 681 ms – 7.9 s | pass, p95 61–63 ms | pass, p95 20–124 ms |
| 4,000 | not run | **fail**: p95 3.9–17.4 s | **fail**: p95 1.0–14.1 s |

Ranges are across runs. The passing level is the measured limit, and it is
close to the failure point: p95 varies a lot between runs near it. Past
the limit, requests slow down instead of failing: with the final limits
fewer than 0.1 % failed even at 2× overload.

**Live-update streams.** Each open tab holds one stream to the API. The
API accepts at most 2,000 streams per process and 6 per client address;
clients over the limit receive 429 and poll every 15 s instead. Streams
were opened from inside the Docker network directly against the API, each
with its own client address (198.18.0.0/15) in `X-Forwarded-For`, and held
for 60 s (`streams-*.json`; Caddy's share is not included, because Caddy
ignores client-supplied addresses and one source can hold only 6 streams
through it):

| Streams | Opened | Refused (429) | API memory, 1gb / 2gb / 4gb | API CPU |
|---|---|---|---|---|
| 500 | 500 | 0 | 42 / 42 / 43 MiB | 1–3 % |
| 1,000 | 1,000 | 0 | 62 / 62 / 61 MiB | 1–3 % |
| 2,000 | 2,000 | 0 | 108 / 104 / 106 MiB | 3–6 % |
| 2,100 | 2,000 | 100 | 123 / 121 / 133 MiB | 4–6 % |

No stream failed or closed early. Each stream costs the API about 44 KiB
and almost no CPU while idle. On 1gb, 2,000 streams use 108–123 MiB of
the API's 160 MiB limit; streams and heavy polling at the same time were
not tested, so treat 2,000 tabs as the upper bound there, not a working
level.


### Database and disk

- **Writer contention:** across all phases the single writer connection
  waited 3 (1gb) to 509 (4gb) times, for 15–912 ms in total. Reads wait
  for a connection only under polling overload, which is CPU-bound
  (`overview-*.json`, `database.writer` / `database.readers`).
- **Database size:** 4.9–6.8 MiB after 1,640 messages and up to 2,139
  mailboxes. Attachments are files: the API volume grew to 274 MB with
  1,040 attachments (40 of them 6 MiB). The mailer's queue database was
  5.3 MB.
- **Cleanup under load (2gb):** 907 expired mailboxes were removed by
  the retention worker, together with all 1,640 messages and 1,040
  attachment files, while traffic continued with a p95 of 3.4 ms and no
  errors. The API volume ended at 7.2 MB (runs without the cleanup phase
ended at about 274 MB)
  (`2gb/retention-sweeps.log`, `2gb/k6-cleanup.json`).

## Optimisations made in Phase 11

| Change | Measured effect | Evidence |
|---|---|---|
| Indexes for the admin overview (core migration 00006) | Overview count query on 20,000 mailboxes and 60,000 messages (273 MiB): 87–146 ms → 3.7–6.8 ms | `db-overview-query.txt` |
| Claim index `(state, next_attempt_at, id)` (queue migration 00003) | Claim with 5,000 due jobs: 1.2 ms → 85 µs | `queue-claim-benchmark.txt` |
| Lazy-loaded Docs and legal pages | Main bundle 312.6 → 297.6 KB (gzip 97.9 → 93.1 KB) | `frontend-build.txt` |
| Brotli and gzip files written at build time, served by Caddy | Main bundle served as 79,380 B (brotli) or 91,959 B (gzip) from 297,585 B, without compressing on each request as before | `frontend-build.txt` |
| `GOMEMLIMIT` for Caddy; web memory sized from the overload runs | 2gb web was OOM-killed at its old 160 MiB limit under 4,000 clients; with 256 MiB, no restarts at that load on any profile | `load/validation-1-2gb/`, `load/validation-2-*/containers.txt` |
| Configurable Postfix process limit (`TEMPORA_SMTP_PROCESS_LIMIT`) | 1gb uses 20; Postfix peaked at 87 MiB there (Phase 10, 2gb with 50 processes: 105 MiB) | `load/1gb/stats-large.csv` |
| Mailer memory limits lowered | Peak 42 MiB with 6 MiB attachments | `load/*/stats-large.csv` |
| Load generator fixes: SMTP deadlines; capacity ramp runs before cleanup | Earlier runs hung (no deadline) or tested expired mailboxes | — |

The query-plan review of every store query found the remaining full sorts
only on small result sets (a domain's health events, a message's
attachments, the audit log page).

### Frontend

The frontend is a React single-page app. After this phase the first visit
downloads `index.html` (0.5 KB compressed), the CSS (10.9 KB gzip) and
the main script (79 KB brotli), plus the Latin font subset (48 KB, WOFF2).
The admin console, the QR code, the docs and the legal pages are separate
chunks loaded on demand. React and React DOM account for most of the main
script.

## Deployment profiles

Values in `deploy/profiles/*.env`, set from the peaks above plus headroom.
`docker-compose.yml` defaults equal the 2gb profile.

| | 1gb (constrained) | 2gb (recommended) | 4gb (headroom) |
|---|---|---|---|
| Server | 1 GB RAM, 1 vCPU, 10–20 GB SSD | 2 GB RAM, 1–2 vCPU, 20 GB SSD | 4 GB RAM, 2–4 vCPU |
| web memory / GOMEMLIMIT | 128 MiB / 96 MiB | 256 MiB / 192 MiB | 384 MiB / 288 MiB |
| api memory / GOMEMLIMIT | 160 MiB / 120 MiB | 256 MiB / 200 MiB | 512 MiB / 400 MiB |
| api read connections | 2 | 4 | 8 |
| mailer memory / GOMEMLIMIT | 96 MiB / 64 MiB | 128 MiB / 96 MiB | 192 MiB / 150 MiB |
| mailer workers | 1 | 2 | 4 |
| postfix memory / process limit | 128 MiB / 20 | 160 MiB / 50 | 192 MiB / 100 |
| Sum of container limits | 512 MiB | 800 MiB | 1,280 MiB |
| Measured on | 1 CPU | 2 CPUs | 4 CPUs |
| Polling clients passed (1–3 s refresh) | 1,000 | 2,000 | 2,000 |
| Live-update streams held | 2,000 (cap) | 2,000 (cap) | 2,000 (cap) |
| SMTP, stored | 125 msg/s | 183 msg/s | 302 msg/s |

The rest of the memory is left for the operating system, Docker, the page
cache (SQLite reads) and log files. On a 1 GB server, also keep swap
enabled and watch the host's memory; the profile leaves about half of the
memory for everything outside the containers.

## Reproducing

```sh
docker compose build
PROFILE=2gb sh tests/load/run.sh          # all phases, about 15 minutes
PROFILE=1gb PHASES="I A E" sh tests/load/run.sh
go test -run '^$' -bench ClaimBacklog ./internal/mailer/queue/
sh tests/postgres/check.sh                # PostgreSQL readiness check
```

Results go to `tests/load/results/<time>-<profile>/` (not committed;
`seed.json` there holds mailbox cookies). The committed evidence was
copied from those directories with local paths and the host name removed.

## Evidence index

| Directory | Run |
|---|---|
| `load/1gb`, `load/2gb`, `load/4gb` | Main runs, all phases (2gb capacity is in `load/2gb-capacity`: the first 2gb ramp ran after cleanup had expired its mailboxes and is not used) |
| `load/validation-1-*` | Tuned limits, first round: revealed the web OOM kill on 2gb |
| `load/validation-2-*` | Final limits at the overload levels; `containers.txt` shows no restarts |
| `load/streams-1gb`, `load/streams-2gb`, `load/streams-4gb` | Live-update streams (final limits) |
| `load/forwarder` | Port forwarder comparison |
| `db-overview-query.txt`, `queue-claim-benchmark.txt`, `frontend-build.txt`, `postgres-check.txt` | Database, queue, frontend and PostgreSQL checks |
