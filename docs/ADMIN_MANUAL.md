# Administrator manual

Tempora has a web console at `/admin` and a command line inside the API
container. Both use the same services, so a change made in one shows up in
the other, and every change is written to the audit log with the
administrator's name.

There is no public sign-up. Accounts exist only once an operator creates
them with the CLI.

## First administrator

```sh
make secrets                       # creates secrets/admin_key if missing (keeps existing secrets)
docker compose up -d --build
make admin ARGS="users add alice --role=admin"
# Created alice (admin).
# Password (shown once, store it securely): …
```

To choose the password yourself, pipe it in so it never shows up in shell
history or the process list:

```sh
printf '%s\n' "$PASSWORD" | docker compose exec -T api tempora-api admin users add alice --role=admin --password-stdin
```

Then open `https://<your site>/admin` and sign in. With MFA enabled, the
console asks for the six-digit code after the password.

![The admin sign-in page](screenshots/12-admin-sign-in.png)

The screenshots in this manual are real captures from a test installation
(`sh tests/e2e/docs/capture.sh`), which uses the test domains
`alpha.e2e.test` and `beta.e2e.test`.

**Upgrading from an earlier phase:** Docker Compose refuses to start
without `secrets/admin_key`. Run `make secrets` once; it creates only the
files that are missing.

## Roles

| Role | Can |
|---|---|
| `admin` | Everything: domains, mailbox settings, address generation, backups. |
| `viewer` | See every page. All changes are refused (`403 forbidden`), and the console hides or disables the controls. |

Account management (create, delete, change role, reset password, MFA,
unlock) is CLI-only. Someone who has only the web console cannot create
accounts.

## Account commands

```sh
tempora-api admin users list
tempora-api admin users add <username> [--role=admin|viewer] [--password-stdin]
tempora-api admin users passwd <username> [--password-stdin]   # signs out all their sessions
tempora-api admin users role <username> <admin|viewer>
tempora-api admin users mfa enable <username>                  # prints the otpauth:// URI and secret once
tempora-api admin users mfa disable <username>
tempora-api admin users unlock <username>
tempora-api admin users revoke <username>                      # sign out everywhere
tempora-api admin users remove <username>
```

In Docker, prefix commands with `docker compose exec api` or use
`make admin ARGS="users …"`. Every command accepts `--actor=name` for the
audit log (default `cli`).

## Sign-in security

- **Passwords:** at least 12 characters, hashed with argon2id. Generated
  passwords are 24 random characters in dash-separated groups (about 118
  bits).
- **Lockout:** 5 consecutive failures lock the account for 15 minutes.
  `admin users unlock` clears the lock. A locked account gets the same
  "invalid username, password or code" answer as a wrong password, so
  responses don't reveal which accounts exist. Sign-in attempts are also
  rate-limited per client (`TEMPORA_ADMIN_LOGIN_PER_MINUTE`, default 10).
- **MFA:** time-based one-time codes (RFC 6238, 6 digits, 30 seconds, one
  step of clock drift allowed). Secrets are encrypted with AES-256-GCM using
  a key derived from `TEMPORA_ADMIN_KEY`. Without that key, MFA can't be
  enabled. Once enabled, the console asks for the code after the password.
- **Sessions:** a random token in an HttpOnly, `SameSite=Strict` cookie
  (`__Host-tmadmin` over HTTPS). Only its SHA-256 is stored. Sessions end
  after 30 minutes idle (`TEMPORA_ADMIN_IDLE_TIMEOUT`) or 12 hours in total
  (`TEMPORA_ADMIN_SESSION_LIFETIME`). Changing a password, enabling MFA, or
  removing an account ends that account's sessions. A role change applies
  from the next request, because each request reads the account again.
  Admin responses are `Cache-Control: no-store`.
- **CSRF:** every change requires the `X-Tempora-Request` header plus a
  same-origin `Sec-Fetch-Site`/`Origin`, as in the public API.
- **Network allowlist:** set `TEMPORA_ADMIN_ALLOWED_NETWORKS` (for example
  `192.0.2.0/24, 203.0.113.7`, or your VPN's private range) and every admin endpoint answers `404` to
  other clients. Client addresses come from the trusted reverse proxy
  (`TEMPORA_TRUSTED_PROXIES`). Restricting the console to a VPN or office
  network is strongly recommended in production.

## The console

| Page | Shows | Actions (admin role) |
|---|---|---|
| Overview | Active alerts and history; service health; active mailboxes and messages; API traffic, latency, rate limiting and failed authorizations; mail flow (recipient checks, deliveries, queue, recent failures, SMTP listener); database and disk; backups | Back up now |
| Domains | Every domain with health, switches, active addresses, last mail received | Enable/disable, visitor selection, accept/stop mail, DNS check, add, remove |
| Settings | Address generation, mailbox lifetimes and limits, domain selection, limits fixed in the environment | Turn generation on/off, edit or revert lifetimes and limits, change selection and strategy |
| Activity | Audit history (filter by actor or action prefix, paged); recent warnings and errors from the API and the mailer | — |

Disruptive changes (disabling a domain, stopping mail for a domain,
turning off address generation) ask for confirmation first.

The overview refreshes every 30 seconds. Counters held in memory (traffic,
latency, mail flow) restart from zero when a service restarts. Database
figures do not.

### Overview: health and monitoring

![The admin overview](screenshots/13-admin-overview.png)

| Panel | Read it as | Act when |
|---|---|---|
| **Alerts** | Conditions currently outside their thresholds, with recent history | Anything is listed: each alert names its cause ([MONITORING.md](MONITORING.md#alerts)) |
| **Service health** | Readiness of the database and migrations, whether addresses can be created, active mailboxes, stored messages, live streams, receiving domains, mailboxes expired by the retention worker | A dot is red, or *Domains receiving* is 0 |
| **API traffic and abuse** | Requests and server-error rate (5 min), latency p50/p95, addresses created, rate-limited requests, failed mailbox authorizations, admin sign-in failures | Errors above zero persist; rate limiting or failed authorizations jump (see *Abuse controls* below) |
| **Mail flow** (SMTP and queue) | Whether Postfix accepts connections and the mailer reaches the API; recipients accepted and refused as unknown; messages delivered and their p95 time to storage; failures and retries; queue depth; failed jobs kept for recovery | *SMTP unavailable* for more than 30 s after a start, queue depth stays above 0, failed jobs appear ([EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md#operating-the-queue)) |
| **Database and storage** | Database size (with WAL) and schema version, write waits (lock contention), attachment count and size, free disk space, internal errors | Disk free below 20% (the alert fires at 10%), write waits climbing steadily |
| **Backups** | Last successful backup, its file and size, schedule and files kept | It is older than a day, or shows an error |

SMTP activity is measured as the recipient checks and policy requests that
Postfix makes to the mailer, because Postfix itself reports nothing to
Tempora. Everything on this page is also available as Prometheus metrics
([MONITORING.md](MONITORING.md#prometheus-metrics)).

### Domains: management and verification

![The domains page](screenshots/14-admin-domains.png)

| Column or control | Meaning |
|---|---|
| **Health** | Result of the latest DNS check: `healthy`, `degraded`, `failing` or `unknown` (checks off or not yet run) |
| **Active** | Off: no new addresses on this domain; existing ones keep working |
| **Selectable** | Whether visitors can pick it from the domain list |
| **Accepts mail** | Off: Postfix rejects mail for it within 30 seconds |
| **Addresses** | Active addresses on the domain |
| **Last mail** | When mail last arrived for it |
| **Check DNS** | Runs the health check now and shows each finding |
| Bin icon | Removes the domain, only when no address record references it |

To add a domain: type it and choose **Add domain**, then create its MX
record ([DNS_SETUP.md](DNS_SETUP.md)) and use **Check DNS** until it reports
`healthy`. A `failing` domain never receives new addresses; a `degraded`
one only when no healthy domain is available. The health worker re-checks
every domain every 15 minutes and records each status change in the audit
log. Weights, per-domain size limits and the preferred domain are set with
the CLI ([DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md)). The screenshot
shows `unknown` because the test installation has health checks off.

### Settings

![The settings page](screenshots/15-admin-settings.png)

The top three panels are runtime settings (next section). **Set in the
server environment** lists limits that need a restart to change: the admin
network restriction, rate limits, attachment and message sizes, and how
long ended-mailbox records are kept.

### Activity: audit history and recent errors

![The activity page](screenshots/16-admin-activity.png)

The audit history lists every administrative change with actor, action,
target and details; filter it by actor or action prefix (for example
`domain.`). Below it are the latest warnings and errors from the API and
the mail service, so most problems can be diagnosed without shell access.
The screenshot shows a real startup message: the mailer checked Postfix
before Postfix was listening, which resolves at the next check 30 seconds
later.

## Runtime settings

These take effect immediately, without a restart, and are stored in the
database. The environment variables are the defaults used until an
administrator changes them, and again after **Revert to defaults**
(`mailboxes settings --reset`).

| Setting | Default (env) | Bounds |
|---|---|---|
| Address generation | `TEMPORA_GENERATION_ENABLED` | on/off |
| Lifetime and extension step | `TEMPORA_MAILBOX_LIFETIME` | 5 min – 7 days |
| Maximum lifetime | `TEMPORA_MAILBOX_MAX_LIFETIME` | ≥ lifetime, ≤ 30 days |
| Extensions per mailbox | `TEMPORA_MAILBOX_MAX_EXTENSIONS` | 0 – 100 |
| Active addresses per browser | `TEMPORA_MAILBOX_MAX_PER_CLIENT` | 1 – 20 |
| Visitor domain choice, rotation strategy, preferred domain | `TEMPORA_DOMAIN_*` | see [DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md) |

New lifetimes apply to new addresses and to later extensions. They never
shorten an existing mailbox's expiry.

```sh
tempora-api mailboxes settings                                 # show
tempora-api mailboxes settings --lifetime=1h --max-lifetime=12h --max-extensions=5
tempora-api mailboxes settings --generation=false              # emergency stop
tempora-api mailboxes settings --reset
```

Message and attachment size limits, rate limits and retention stay in the
environment (the Settings page lists them). Postfix and the mailer enforce
the message size limit at startup, so changing it needs a restart.

## Abuse controls

| Control | Where | Effect |
|---|---|---|
| Address generation switch | *Settings*, or `mailboxes settings --generation=false` | Stops all new addresses; existing mailboxes keep working |
| Per-client creation limit | `TEMPORA_RATE_CREATE_PER_HOUR`, `TEMPORA_RATE_CREATE_BURST` | Refuses creation with `429` beyond the limit |
| Active addresses per browser | *Settings* | Caps how many addresses one browser holds at once |
| General API limit | `TEMPORA_RATE_API_PER_MINUTE` | Caps requests per client |
| Failed authorization limit | `TEMPORA_RATE_AUTH_FAILURES_PER_MINUTE` | Blocks clients that guess mailbox credentials |
| Per-domain switches | *Domains* | Take a misused or blocklisted domain out of rotation, or stop its mail |
| SMTP limits | Postfix (per client: 10 concurrent connections, 30 connections, 60 messages and 120 recipients per minute) | Slows mail floods |

Watch *Rate limited*, *Failed mailbox auth* and *Unknown recipients* on the
overview; the `abuse.auth_failures` and `smtp.rejections` alerts fire on
spikes. Clients are identified by an HMAC of their IPv4 address or IPv6
/64, never stored raw.

## Retention settings

| Data | Kept | Setting |
|---|---|---|
| Mailbox | Its lifetime (runtime setting) | *Settings* |
| Messages and attachments | Until the mailbox ends | — |
| Ended-mailbox records (address only, no content) | 30 days | `TEMPORA_MAILBOX_TOMBSTONE_RETENTION` |
| Finished queue jobs | 24 hours | `TEMPORA_MAILER_JOB_RETENTION` |
| Failed queue jobs | 72 hours | `TEMPORA_MAILER_FAILED_RETENTION` |
| Domain health history | 90 days | `TEMPORA_DOMAIN_HEALTH_HISTORY` |
| Database backups | Newest 7 | `TEMPORA_BACKUP_KEEP` |

The retention worker runs every minute; *Expired (since start)* on the
overview counts its work. Lifecycle diagram:
[diagrams/cleanup-lifecycle.md](diagrams/cleanup-lifecycle.md).

## Alerts

Alerts appear at the top of the overview and are logged. To receive them
elsewhere, set `TEMPORA_ALERT_WEBHOOK_URL` to an endpoint that accepts a
JSON POST; each firing and resolution is sent there. Rules and thresholds
(`TEMPORA_ALERT_*`) are listed in [MONITORING.md](MONITORING.md#alerts).

## Emergency procedures

| Situation | Do |
|---|---|
| Abuse spike (mass address creation) | Turn off address generation (Settings, or `mailboxes settings --generation=false`). Existing mailboxes keep working. Check *Rate limited* on the overview. |
| A domain is blocklisted or misused | Disable it (no new addresses). If its mail must stop, also turn off *Accepts mail*; Postfix then rejects it within 30 seconds. |
| Suspected administrator compromise | `admin users revoke <name>` and `admin users passwd <name>`; review the audit history filtered by that actor. |
| Locked out of the console | `admin users unlock <name>` or `admin users passwd <name>` from the server. |
| Lost authenticator | `admin users mfa disable <name>`, sign in, re-enable. |

## Audit log

Every change made through the console or the CLI is recorded with actor,
action, target and non-sensitive details. Events include
`admin.login`, `admin.login_failed`, `admin.logout`, `admin_user.*`,
`domain.*`, `settings.*`, `backup.run`, and the domain health changes
recorded by the health worker. Passwords, codes, tokens, mailbox
credentials and message content never appear. View the log under
*Activity*, or with `tempora-api audit [--limit n]`.

## Backup and restore

The API snapshots the database every day (*Backups* panel; **Back up now**
takes one immediately). Those snapshots stay on the server. For recovery
from losing the server, an operator with shell access runs
`deploy/scripts/backup.sh`, which also saves attachments, secrets and
configuration, and keeps the archive elsewhere. Restoring uses
`deploy/scripts/restore.sh`. Both are described in
[BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md).
