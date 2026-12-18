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

## Error codes

| HTTP | `code` | Meaning |
|---|---|---|
| 400 | `invalid_parameter`, `invalid_json` | Malformed input |
| 403 | `csrf_rejected` | Missing `X-Tempora-Request` header or cross-origin request |
| 404 | `mailbox_not_found`, `message_not_found`, `attachment_not_found`, `not_found` | Unknown **or unauthorized** (indistinguishable by design) |
| 409 | `mailbox_limit_reached`, `extension_limit` | Per-client mailbox limit; lifetime cannot be extended |
| 410 | `mailbox_expired` | Mailbox expired (only shown to the credential holder) |
| 413 | `body_too_large` | Body over 16 KiB |
| 415 | `unsupported_media_type` | Body is not `application/json` |
| 422 | `domain_unavailable` | Requested domain cannot be used |
| 429 | `rate_limited` | See `Retry-After` |
| 500 | `internal_error` | Unexpected error (details are logged with `request_id`) |
| 503 | `generation_disabled`, `no_domain_available` | Creation temporarily unavailable |

The internal API (email engine → core backend) is documented in
[ARCHITECTURE.md](ARCHITECTURE.md#internal-communication).
