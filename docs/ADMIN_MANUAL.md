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

Then open `https://<your site>/admin` and sign in.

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
  `10.0.0.0/8, 203.0.113.7`) and every admin endpoint answers `404` to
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
| Visitor domain choice, rotation strategy, preferred domain | `TEMPORA_DOMAIN_*` | see [DOMAINS.md](DOMAINS.md) |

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

## Backups

See [MONITORING.md](MONITORING.md#backups).
