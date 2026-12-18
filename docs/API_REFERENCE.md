# API reference

The authoritative description of the public API is the OpenAPI 3.1 document
[`api/openapi.yaml`](../api/openapi.yaml). It covers every endpoint, request
and response schema, authentication requirement and error code. A test
(`TestRoutesAreDocumented`) fails if an endpoint exists in code but not in
the spec.

View it locally with any OpenAPI viewer, for example:

```sh
docker run --rm -p 8089:80 -v "$PWD/api:/usr/share/nginx/html/spec:ro" \
  -e SPEC_URL=spec/openapi.yaml redocly/redoc
# then open http://localhost:8089
```

Validate it:

```sh
docker run --rm -v "$PWD/api:/spec:ro" redocly/cli:2.12.3 lint /spec/openapi.yaml
```

## Quick tour

```sh
B=http://localhost:8088/api/v1
H='X-Tempora-Request: 1'          # required on POST/PUT/PATCH/DELETE

# Create a mailbox (the credential is stored in the cookie jar, never printed)
curl -s -c jar -b jar -H "$H" -X POST $B/addresses
# {"data":{"id":"…","address":"k7m2qx9fa4hd@alpha.example", …}}

curl -s -b jar $B/inbox/<id>                     # list messages
curl -s -b jar $B/messages/<messageId>           # read one (marks read)
curl -s -b jar -OJ $B/attachments/<attachmentId> # download an attachment
curl -s -b jar -c jar -H "$H" -X POST $B/addresses/<id>/refresh   # extend
curl -s -b jar -c jar -H "$H" -X DELETE $B/addresses/<id>         # delete
```

## Live updates

`GET /api/v1/events` is a [Server-Sent Events](https://html.spec.whatwg.org/multipage/server-sent-events.html)
stream covering **every** mailbox the browser holds, so one connection serves
all tabs' addresses. Events carry identifiers only; clients refetch the inbox
through the authorized endpoints, so a stream never contains message content.

```text
retry: 5000
event: ready
data: {"address_ids":["4rh8kst5g2kxndj7f9r6p93qqw"]}

event: message
data: {"kind":"message","address_id":"4rh8…","message_id":"06h8…"}

event: changed
data: {"kind":"changed","address_id":"4rh8…"}
```

- `message`: a new message was stored. `changed`: messages were deleted or
  marked read, or the mailbox was deleted.
- `204` when the browser holds no active mailbox (reconnect after creating one).
- `429` when the server-wide or per-client stream limit is reached; the web
  app then falls back to polling.
- A comment line is sent every 25 s. The server closes the stream after 10
  minutes, or when the first mailbox expires, and the client reconnects.

The web app keeps no connection open for inactive users: the stream is closed
when the tab has been hidden for 30 s or the device goes offline, and it
resyncs when the tab is visible again.

## HTML messages

`GET /messages/{id}` never returns HTML. For a message without a plain-text
part it converts the HTML to text server-side (scripts, styles and images
dropped; links kept as `text <url>` for http(s) and mailto only) and sets
`text_from_html: true`.

To show the HTML, request a single-use preview link and frame it with the
returned sandbox:

```sh
curl -s -b jar -H "$H" -X POST $B/messages/<messageId>/preview \
  -H 'Content-Type: application/json' -d '{"remote_images": false}'
# {"data":{"url":"https://preview.example/v/…","expires_at":"…",
#          "sandbox":"allow-popups allow-popups-to-escape-sandbox","remote_images":false}}
```

The URL opens once and expires within 60 seconds. `409 no_html` means the
message has no HTML version, and `503 preview_unavailable` means the server
has no preview origin configured. See
[EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md).

## Administration API

`/api/v1/admin/*` serves the admin console (tag *Administration* in the
spec). It uses its own session cookie (`__Host-tmadmin`), unrelated to
mailbox cookies, and the same CSRF rule. Responses are never cached. With
`TEMPORA_ADMIN_ALLOWED_NETWORKS` set, clients outside those networks get
`404`. See [ADMIN_MANUAL.md](ADMIN_MANUAL.md).

```sh
A='-b admin.jar -c admin.jar -H X-Tempora-Request:1 -H Content-Type:application/json'
curl -s $A -d '{"username":"alice","password":"…"}' $B/admin/session
# 401 {"error":{"code":"mfa_required",…}}  → repeat with "code":"123456"
curl -s $A $B/admin/overview                                # health, traffic, mail flow, alerts
curl -s $A "$B/admin/audit?action=domain.&limit=20"          # next page: &before=<next_cursor>
curl -s $A -X PATCH -d '{"status":"disabled"}' $B/admin/domains/beta.example
curl -s $A -X PATCH -d '{"generation_enabled":false}' $B/admin/settings/mailbox
curl -s $A -X POST $B/admin/backups
curl -s $A -X DELETE $B/admin/session
```

| HTTP | `code` | Meaning |
|---|---|---|
| 401 | `unauthenticated` | No valid admin session (sign in again) |
| 401 | `invalid_credentials`, `mfa_required` | Wrong username, password or code, or a locked account (same answer); a code is needed |
| 403 | `forbidden` | The viewer role can't make changes |
| 404 | `not_found` | Outside the admin network allowlist |
| 409 | `domain_exists`, `domain_in_use`, `backup_running` | Conflicts |
| 422 | `invalid_domain`, `invalid_settings`, `invalid_status` | Validation (the message says what to fix) |
| 503 | `mfa_unavailable`, `backups_unavailable` | `TEMPORA_ADMIN_KEY` not configured; backups not configured |

## Error codes

| HTTP | `code` | Meaning |
|---|---|---|
| 400 | `invalid_parameter`, `invalid_json` | Malformed input |
| 403 | `csrf_rejected` | Missing `X-Tempora-Request` header or cross-origin request |
| 404 | `mailbox_not_found`, `message_not_found`, `attachment_not_found`, `not_found` | Unknown **or unauthorized** (indistinguishable by design) |
| 409 | `mailbox_limit_reached`, `extension_limit`, `no_html` | Per-client mailbox limit; lifetime cannot be extended |
| 410 | `mailbox_expired` | Mailbox expired (only shown to the credential holder) |
| 413 | `body_too_large` | Body over 16 KiB |
| 415 | `unsupported_media_type` | Body is not `application/json` |
| 422 | `domain_unavailable` | Requested domain cannot be used |
| 429 | `rate_limited` | See `Retry-After` |
| 500 | `internal_error` | Unexpected error (details are logged with `request_id`) |
| 503 | `generation_disabled`, `no_domain_available`, `preview_unavailable` | Creation temporarily unavailable |

The internal API (email engine → core backend) is documented in
[ARCHITECTURE.md](ARCHITECTURE.md#internal-communication).
