# Email infrastructure

How Tempora receives email, what it guarantees, and how to operate and
recover it. Tempora only receives: it sends no mail, relays nothing and
never bounces after accepting a message. DNS for receiving domains is in
[DNS_SETUP.md](DNS_SETUP.md); diagrams:
[email receiving flow](diagrams/email-receiving-flow.md),
[message processing](diagrams/message-processing.md).

## Components and ports

| Component | Listens on | Network | Role |
|---|---|---|---|
| Postfix (`postfix` container) | `:25` (published), IPv4 only | `edge`, `mail` | SMTP with senders, limits, TLS |
| tempora-mailer socketmap | `mailer:10025` | `mail` | Is this domain ours? Is this recipient live? |
| tempora-mailer policy service | `mailer:10026` | `mail` | Size checks at RCPT and end of DATA |
| tempora-mailer LMTP | `mailer:10024` | `mail` | Receives accepted messages from Postfix |
| tempora-mailer status | `mailer:8082` | `core` | Health, queue and traffic for the API (token required) |
| tempora-api internal API | `api:8081` | `core` | Recipient lookups and message ingest (token required) |

Postfix's configuration is `deploy/postfix/main.cf`, adjusted at startup
by `deploy/postfix/entrypoint.sh` (hostname, size limit, process limit,
limit exceptions, STARTTLS). Local delivery, relaying and all outbound
transports are disabled there. The design rationale is in [ARCHITECTURE.md](ARCHITECTURE.md#email-flow-implemented-in-phase-5).

## Path of a message

1. **SMTP (Postfix, port 25).** For each `RCPT TO`, Postfix asks
   tempora-mailer's **socketmap** (`mailer:10025`) whether the domain is ours
   and whether the recipient is an active mailbox. The mailer asks the core
   API (`GET /internal/v1/domains/{name}`, `GET /internal/v1/recipients/{address}`).
   Then the **policy service** (`mailer:10026`) checks the declared size
   against the domain's limit.
2. **End of DATA.** The policy service checks the actual size again.
   Postfix enforces the global `message_size_limit` itself.
3. **LMTP (`mailer:10024`).** Postfix hands the accepted message to the
   mailer, which streams it to the spool, fsyncs it, records one job per
   recipient in its queue database and **only then** replies `250`.
4. **Processing.** A bounded worker pool claims due jobs with a 5-minute
   lease, parses the MIME structure with strict limits, and streams the
   result to the core API as a multipart upload (`POST /internal/v1/messages`).
5. **Storage (core API).** The API re-validates everything, writes attachment
   files (temp file, fsync, rename), then inserts the message and its
   attachment rows in one transaction, only if the mailbox is still active.

## What the SMTP sender sees

| Situation | Reply | Stage |
|---|---|---|
| Active mailbox on a configured, mail-accepting domain | `250` | RCPT |
| Unknown, expired or deleted mailbox on our domain | `550 5.1.1` | RCPT |
| Domain not ours | `554 5.7.1 Relay access denied` | RCPT |
| Declared `SIZE` over the global limit | `552 5.3.4` | MAIL |
| Declared `SIZE` over a domain's lower limit | `552 5.3.4` | RCPT |
| Actual size over a domain's lower limit | `552 5.3.4` | end of DATA |
| Core API unreachable during the lookup | `451 4.3.0` (sender retries) | RCPT |
| Mailer queue over `TEMPORA_MAILER_MAX_PENDING`, or spool write fails | `4xx` from LMTP; Postfix keeps the message and retries | after DATA |

Validation **fails closed**: if the recipient cannot be confirmed, mail is
deferred, never accepted blindly. Postfix cannot send mail at all
(`default_transport = error`, `bounce_queue_lifetime = 0`), so no step can
produce backscatter.

## Delivery guarantees

- **No acknowledged loss.** `250` is only sent after the raw message is
  fsynced to the spool, the directory entry is fsynced, and the queue rows are
  committed. A crash before that makes Postfix retry; a crash after it
  leaves a durable job.
- **At-least-once processing, exactly-once storage.** A job whose worker dies
  is reclaimed when its lease expires. The API deduplicates on
  `(mailbox, ingest_key)`, where `ingest_key` is the SHA-256 of the raw
  message, so retries and Postfix redeliveries never create duplicates.
- **Per-recipient outcomes.** A message for several recipients becomes one
  job each. One mailbox expiring does not affect the others.
- **Mail keeps flowing while the API restarts.** Messages already accepted
  wait in the queue and retry with exponential backoff (30 s, doubling, capped
  at 1 h). New mail is deferred with `451` until the API is back, because
  recipients cannot be validated without it.

## Job states

| State | Meaning | Raw message kept? |
|---|---|---|
| `queued` | Waiting for a worker | yes |
| `processing` | Leased by a worker | yes |
| `retry` | Temporary failure (API down, 5xx, 429, timeout); scheduled again | yes |
| `delivered` | Stored (or already stored) | no |
| `dropped` | Mailbox ended after Postfix accepted the message (normal for disposable mail) | no |
| `failed` | Rejected as invalid (400/413), spool file missing, or retries exhausted | **yes**, for recovery |

A wrong internal token or contract mismatch (401/403/426) is a deployment
error, not a property of the message, so those jobs keep retrying instead of
failing.

## Limits

| Limit | Default | Where |
|---|---|---|
| Raw message size | 10 MiB (`TEMPORA_SMTP_MESSAGE_SIZE_LIMIT`) | Postfix, LMTP, API |
| Per-domain size | none (`domains update --max-size`) | policy service |
| Recipients per message | 20 | Postfix, LMTP |
| Stored attachments per message | 20 (`TEMPORA_MAX_ATTACHMENTS`) | parser, API |
| Single attachment | 10 MiB (`TEMPORA_MAX_ATTACHMENT_BYTES`) | parser, API |
| Text body / HTML body | 1 MiB / 4 MiB, then truncated with a notice | parser, API |
| MIME parts / nesting depth | 200 / 12 | parser |
| Header block | 256 KiB | parser |
| Pending jobs | 5000 (`TEMPORA_MAILER_MAX_PENDING`) | LMTP |

Attachments beyond these limits are not stored. They are counted in the
message's `omitted_attachments` so the UI can say so. Malformed messages are
never rejected after acceptance: the parser keeps whatever it can read and
falls back to showing the raw text.

The mailer caches domain lookups for 30 seconds, so a change to a domain's
status or size limit can take up to 30 seconds to reach SMTP. Recipient
lookups are not cached.

## Attachments and safety

- File names are sanitised: path components, control and invisible
  formatting characters (such as right-to-left overrides) are removed, and
  length is capped. Stored files are named by random keys, never by user input.
- Downloads (`GET /api/v1/attachments/{id}`) require the mailbox credential
  and return the same 404 as a missing attachment for anyone else. They are
  always `Content-Disposition: attachment`, `nosniff`, `Cache-Control:
  private, no-store`, and sandboxed by CSP. Only an allowlist of passive types
  keeps its declared content type; HTML, SVG, scripts and unknown types are
  served as `application/octet-stream`.
- Files whose database rows are gone (expired, deleted, or an interrupted
  upload) are removed by the orphan sweep every 15 minutes.

## Operating the queue

All commands run inside the mailer container:

```sh
docker compose exec mailer tempora-mailer queue stats
docker compose exec mailer tempora-mailer queue list --state=failed
docker compose exec mailer tempora-mailer queue show <job-id>
docker compose exec mailer tempora-mailer queue retry <job-id>...
docker compose exec mailer tempora-mailer queue retry --all-failed
```

The authenticated status endpoint (`GET /internal/v1/status` on `mailer:8082`)
reports job counts per state, the age of the oldest unfinished job, recent
failed or retrying jobs (error text only), API reachability, the SMTP
listener probe (`smtp`), mail-flow counters (`traffic`: recipient checks,
domain-table lookups, LMTP results, deliveries, size rejections, delivery
latency), and the latest warnings and errors (`logs`). The core API reads it
for the admin console and alerts, which is the easiest place to watch the
queue; see [MONITORING.md](MONITORING.md). Prometheus metrics are served at
`/internal/v1/metrics` behind the same token.

### Recovery procedures

| Symptom | Action |
|---|---|
| `failed` jobs after an API outage longer than the retry budget | Fix the API, then `queue retry --all-failed`. |
| `failed` with `invalid message upload` or `too large` | Inspect with `queue show`. These are usually genuinely bad messages; they are purged after `TEMPORA_MAILER_FAILED_RETENTION`. |
| `retry` jobs piling up and `api.reachable=false` in status | The API is down or the internal token differs between services. Check `docker compose logs api mailer`. |
| Senders get `451` for valid addresses | The mailer cannot reach the API (see above). Mail is not lost: senders retry. |
| Senders get `452` | The queue reached `TEMPORA_MAILER_MAX_PENDING`. Check why workers are not draining (API down, slow disk). |

### Housekeeping

Every 10 minutes the mailer removes delivered and dropped jobs older than
`TEMPORA_MAILER_JOB_RETENTION`, failed jobs older than
`TEMPORA_MAILER_FAILED_RETENTION`, spool files no job references, and stale
parser work directories.

## Testing it locally

With the stack running (`make up`, SMTP on `TEMPORA_SMTP_PORT`), create a
mailbox and send to it from any SMTP client, for example:

```sh
curl -s -c jar -H 'X-Tempora-Request: 1' -X POST http://localhost:8088/api/v1/addresses
python3 - <<'EOF'
import smtplib
from email.message import EmailMessage
m = EmailMessage()
m["From"], m["To"], m["Subject"] = "me@example.org", "<address from above>", "Hello"
m.set_content("It works.")
with smtplib.SMTP("localhost", 2525) as s:
    s.send_message(m)
EOF
```

Receiving mail from the internet additionally requires a public server, an
open port 25 and MX records; see [DNS_SETUP.md](DNS_SETUP.md). That is set
up in the deployment phase.
