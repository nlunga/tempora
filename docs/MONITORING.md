# Monitoring, alerts and backups

Tempora monitors itself without extra infrastructure. The core API
collects figures from its own database, process and disk, plus the
mailer's authenticated status endpoint. It shows them in the admin console
(`/admin`), turns them into alerts, and can post those alerts to a
webhook. Both services also expose Prometheus text metrics, so you can add
an external monitoring system later.

## What is measured

| Area | Figures | Source |
|---|---|---|
| Service health | Readiness checks (database, migrations); address generation on/off | API |
| Volume | Active mailboxes, created in the last hour, stored messages and attachments (count and bytes), live event streams | API database |
| API traffic | Requests by status class, last 5 minutes, server-error rate, latency p50/p95 (live event streams excluded) | API, in memory |
| Abuse signals | Rate-limited requests by limiter (create, api, auth, admin_login), failed mailbox authorizations (1 h and 5 min), admin sign-in failures | API, in memory |
| Mail flow | Recipient checks (accepted, unknown_recipient, lookup_error), domain-table lookups, LMTP intake results, deliveries (delivered, dropped, retry, failed), size-policy rejections, delivery latency p50/p95 | Mailer, in memory |
| Queue | Jobs by state, age of the oldest pending job, recent failed or retrying jobs (error text only, never recipients or content) | Mailer queue database |
| SMTP listener | Whether Postfix answers with a `220` greeting, and how fast; probed every 30 s | Mailer |
| Mailer → API link | Whether the mailer can reach the core API | Mailer |
| Database | File size (including WAL), schema version, pending migrations, connection-pool waits (writer lock contention) | API |
| Storage | Free and total bytes of the data volume | API (`statfs`) |
| Retention | Last sweep time, error, totals expired and purged | API |
| Domains | Total, active, receiving, count per health status | API database |
| Backups | Last attempt, last success, file, size, duration, error, files kept | API |
| Logs | The last warnings and errors from each service (API: 500 kept, mailer: 200 kept) | Both, in memory |

In-memory figures restart from zero when their service restarts. Database
figures persist.

**SMTP activity:** Postfix doesn't report connections to Tempora, so mail
activity is measured by what Postfix asks the mailer: one recipient check
per `RCPT TO` and one policy request per protocol stage. Domain-table
lookups are counted separately, because Postfix also consults that table
for sender addresses, so a miss there is not a rejected recipient. Mail to
domains Tempora doesn't serve is refused by Postfix itself
(`reject_unauth_destination`) and isn't counted.

Logs and metrics never contain message content, mailbox credentials, admin
passwords, codes or session tokens, email addresses, or raw client IP
addresses.

## Alerts

The API evaluates the rules every `TEMPORA_ALERT_INTERVAL` (default `1m`).
An alert fires when its condition becomes true and resolves when it is
false again. Firing and resolving are logged: `ERROR` for critical alerts,
`WARN` for warnings, `INFO` for informational alerts and for resolutions.
They also appear on the console overview with a short history.

| Alert | Severity | Condition (threshold variable, default) |
|---|---|---|
| `ready.<check>` | critical | A readiness check fails |
| `mailer.unreachable` | critical | The mailer's status endpoint can't be reached (only when `TEMPORA_MAILER_STATUS_URL` is set) |
| `smtp.down` | critical | The SMTP probe can't get a `220` greeting |
| `mailer.api_link` | warning | The mailer can't reach the core API (mail is queued) |
| `queue.depth` | warning | Queued + processing + retry jobs ≥ `TEMPORA_ALERT_QUEUE_DEPTH` (500) |
| `queue.age` | warning | Oldest pending job ≥ `TEMPORA_ALERT_QUEUE_AGE` (10m) |
| `queue.failed` | warning | Any job has failed permanently |
| `smtp.rejections` | warning | At least 50 recipient checks in the last hour, of which ≥ `TEMPORA_ALERT_SMTP_REJECT_PERCENT` (80) were unknown recipients |
| `disk.low` | critical | Free space on the data volume < `TEMPORA_ALERT_DISK_FREE_PERCENT` (10) |
| `api.errors` | warning | At least 20 requests in 5 minutes and server-error rate ≥ `TEMPORA_ALERT_ERROR_RATE_PERCENT` (5) |
| `abuse.auth_failures` | warning | Failed mailbox authorizations in 5 minutes ≥ `TEMPORA_ALERT_AUTH_FAILURES` (200) |
| `domains.none_receiving` | critical | Domains exist but none is active and accepting mail |
| `domains.failing` | warning | Any domain's health is `failing` |
| `generation.disabled` | info | Address generation is turned off |
| `retention.failed` | warning | The last retention sweep failed |
| `backup.failed` | warning | Scheduled backups are on and the last attempt failed |
| `backup.stale` | warning | Scheduled backups are on and the last success is older than `TEMPORA_ALERT_BACKUP_MAX_AGE` (36h) |

### Webhook

Set `TEMPORA_ALERT_WEBHOOK_URL` (http or https, no credentials in the
URL) to receive a `POST` for every transition:

```json
{
  "source": "tempora",
  "status": "firing",
  "alert": { "id": "queue.age", "severity": "warning",
             "summary": "The oldest queued message has waited 12m0s (threshold 10m0s).",
             "since": "2026-12-18T15:32:23Z" },
  "at": "2026-12-18T15:32:23Z"
}
```

Each POST has a 5-second timeout and is not retried. A failure is logged
as `alert webhook failed`, and the alert stays visible in the console. A
small relay (for example to chat or a pager) can translate the payload.
Alert text contains figures only.

## Prometheus metrics

| Service | Endpoint (internal network only) |
|---|---|
| tempora-api | `http://api:8081/internal/v1/metrics` |
| tempora-mailer | `http://mailer:8082/internal/v1/metrics` |

Both require the internal service token (`Authorization: Bearer
<internal_token>`, `X-Tempora-Contract: 1`) and answer `401` without it.
They are never published through Caddy. Metric names start with
`tempora_api_` and `tempora_mailer_`, for example
`tempora_mailer_recipient_checks_accepted_total`,
`tempora_mailer_delivery_seconds` (histogram) and
`tempora_api_live_streams`.

## Backups

The API copies the core database with SQLite `VACUUM INTO`. The result is
a consistent, compacted snapshot taken while the service keeps running.

- **Schedule:** every `TEMPORA_BACKUP_INTERVAL` (default `24h`; `0`
  disables it, otherwise at least `1h`). One is also taken at startup when
  the last success is older than the interval.
- **Location:** `TEMPORA_BACKUP_DIR` (`/backups`, the `api_backups` volume
  in Docker). Files are named `tempora-<UTC time>.db`, written as
  `.partial`, fsynced and renamed. The newest `TEMPORA_BACKUP_KEEP`
  (default 7) are kept.
- **Safety:** a backup is refused when free space is below the database
  size plus 10% and 16 MiB. Only one backup runs at a time.
- **On demand:** *Back up now* on the console overview, or
  `tempora-api backup run`. Both are audited as `backup.run`; scheduled
  runs are not. `tempora-api backup status` shows the state.

The mailer's queue database is not backed up. It only holds mail in
transit, which Postfix retries if it is lost.

**Backups stay on the same host.** Copy them elsewhere regularly, for
example:

```sh
docker run --rm -v tempora_api_backups:/b:ro -v "$PWD":/out alpine \
  sh -c 'cp "$(ls -1t /b/tempora-*.db | head -1)" /out/'
```

### Restoring

1. `docker compose stop api mailer`. Postfix keeps queuing incoming mail.
2. Copy the chosen backup over the database in the `api_data` volume as
   `tempora.db`, and delete any `tempora.db-wal` and `tempora.db-shm`
   beside it.
3. `docker compose start api mailer`. Migrations run if the backup is from
   an older version. Mailboxes created after the backup no longer exist,
   and mail for them is rejected as unknown.

Attachment files live in the `api_data` volume next to the database and
are not part of the database backup. Downloading an attachment whose
file is missing answers "Attachment not found", and files left without a
database row are removed by the retention worker. A full disaster-recovery copy should
include the `api_data` volume.

## Limitations

- Counters are per process and in memory. Long-term history needs an
  external Prometheus scraping the endpoints above.
- There is one alert channel (the webhook) and no escalation or silencing.
- Authenticator codes are accepted again within their 30-second window;
  replay within that window is not tracked.
- Backups and the database share a host and disk until you copy them off.
