# Monitoring and alerts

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

To check them by hand, from a container on the `core` network (the
project name is `tempora`, so the network is `tempora_core`):

```sh
docker run --rm --network tempora_core curlimages/curl:8.11.1 -s \
  -H "Authorization: Bearer $(cat secrets/internal_token)" -H "X-Tempora-Contract: 1" \
  http://api:8081/internal/v1/metrics | head
```

A Prometheus server must run on the same host and join that network. An
example scrape configuration (Prometheus 3, which supports custom
headers); **this configuration has not been tested with Prometheus**, only
the endpoints above:

```yaml
scrape_configs:
  - job_name: tempora
    authorization:
      credentials_file: /run/secrets/internal_token
    http_headers:
      X-Tempora-Contract:
        values: ["1"]
    static_configs:
      - targets: ["api:8081", "mailer:8082"]
    metrics_path: /internal/v1/metrics
```

## Configuring monitoring

| Setting | Default | Purpose |
|---|---|---|
| `TEMPORA_ALERT_INTERVAL` | `1m` | How often alert rules are evaluated |
| `TEMPORA_ALERT_WEBHOOK_URL` | — | Where firing and resolved alerts are posted |
| `TEMPORA_ALERT_*` thresholds | see the table above | When each rule fires |
| `TEMPORA_MAILER_STATUS_URL` | `http://mailer:8082/internal/v1/status` in compose | The mailer status the API reads; empty disables mail-flow monitoring |

For uptime monitoring from outside, poll `https://<site>/api/v1/ready`
(200 when the database and migrations are ready, 503 otherwise) and check
that TCP port 25 answers with `220`. Architecture:
[diagrams/monitoring-architecture.md](diagrams/monitoring-architecture.md).

## Backups

The console shows the state of the built-in database backups and the
`backup.failed` and `backup.stale` alerts watch them. What is backed up,
full backups and restores are in [BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md).

## Limitations

- Counters are per process and in memory. Long-term history needs an
  external Prometheus scraping the endpoints above.
- There is one alert channel (the webhook) and no escalation or silencing.
- Used authenticator codes are remembered in memory, so right after an API
  restart a code from the previous 90 seconds could be accepted once more.
- Backups and the database share a host and disk until you copy them off.
