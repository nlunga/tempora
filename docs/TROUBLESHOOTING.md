# Troubleshooting

Symptoms, their likely causes and fixes. Most of these were met during
development and testing; the messages quoted are the real ones.

## First steps

```sh
make ps                                            # is every service "healthy"?
docker compose logs --since 15m api mailer postfix web
TEMPORA_HTTP_PORT=… make smoke                     # 20 end-to-end checks
docker inspect --format '{{.Name}} restarts={{.RestartCount}} oom={{.State.OOMKilled}}' $(docker compose ps -q)
```

The admin console's *Overview* (alerts, mail flow, queue) and *Activity*
(recent warnings and errors from the API and the mailer) usually point at
the cause without a shell.

## Starting up

| Symptom | Cause | Fix |
|---|---|---|
| `bind source path does not exist: …/secrets/mailbox_previous_key` | Upgraded from a release before key rotation was wired into compose | `make secrets` (creates the missing empty file, keeps the others), then `make up` |
| Compose refuses to start because `secrets/admin_key` is missing | Upgraded from a release before Phase 8 | `make secrets` |
| `tempora-api: invalid configuration:` followed by lines such as `TEMPORA_MAILBOX_LIFETIME: 1m0s is outside the allowed range [5m0s, 168h0m0s]` | A value in `.env` is malformed or out of range | Fix the named variable ([ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md)) and `make up` again |
| `database schema is newer than this release (database at version N, this release knows up to M)` | An older release was started on a database a newer one migrated (a rollback) | Run the newer release again, or restore the backup taken before the update ([MAINTENANCE.md](MAINTENANCE.md#rolling-back)) |
| `TEMPORA_DOMAIN_EXPECTED_MX: invalid domain name "localhost"` | `TEMPORA_MX_HOSTNAME` is `localhost` (the example file before Phase 12 shipped it) | Set it to a full domain name such as `mx.tempora.example.com` |
| `TEMPORA_MAILBOX_KEY (or TEMPORA_MAILBOX_KEY_FILE) is required` | Secrets not generated | `make secrets` |
| `TEMPORA_SMTP_PROCESS_LIMIT must be between 5 and 500` or `invalid TEMPORA_SMTP_PROCESS_LIMIT` from postfix | Invalid process limit | Correct it in `.env` or the profile |
| A service stays `starting` or `unhealthy` | It depends on another that is not ready, or it crashes on start | `docker compose logs <service>`; `web` waits for a healthy `api` |
| The first build fails with exit code 137 | Out of memory while building on a 1 GB server | Add swap ([DEPLOYMENT.md](DEPLOYMENT.md#1-prepare-the-server)) or build on a larger machine |

## The website

| Symptom | Cause | Fix |
|---|---|---|
| Browser cannot connect; certificate errors | DNS A record not pointing here yet, port 80/443 blocked, or Caddy could not obtain a certificate | `dig +short A tempora.example.com`; check the provider firewall; `docker compose logs web` for ACME errors. Let's Encrypt rate-limits repeated failures, so fix DNS before retrying |
| "We couldn't load your address. Request failed with status 502." | The API is down or restarting | `docker compose ps api`, `docker compose logs api` |
| The address changes on every reload (locally, over HTTP) | `TEMPORA_COOKIE_SECURE=true` over plain HTTP: the browser drops the `Secure` cookie | For local HTTP only, set `TEMPORA_COOKIE_SECURE=false`. In production use HTTPS |
| "Too many requests. Please slow down." when creating addresses | The per-client creation limit (`TEMPORA_RATE_CREATE_PER_HOUR`, burst `TEMPORA_RATE_CREATE_BURST`) | Wait, or raise the limit. Many visitors behind one NAT share an IPv4 address |
| Every visitor hits the limits together | Behind another reverse proxy, all clients appear as the proxy | Run Caddy directly on 80/443 ([DEPLOYMENT.md](DEPLOYMENT.md#10-reverse-proxy)), or configure trusted proxies on both |
| New addresses can't be created; existing ones work | Address generation is off (`generation_disabled`), or no domain is eligible | Console → *Settings* → *Address generation*; *Domains*: at least one domain must be active, selectable, receiving and not failing |
| The HTML view stays blank or says previews are not enabled | `TEMPORA_PREVIEW_ORIGIN` empty or not reachable, or the preview hostname has no certificate | Check the preview DNS record and `TEMPORA_PREVIEW_SITE_ADDRESS`; `preview_unavailable` means the origin is not configured |
| The *Live* badge is missing and updates come every 15 s | Live events (SSE) are blocked, for example by a corporate proxy, or the per-client stream limit (6) is reached by many tabs | Nothing to fix: the app falls back to polling and retries live updates every 2 minutes |

## Mail reception

Start with the console: *Domains* (health), *Overview* → *Mail flow*
(recipient checks, deliveries, queue).

| Symptom | Cause | Fix |
|---|---|---|
| Mail never arrives; nothing in *Mail flow* | Mail is not reaching the server | `dig +short MX inbox.example.org` must name the mail hostname; from another machine `nc -v mx.tempora.example.com 25` must show `220`. Check the provider allows inbound 25 |
| Domain shows `failing` | MX missing, null, pointing elsewhere, or the MX host resolves to another IP | `make domains ARGS="check inbox.example.org"` explains which record is wrong ([DNS_SETUP.md](DNS_SETUP.md)) |
| Domain shows `unknown` | Health checks are off (`TEMPORA_DOMAIN_HEALTH_CHECKS=false`) or not run yet | Expected for local test domains; in production leave checks on |
| Sender gets `550 5.1.1` for an address that exists | The mailbox expired or was deleted, or the domain does not accept mail | Expected after expiry. Check *Accepts mail* on the domain |
| Sender gets `451` for valid addresses | The mailer cannot reach the API (down, restarting, or the internal token differs) | `docker compose logs mailer api`; recreate both after changing `internal_token`. Senders retry, nothing is lost |
| Sender gets `452` | The mailer's queue is full (`TEMPORA_MAILER_MAX_PENDING`) | Find why workers aren't draining: the API down, a slow disk. *Overview* → queue |
| Sender gets `552` or `message size exceeds` | Larger than `TEMPORA_SMTP_MESSAGE_SIZE_LIMIT` or the domain's own limit | Raise the limit and restart, or accept it |
| Console says "SMTP unavailable" right after startup; *Activity* shows `SMTP listener unavailable … connection refused` | The mailer probed Postfix before Postfix was listening | Normal: the next probe 30 s later reports it available. If it persists, `docker compose logs postfix` |
| Queue shows `failed` jobs | Delivery to the API failed past the retry budget, or the message could not be parsed | `docker compose exec mailer tempora-mailer queue list --state=failed`, fix the cause, then `queue retry --all-failed` ([EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md#recovery-procedures)) |
| `smtp.rejections` alert | Most recipient checks in the last hour were for unknown addresses: address harvesting or a spam run | Usually harmless (they are refused). If it is heavy, look at Postfix logs for the sending networks |
| STARTTLS not offered | No certificate in `secrets/smtp-tls/` | Add `fullchain.pem` and `privkey.pem`, `docker compose restart postfix`, look for `STARTTLS enabled` in its log |

## Administration

| Symptom | Cause | Fix |
|---|---|---|
| `/admin` shows the sign-in page but signing in answers 404, or every admin request is 404 | Your address is outside `TEMPORA_ADMIN_ALLOWED_NETWORKS` | Connect through the allowed network, or adjust the variable |
| "Invalid username, password or code" with the right password | The account is locked after 5 failures (15 minutes), or the code is wrong | `make admin ARGS="users unlock <name>"`; check the device clock for TOTP |
| Lost authenticator | — | `make admin ARGS="users mfa disable <name>"`, sign in, enable again |
| "Multi-factor sign-in is not configured on the server." | `admin_key` missing | `make secrets`, recreate `api` |
| Changes refused with "Your role does not allow this action." | The account is a `viewer` | `make admin ARGS="users role <name> admin"` |
| Forgot every admin password | — | `make admin ARGS="users passwd <name>"` on the server prints a new one |
| Signed out unexpectedly | Idle timeout (30 min) or absolute lifetime (12 h), or the password or role changed | Sign in again; adjust `TEMPORA_ADMIN_IDLE_TIMEOUT` if needed |

## Resources and performance

| Symptom | Cause | Fix |
|---|---|---|
| A container restarts; `oom=true` | Hit its memory limit. Seen in testing: Caddy (web) under 4,000 concurrent clients on the 2gb profile before the limits were raised | Use a larger profile or raise that service's `TEMPORA_*_MEM_LIMIT` with its `GOMEMLIMIT` about 25% lower ([PERFORMANCE.md](PERFORMANCE.md)) |
| `disk.low` alert | Data, logs, images or build cache | [MAINTENANCE.md](MAINTENANCE.md#disk-space) |
| Slow API responses under load | CPU saturation or SQLite write contention | *Overview* → *Write waits*; see [PERFORMANCE.md](PERFORMANCE.md) |
| SMTP sessions take about one second each | Postfix's `in_flow_delay` (1 s) throttles a client that sends faster than mail is delivered | Expected; it limits floods. Use `TEMPORA_SMTP_LIMIT_EXCEPTIONS` only for trusted senders |

## Backups and restore

| Symptom | Cause | Fix |
|---|---|---|
| `backup.failed`, "The backup failed: not enough free disk space: …" | Free space below database size + 10% + 16 MiB | Free disk space, lower `TEMPORA_BACKUP_KEEP` |
| `backup.stale` | Scheduled backups stopped succeeding | `docker compose exec api tempora-api backup status`, then *Back up now* and read the error |
| `backup: the api service is not running` from `backup.sh` | The script needs the running API to take the snapshot | `docker compose up -d api` first |
| After a restore, old mailboxes answer 404 | The restored database was created with a different mailbox key | Restore with `--with-secrets`, or restore the matching `secrets/` |
| After a restore, "Attachment not found" for some messages | Their files were deleted after the snapshot (database-only restore) | Expected for a database-only restore; use a full `backup.sh` archive |

## Development and testing

| Symptom | Cause | Fix |
|---|---|---|
| End-to-end tests fail with "Too many requests" when run back to back | The per-client limits of the test stack remember the previous run | `sh tests/e2e/stack.sh down` and up again for a fresh stack |
| Local load tests stall on SMTP on macOS | Docker Desktop's port forwarder dropped connections queued behind Postfix's process limit (seen in 4 of 6 runs from the host, 0 of 6 inside the Docker network) | Run SMTP load inside the Docker network, as `tests/load/run.sh` does ([BENCHMARKS.md](BENCHMARKS.md)) |
| `make up` binds fail: port already allocated | Another service uses 80, 443 or 25 locally | Set `TEMPORA_HTTP_PORT`, `TEMPORA_HTTPS_PORT`, `TEMPORA_SMTP_PORT` in `.env` |

Still stuck? Collect `make ps`, `docker compose logs --since 1h` (they hold
no message content or credentials) and the console's *Activity* page
before asking for help. Report security issues privately, not in a public
issue ([SECURITY.md](SECURITY.md)).
