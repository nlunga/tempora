# Managing receiving domains

Tempora serves several receiving domains at once. Manage them in the admin
console (`/admin` → *Domains*: enable/disable, visitor selection, accepting
mail, DNS check, add, remove; see [ADMIN_MANUAL.md](ADMIN_MANUAL.md)) or
with the `tempora-api` CLI inside the api container, which also covers
weights, per-domain size limits and the preferred domain. Both use the same
services. Every change is recorded in the audit log with the
administrator's name and takes effect immediately, with no restart.

```sh
make domains ARGS="list"                       # shortcut for:
docker compose exec api tempora-api domains list
docker compose exec api tempora-api help       # full command reference
```

For DNS records, see [DNS_SETUP.md](DNS_SETUP.md).

## Adding domains

Domains in `TEMPORA_DOMAINS` are created at startup if missing. Startup
never modifies or removes an existing domain, so changes made with the CLI
survive restarts. To add a domain at runtime:

```sh
tempora-api domains add mail.example                   # checks DNS and prints findings
tempora-api domains add mail.example --weight=50 --selectable=false
tempora-api domains add staging.test --health-check=false --skip-check
```

`add` runs the DNS check immediately. The domain is created even if the
check fails, so you can add it before changing DNS. A failing domain gets
no new addresses until it turns healthy.

## Domain settings

| Option | Effect |
|---|---|
| `--selectable=false` | Hidden from visitors' domain picker. Still used for automatic assignment |
| `--weight=n` | Share of automatic assignment under `weighted_random`. `0` removes it from automatic assignment entirely; it stays user-selectable |
| `--accepts-mail=false` | **Stop receiving.** Mail for the domain is rejected, even for existing mailboxes |
| `--health-check=false` | Skip automatic DNS checks (for domains with no public DNS). Set health manually with `set-health` |
| `--max-size=bytes` | Per-domain message size limit (`0` = global limit). Enforced when the email engine arrives in Phase 5 |

```sh
tempora-api domains update mail.example --weight=200
tempora-api domains show mail.example     # details + recent health changes
```

## Turning domains on and off

| Command | New addresses | Existing mailboxes receive |
|---|---|---|
| `domains disable <d>` | No | Yes, until they expire |
| `domains disable <d> --stop-receiving` | No | **No**, mail is rejected |
| `domains enable <d>` | Yes | Unchanged; after `--stop-receiving`, also run `update <d> --accepts-mail=true` |

Disabling one domain never affects the others. To stop all address
creation, use the global switch `TEMPORA_GENERATION_ENABLED=false`.

`domains remove <d>` deletes a domain only if no address records reference
it, including ended mailboxes kept for `TEMPORA_MAILBOX_TOMBSTONE_RETENTION`.
That guarantees an address is never reissued to someone else. To retire a
domain that is in use, disable it and remove it after the retention period.

## How a domain is chosen for a new mailbox

1. **Eligibility.** Only domains that are `active`, accepting mail, and not
   `failing` are ever considered.
2. **Visitor choice.** If user selection is on and the visitor picked an
   eligible, selectable domain, that domain is used. If the picked domain
   is not available, the request fails with `domain_unavailable`; it is
   never quietly moved to another domain.
3. **Health tiers.** Automatic assignment uses healthy and not-yet-checked
   domains. Degraded domains are used only when nothing better is
   available.
4. **Strategy**, within that tier:

| Strategy | Behaviour |
|---|---|
| `least_recently_used` (default) | Cycles through domains evenly |
| `weighted_random` | Random, in proportion to each domain's weight |
| `preferred` | Always the preferred domain while it is eligible, otherwise `least_recently_used` |

```sh
tempora-api domains settings                                   # show current
tempora-api domains settings --strategy=weighted_random
tempora-api domains settings --strategy=preferred --preferred=mail.example
tempora-api domains settings --user-selection=false            # automatic only
tempora-api domains settings --reset                           # back to env defaults
```

Environment variables (`TEMPORA_DOMAIN_STRATEGY`, `TEMPORA_DOMAIN_PREFERRED`,
`TEMPORA_DOMAIN_USER_SELECTION`) set the defaults. Values saved with
`domains settings` override them until `--reset`.

## Health

See [DNS_SETUP.md → What health means](DNS_SETUP.md#what-health-means).

```sh
tempora-api domains check mail.example           # run checks now (works for any domain)
tempora-api domains set-health staging.test healthy --detail="DNS managed manually"
```

Status changes are logged by the api (`domain health changed`) and kept as
history (`domains show`) for `TEMPORA_DOMAIN_HEALTH_HISTORY` (default 90
days).

## Audit log

```sh
tempora-api audit --limit=50
```

Or *Activity* in the admin console, filterable by actor and action. Records who (`--actor`, default `cli`), what, which domain and the changed
values. Secrets and message content are never recorded.
