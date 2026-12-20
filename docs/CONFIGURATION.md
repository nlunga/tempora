# Configuration

Tempora is configured in four layers. This page explains how they combine
and covers the common configuration tasks. Every individual variable is
listed in [ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md).

## The four layers

| Layer | Where | Holds | Applied |
|---|---|---|---|
| 1. Deployment profile | `deploy/profiles/{1gb,2gb,4gb}.env` | Memory limits, Go memory limits, worker counts, read connections, Postfix process limit, log rotation | On `make up PROFILE=…` (container recreate) |
| 2. Environment | `.env` | Hostnames, origins, domains, limits, retention, alerts, backups, logging | On container recreate (`make up`) |
| 3. Secrets | `secrets/` (Docker secrets) | Internal token, mailbox key, previous mailbox key, admin key, SMTP TLS certificate | On container recreate |
| 4. Runtime settings | Core database (`system_settings`) | Address generation, mailbox lifetimes and limits, domain selection | Immediately, from the admin console or CLI |

**Order of precedence.** The Makefile passes `--env-file .env` then
`--env-file deploy/profiles/$PROFILE.env`. A variable set in both takes the
profile's value. Keep sizing variables in the profile and everything else
in `.env`. Runtime settings override their environment defaults until an
administrator chooses *Revert to defaults*.

**Unset means default.** `docker-compose.yml` passes each variable with a
default (`${VAR:-default}`). An empty value in `.env` also means the
default. Listen addresses and data paths are fixed by the container layout
and are not meant to be changed in Docker.

**Validation.** Both services validate every variable at startup and refuse
to start with a clear message if a value is malformed or out of range, for
example:

```
tempora-api: invalid configuration:
TEMPORA_MAILBOX_LIFETIME: 1m0s is outside the allowed range [5m0s, 168h0m0s]
```

Check
`docker compose logs api mailer` after changing configuration.

## Applying a change

| Changed | Do |
|---|---|
| `.env` or the profile | `make up PROFILE=2gb` (recreates only containers whose configuration changed) |
| `TEMPORA_ABUSE_EMAIL` | Rebuild the frontend: `make up` rebuilds images; it is baked in at build time |
| A secret file | `docker compose up -d --force-recreate api` (or the service that uses it) |
| SMTP TLS certificate | `docker compose restart postfix` |
| Runtime settings | Nothing: they apply on the next request |
| Domains | Nothing: the API reads them on every use; Postfix sees changes within 30 s |

## Common tasks

### Public hostnames and HTTPS

```sh
TEMPORA_SITE_ADDRESS=tempora.example.com          # Caddy obtains a certificate
TEMPORA_APP_ORIGIN=https://tempora.example.com
TEMPORA_PREVIEW_SITE_ADDRESS=tempora-view.example.net
TEMPORA_PREVIEW_ORIGIN=https://tempora-view.example.net
```

The app and preview must be different hosts, and should be different
registrable domains ([EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md)).
Leaving `TEMPORA_PREVIEW_ORIGIN` empty turns HTML previews off; messages
are then shown as text only.

### Mailbox lifetime

Defaults in `.env`, changeable at runtime:

```sh
TEMPORA_MAILBOX_LIFETIME=2h          # first lifetime and each extension
TEMPORA_MAILBOX_MAX_LIFETIME=24h     # hard cap from creation
TEMPORA_MAILBOX_MAX_EXTENSIONS=3
TEMPORA_MAILBOX_MAX_PER_CLIENT=5     # active addresses per browser
```

At runtime, use *Settings* in the console or the CLI:

```sh
docker compose exec api tempora-api mailboxes settings --lifetime=1h --max-lifetime=12h
docker compose exec api tempora-api mailboxes settings --reset
```

New values apply to new mailboxes and later extensions; they never shorten
an existing mailbox.

### Abuse limits

```sh
TEMPORA_RATE_CREATE_PER_HOUR=10      # address creations per client per hour
TEMPORA_RATE_CREATE_BURST=5
TEMPORA_RATE_API_PER_MINUTE=300      # other API requests per client
```

A client is an IPv4 address or an IPv6 /64. Behind Caddy the real client
address comes from `X-Forwarded-For`, which the API trusts only from
private networks by default (`TEMPORA_TRUSTED_PROXIES`). The emergency stop
for address generation is a runtime setting (*Settings* → *Address
generation*).

### Message size

```sh
TEMPORA_SMTP_MESSAGE_SIZE_LIMIT=10485760   # whole message, bytes
TEMPORA_MAX_ATTACHMENT_BYTES=10485760      # one attachment
TEMPORA_MAX_ATTACHMENTS=20
```

Postfix, the mailer and the API all read these, so one `.env` entry
configures all three. A domain can have a lower limit
(`tempora-api domains update <domain> --max-size=…`).

### Retention

```sh
TEMPORA_RETENTION_INTERVAL=1m                 # how often expired mailboxes are swept
TEMPORA_MAILBOX_TOMBSTONE_RETENTION=720h      # ended-mailbox records (no content)
TEMPORA_MAILER_JOB_RETENTION=24h              # finished queue jobs
TEMPORA_MAILER_FAILED_RETENTION=72h           # failed queue jobs, kept for recovery
```

Messages and attachments are deleted when their mailbox ends. What each
retention covers: [DATABASE.md](DATABASE.md#retention-worker) and
[diagrams/cleanup-lifecycle.md](diagrams/cleanup-lifecycle.md).

### Admin console access

```sh
# Your VPN or office range and one fixed address (documentation examples).
TEMPORA_ADMIN_ALLOWED_NETWORKS=192.0.2.0/24,198.51.100.7
TEMPORA_ADMIN_IDLE_TIMEOUT=30m
TEMPORA_ADMIN_SESSION_LIFETIME=12h
```

Clients outside the allowlist get `404` from every admin endpoint.

### Alerts and backups

```sh
TEMPORA_ALERT_WEBHOOK_URL=https://hooks.example.com/tempora
TEMPORA_BACKUP_INTERVAL=24h
TEMPORA_BACKUP_KEEP=7
```

See [MONITORING.md](MONITORING.md#alerts) and
[BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md).

### Logging

```sh
TEMPORA_LOG_FORMAT=json    # or text
TEMPORA_LOG_LEVEL=info     # debug, info, warn, error
```

Logs never contain message content, mailbox credentials, email addresses
or client IP addresses at any level. Docker rotates them by size
(`TEMPORA_LOG_MAX_SIZE`, `TEMPORA_LOG_MAX_FILES` in the profile).

## Deployment profiles

The profile is the sizing layer. Choose the one that matches the server's
memory; [PERFORMANCE.md](PERFORMANCE.md#deployment-profiles) shows what
each was measured to handle. To customise, copy a profile:

```sh
cp deploy/profiles/2gb.env deploy/profiles/custom.env
make up PROFILE=custom
```

Container memory limits are measured peaks plus headroom. Lowering them
below the measured peaks in [BENCHMARKS.md](BENCHMARKS.md) risks the kernel
killing a container under load.

## Secrets

`make secrets` (`deploy/scripts/generate-secrets.sh`) creates any missing
file in `secrets/` and never overwrites an existing one:

| File | Purpose | If lost |
|---|---|---|
| `internal_token` | Authenticates the mailer to the API | Generate a new one and recreate both services; nothing else is affected |
| `mailbox_key` | Verifies every mailbox credential (HMAC key) | Every existing mailbox becomes unreadable; new ones work |
| `mailbox_previous_key` | Previous mailbox key during a rotation; empty otherwise | Mailboxes created before the rotation become unreadable |
| `admin_key` | Encrypts administrators' MFA secrets | Administrators with MFA must have it reset (`admin users mfa disable`) |
| `smtp-tls/` | Optional STARTTLS certificate | Postfix runs without STARTTLS until replaced |

Files are mode 0444 inside a 0700 directory, readable by the unprivileged
container users through the bind mount. Never commit `secrets/` or `.env`
(both are git-ignored), and back them up
([BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md)). Rotating the mailbox key
without logging anyone out is described in
[MAINTENANCE.md](MAINTENANCE.md#rotating-the-mailbox-key).
