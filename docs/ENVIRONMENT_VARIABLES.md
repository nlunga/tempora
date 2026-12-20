# Environment variables

All configuration is explicit. Invalid values stop the service at startup
with a list of every problem found. Secrets should be provided as files via
the `*_FILE` variant (Docker secrets); the plain variable is accepted for
local development.

## Shared (tempora-api and tempora-mailer)

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_INTERNAL_TOKEN_FILE` / `TEMPORA_INTERNAL_TOKEN` | — (required) | Shared service token for the internal API. Minimum 32 characters. Generate with `make secrets`. |
| `TEMPORA_LOG_FORMAT` | `json` | `json` or `text`. |
| `TEMPORA_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `TEMPORA_SHUTDOWN_GRACE` | `15s` | Time allowed for in-flight requests on shutdown (1s–2m). |

## tempora-api

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_API_PUBLIC_ADDR` | `:8080` | Public API listener (proxied by Caddy under `/api`). |
| `TEMPORA_API_INTERNAL_ADDR` | `:8081` | Internal API listener (never published). |
| `TEMPORA_API_PREVIEW_ADDR` | `:8082` | Email preview listener, proxied by Caddy only for the preview site. Started only when `TEMPORA_PREVIEW_ORIGIN` is set. |
| `TEMPORA_PREVIEW_ORIGIN` | — | Origin of the isolated email preview site as browsers see it (e.g. `https://tempora-view.example.net`). Empty disables HTML previews. Also used by Caddy for the app's `frame-src`. |
| `TEMPORA_APP_ORIGIN` | — | Origin of the application (e.g. `https://tempora.example.com`); the only site allowed to frame previews. Required with `TEMPORA_PREVIEW_ORIGIN`, and must be a different host. |
| `TEMPORA_API_DATA_DIR` | `./data/api` (`/data` in Docker) | Data directory. |
| `TEMPORA_API_DB_PATH` | `$TEMPORA_API_DATA_DIR/tempora.db` | Core SQLite database. |
| `TEMPORA_API_ATTACHMENT_DIR` | `$TEMPORA_API_DATA_DIR/attachments` | Stored attachment files (named by random keys, never by user input). |
| `TEMPORA_API_DB_READ_CONNS` | `4` | Read-only connection pool size (1–64). |
| `TEMPORA_MAILBOX_KEY_FILE` / `TEMPORA_MAILBOX_KEY` | — (required) | HMAC key for hashing mailbox access tokens (≥ 32 chars). Changing it invalidates existing mailboxes unless rotated (below). |
| `TEMPORA_MAILBOX_KEY_VERSION` | `1` | Version recorded with new credentials. Increase when rotating the key. |
| `TEMPORA_MAILBOX_PREVIOUS_KEY_FILE` / `TEMPORA_MAILBOX_PREVIOUS_KEY` | — (empty file: none) | Previous key, still accepted for verification during a rotation. |
| `TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION` | `0` in compose | Version of the previous key (below the current version). Used only when a previous key is set. |
| `TEMPORA_DOMAINS` | — | Comma-separated receiving domains created on startup if missing. Existing domains are never modified. |
| `TEMPORA_DOMAIN_USER_SELECTION` | `true` | Allow visitors to choose a domain (default; `domains settings` can override). |
| `TEMPORA_DOMAIN_STRATEGY` | `least_recently_used` | Automatic assignment: `least_recently_used`, `weighted_random` or `preferred`. |
| `TEMPORA_DOMAIN_PREFERRED` | — | Domain used by the `preferred` strategy (required with it). |
| `TEMPORA_DOMAIN_HEALTH_CHECKS` | `true` | Run DNS health checks. Disable only for local domains without public DNS. |
| `TEMPORA_DOMAIN_HEALTH_INTERVAL` | `15m` | Time between checks (1m–24h). |
| `TEMPORA_DOMAIN_HEALTH_HISTORY` | `2160h` | How long health status changes are kept (90 days). |
| `TEMPORA_DOMAIN_EXPECTED_MX` | `TEMPORA_MX_HOSTNAME` (compose) | MX hostname(s) receiving domains must point to. When unset, MX targets are not verified. |
| `TEMPORA_DOMAIN_PUBLIC_IPS` | — | Optional public IPs the MX hostname must resolve to. |
| `TEMPORA_MAILBOX_LIFETIME` | `2h` | Initial lifetime and extension step (5m–7d). Runtime-adjustable default ¹. |
| `TEMPORA_MAILBOX_MAX_LIFETIME` | `24h` | Hard cap from creation, including extensions. Runtime-adjustable default ¹. |
| `TEMPORA_MAILBOX_MAX_EXTENSIONS` | `3` | Extensions allowed per mailbox (0–100). Runtime-adjustable default ¹. |
| `TEMPORA_MAILBOX_LOCAL_PART_LENGTH` | `12` | Random characters in the local part (10–32; 5 bits each). |
| `TEMPORA_MAILBOX_MAX_PER_CLIENT` | `5` | Simultaneously active mailboxes per browser (1–20). Runtime-adjustable default ¹. |
| `TEMPORA_MAILBOX_TOMBSTONE_RETENTION` | `720h` | How long ended mailbox records are kept so addresses are never reused. |
| `TEMPORA_RETENTION_INTERVAL` | `1m` | Expiry/purge sweep interval. |
| `TEMPORA_COOKIE_SECURE` | `true` | Use `__Host-` + `Secure` cookies. Set `false` only for plain-HTTP local testing. |
| `TEMPORA_TRUSTED_PROXIES` | loopback + private ranges | CIDRs whose `X-Forwarded-For` is trusted (the reverse proxy). |
| `TEMPORA_GENERATION_ENABLED` | `true` | Emergency switch: `false` stops new address creation. Runtime-adjustable default ¹. |
| `TEMPORA_RATE_CREATE_PER_HOUR` / `TEMPORA_RATE_CREATE_BURST` | `10` / `5` | Address creation limit per client. |
| `TEMPORA_RATE_API_PER_MINUTE` | `300` | General API limit per client. |
| `TEMPORA_RATE_AUTH_FAILURES_PER_MINUTE` | `30` | Failed mailbox authorizations before a client is temporarily blocked. |

¹ Administrators can override these at runtime (console *Settings* or
`tempora-api mailboxes settings`). The stored value wins until it is reset;
see [ADMIN_MANUAL.md](ADMIN_MANUAL.md#runtime-settings).

### Administration, monitoring and backups (tempora-api)

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_ADMIN_KEY_FILE` / `TEMPORA_ADMIN_KEY` | — | Key (≥ 32 chars) that encrypts administrator MFA secrets. Optional, but without it MFA can't be enabled. Docker reads `secrets/admin_key` (`make secrets`). Changing it makes existing MFA enrolments unusable: disable and re-enable MFA. |
| `TEMPORA_ADMIN_ALLOWED_NETWORKS` | — (any) | Comma-separated CIDRs or IPs allowed to use the admin API and console; others get `404`. |
| `TEMPORA_ADMIN_IDLE_TIMEOUT` | `30m` | Admin session idle timeout (5m–8h). |
| `TEMPORA_ADMIN_SESSION_LIFETIME` | `12h` | Absolute admin session lifetime (15m–7d). |
| `TEMPORA_ADMIN_LOGIN_PER_MINUTE` | `10` | Admin sign-in attempts per client per minute. |
| `TEMPORA_MAILER_STATUS_URL` | — | The mailer's status endpoint (`http://mailer:8082/internal/v1/status` in Docker). Empty: mail flow isn't monitored. |
| `TEMPORA_ALERT_WEBHOOK_URL` | — | http(s) URL that receives alert JSON (no credentials in the URL). |
| `TEMPORA_ALERT_INTERVAL` | `1m` | Alert evaluation interval (10s–1h). |
| `TEMPORA_ALERT_QUEUE_DEPTH` | `500` | `queue.depth` threshold (jobs). |
| `TEMPORA_ALERT_QUEUE_AGE` | `10m` | `queue.age` threshold. |
| `TEMPORA_ALERT_DISK_FREE_PERCENT` | `10` | `disk.low` threshold. |
| `TEMPORA_ALERT_ERROR_RATE_PERCENT` | `5` | `api.errors` threshold (server errors in 5 min). |
| `TEMPORA_ALERT_SMTP_REJECT_PERCENT` | `80` | `smtp.rejections` threshold (unknown recipients per hour). |
| `TEMPORA_ALERT_AUTH_FAILURES` | `200` | `abuse.auth_failures` threshold (failed mailbox authorizations in 5 min). |
| `TEMPORA_ALERT_BACKUP_MAX_AGE` | `36h` | `backup.stale` threshold. |
| `TEMPORA_BACKUP_DIR` | `$TEMPORA_API_DATA_DIR/backups` (`/backups` in Docker) | Database backup directory. |
| `TEMPORA_BACKUP_INTERVAL` | `24h` | Scheduled backup interval; `0` disables it, otherwise at least `1h`. |
| `TEMPORA_BACKUP_KEEP` | `7` | Backups kept (1–365). |

See [MONITORING.md](MONITORING.md) for what each alert means.

**Client identity for rate limits:** the client is the IPv4 address or IPv6
/64, reduced to an HMAC under a per-process random key. IPv6 clients are
also limited per /48, at 16 times the per-client allowance, so rotating
through the /64s of one network does not multiply the limits. Raw IPs are
never stored or logged.

An empty previous-key file means no previous key. `make secrets` creates
`secrets/mailbox_previous_key` empty, and `docker-compose.yml` mounts it, so
rotation needs no compose changes. The procedure is in
[MAINTENANCE.md](MAINTENANCE.md#rotating-the-mailbox-key).

## Message limits (shared by Postfix, tempora-mailer and tempora-api)

Set these to the same values for every service; `docker-compose.yml` does
this from one `.env` entry each.

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_SMTP_MESSAGE_SIZE_LIMIT` | `10485760` | Maximum raw message size in bytes (64 KiB–100 MiB). Domains can set a lower limit (`domains update --max-size`). |
| `TEMPORA_MAX_ATTACHMENT_BYTES` | `10485760` | Largest single decoded attachment stored. Larger ones are counted in `omitted_attachments`. |
| `TEMPORA_MAX_ATTACHMENTS` | `20` | Attachments stored per message (0–200); extras are counted as omitted. |
| `TEMPORA_SMTP_MAX_RECIPIENTS` | `20` | Recipients per message (Postfix and LMTP). |

## tempora-mailer

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_MAILER_HTTP_ADDR` | `:8082` | Health, readiness and authenticated status listener (internal). |
| `TEMPORA_MAILER_LMTP_ADDR` | `:10024` | LMTP listener Postfix delivers accepted mail to (internal `mail` network only). |
| `TEMPORA_MAILER_SOCKETMAP_ADDR` | `:10025` | Postfix socketmap for domain and recipient validation. |
| `TEMPORA_MAILER_POLICY_ADDR` | `:10026` | Postfix policy service enforcing per-domain size limits. |
| `TEMPORA_MAILER_DATA_DIR` | `./data/mailer` (`/data` in Docker) | Data directory (queue DB, spool, parser work files). |
| `TEMPORA_MAILER_DB_PATH` | `$TEMPORA_MAILER_DATA_DIR/mailer.db` | Queue database. |
| `TEMPORA_MAILER_SPOOL_DIR` | `$TEMPORA_MAILER_DATA_DIR/spool` | Raw message spool. |
| `TEMPORA_API_INTERNAL_URL` | `http://127.0.0.1:8081` | Core API internal base URL (`http://api:8081` in Docker). |
| `TEMPORA_MAILER_API_CHECK_INTERVAL` | `30s` | How often API connectivity is probed. |
| `TEMPORA_MAILER_WORKERS` | `2` | Concurrent message processors (1–32). Set by the deployment profile. |
| `TEMPORA_MAILER_MAX_PENDING` | `5000` | Unfinished jobs above which new mail is deferred with `452` (Postfix retries). |
| `TEMPORA_MAILER_MAX_ATTEMPTS` | `12` | Delivery attempts to the API before a job is marked `failed` (≈ 5 h with backoff from 30 s, capped at 1 h). |
| `TEMPORA_MAILER_JOB_RETENTION` | `24h` | How long delivered and dropped jobs are kept for inspection. |
| `TEMPORA_MAILER_FAILED_RETENTION` | `72h` | How long failed jobs and their raw messages are kept for recovery. |
| `TEMPORA_MAILER_SMTP_PROBE_ADDR` | — (`postfix:25` in Docker) | SMTP listener probed every 30 s for a `220` greeting (reported in status and the `smtp.down` alert). Empty disables the probe. |

## Postfix container

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_MX_HOSTNAME` | `localhost` | SMTP hostname (banner/HELO). Must match your MX target. With compose it also becomes `TEMPORA_DOMAIN_EXPECTED_MX` unless that is set, so set a full domain name: the API refuses to start with `TEMPORA_DOMAIN_EXPECTED_MX: invalid domain name "localhost"`. |
| `TEMPORA_MAILER_HOST` | `mailer` | Host name of tempora-mailer on the `mail` network. |
| `TEMPORA_SMTP_TLS_DIR` (compose) | `./secrets/smtp-tls` | Host directory mounted at `/etc/postfix/tls`. When it contains `fullchain.pem` and `privkey.pem`, Postfix offers STARTTLS (TLS 1.2+, strong ciphers, opportunistic); otherwise STARTTLS is off. |
| `TEMPORA_SMTP_LIMIT_EXCEPTIONS` | — | Networks (CIDR, space or comma separated) exempt from Postfix's per-client limits: 10 concurrent connections, 30 connections, 60 messages and 120 recipients per minute. Use for a trusted relay or a load-test generator; never for the open internet in production. |

With Docker Compose, the operational settings in this document (limits,
lifetimes, alerts, retention, admin sessions, worker counts) can be set in
`.env`; `docker-compose.yml` passes them to their container, and an empty
value means the default shown here. Listen addresses and data paths are
fixed by the container layout. `TEMPORA_MAILBOX_KEY_VERSION` and
`TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION` are passed to the api; the key files
are Docker secrets.

## docker compose / deployment (`.env`)

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_VERSION` | `dev` | Image tag. |
| `TEMPORA_IMAGE_PREFIX` | `tempora` | Image repository prefix. |
| `TEMPORA_ABUSE_EMAIL` | — | Public contact address shown on the privacy, terms and abuse pages. Baked into the frontend at build time (rebuild the `web` image after changing it). Until it is set, those pages say that no contact address has been published. |
| `TEMPORA_SITE_ADDRESS` | `:8080` | Public hostname for automatic HTTPS, or `:8080` for local HTTP. |
| `TEMPORA_PREVIEW_SITE_ADDRESS` | `:8090` | Caddy site address for the preview origin: its hostname (automatic HTTPS) or `:8090` for local HTTP. |
| `TEMPORA_PREVIEW_PORT` | `8090` | Host port for the local plain-HTTP preview site. |
| `TEMPORA_HTTP_PORT` / `TEMPORA_HTTPS_PORT` | `80` / `443` | Host ports for the web container. |
| `TEMPORA_SMTP_PORT` | `25` | Host port for SMTP. |
| `TEMPORA_SECRETS_DIR` | `./secrets` | Directory containing secret files. |
| `TEMPORA_*_MEM_LIMIT`, `TEMPORA_*_GOMEMLIMIT`, `TEMPORA_LOG_MAX_*` | see `deploy/profiles/*.env` | Resource limits set by the deployment profile. |
| `TEMPORA_SMTP_PROCESS_LIMIT` | `50` | Postfix `default_process_limit` (5–500): the most concurrent processes per Postfix service, including SMTP sessions. Further connections wait until a process is free. The 1gb profile sets 20, the 4gb profile 100. |
