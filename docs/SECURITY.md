# Security model and hardening guide

This document is Tempora's threat model, the controls that answer it, and
the steps an operator takes to deploy securely. Findings from the Phase 9
review, with their severity and status, are in
[SECURITY_REVIEW.md](SECURITY_REVIEW.md).

No software is free of vulnerabilities, and Tempora isn't either. Report
suspected issues to the operator's abuse contact (shown on the site's
abuse page).

## Assets

| Asset | Why it matters |
|---|---|
| Mailbox access tokens | Whoever holds one reads that inbox (verification codes, password resets). |
| Message content and attachments | Third-party mail, often containing account links and codes. |
| Administrator credentials and sessions | Control over domains, generation and settings. |
| Service secrets (`internal_token`, `mailbox_key`, `admin_key`) | Forge internal calls, verify mailbox tokens, decrypt MFA secrets. |
| Domain reputation and the SMTP edge | Abuse could get domains blocklisted or the host used for spam. |
| Availability | A disposable inbox is useless if mail can't arrive in time. |

## Trust boundaries and attack surface

```
Internet ──► Caddy (80/443) ──► tempora-api public :8080 ──► core SQLite
   │            └─► preview site ──► tempora-api preview :8082 (ticket only)
   └──► Postfix (25) ──► tempora-mailer (socketmap/policy/LMTP, mail network)
                              └─► tempora-api internal :8081 (service token, core network)
```

| Boundary | Exposed to | Controls |
|---|---|---|
| Public API via Caddy | Anyone | Capability tokens per mailbox, CSRF rule, strict JSON decoding with size limits, rate limits, generic errors, `no-store` |
| Admin API (same origin) | Anyone unless allowlisted | Separate session cookie, argon2id, lockout, TOTP (single use), roles, optional network allowlist (`404`), audit log |
| Preview origin | Anyone with a ticket | Separate registrable domain, single-use 60 s tickets, allowlist sanitiser, CSP `sandbox`, sandboxed iframe, no cookies |
| SMTP (Postfix) | Any mail server | Receive-only, no relaying, live recipient validation, size limits, per-client connection/message/recipient rate limits, optional STARTTLS |
| Mailer listeners | Postfix only (internal `mail` network) | Network isolation, bounded protocol parsers |
| Internal API | Mailer only (internal `core` network) | Bearer service token (constant-time), contract version, never proxied |
| Admin CLI | Host shell users | Requires `docker compose exec`; host access is outside Tempora's control |

## Threats and controls

| Threat | Controls (where) |
|---|---|
| **Reading another person's inbox (IDOR)** | Every inbox, message and attachment request is authorized against the mailbox token in that mailbox's own cookie (`mailbox.Authorize`, `httpapi.authorizeOwned`). Not found and not yours return the same `404`. Tokens are 256-bit random values, stored only as HMAC-SHA256 under `mailbox_key`, compared in constant time. |
| **Guessing tokens or addresses** | Tokens can't practically be guessed. Failed authorizations are rate-limited per client and per IPv6 /48, then blocked. Local parts carry 60 bits of entropy. Unknown recipients get `550` from SMTP with no hint. |
| **Token theft** | Tokens never appear in URLs, logs, analytics, referrers or `localStorage`. The cookie is `HttpOnly`, `SameSite=Strict`, `__Host-`/`Secure` over HTTPS, and expires with the mailbox. `Referrer-Policy: no-referrer`. |
| **XSS in the app** | No HTML from email is rendered on the app origin. React escapes text, and links are linkified from plain text. CSP `script-src 'self'`, no inline scripts, `object-src 'none'`, `base-uri 'none'`. |
| **Malicious HTML email** | Shown only on the isolated preview origin: allowlist sanitiser on the HTML5 parser, CSS filtering, a CSP with `sandbox` and no scripts, a sandboxed iframe with an opaque origin, and remote images blocked by default ([EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md)). |
| **Malicious attachments** | Always downloaded, never rendered: `Content-Disposition: attachment`, unknown types served as `application/octet-stream`, `nosniff`, CSP `sandbox`, sanitised filenames (no paths, controls or bidi overrides). The viewer flags files that can run code. Attachments are **not** virus-scanned. |
| **CSRF** | Mutations require `X-Tempora-Request: 1`, plus `Sec-Fetch-Site`/`Origin` same-origin checks. Cookies are `SameSite=Strict`, and there are no CORS headers. |
| **SQL injection** | Parameterised queries only. Search escapes `LIKE` wildcards. IDs are validated before any query. |
| **Path traversal** | Files are named by random keys validated by shape, never by user input. Spool names are validated IDs. Filenames are display-only. |
| **SSRF** | The only outbound HTTP targets (mailer status, alert webhook) come from operator configuration, not users. Domain checks use DNS only. |
| **Request smuggling** | Caddy terminates and normalises HTTP/1.1 and HTTP/2 before Go's `net/http`, which rejects ambiguous framing. |
| **Resource exhaustion (HTTP)** | Header/read/write/idle timeouts and a 16 KiB header limit. JSON bodies are capped at 16 KiB. The rate-limit table is bounded, sweeps are throttled, and IPv6 is limited per /64 and per /48. Live streams are capped (6 per client, 2,000 total), as are preview tickets (10,000). |
| **Resource exhaustion (mail)** | Postfix limits on size, recipients and connection, message and recipient rates. The queue is capped (`452` when full). The MIME parser bounds parts (200), depth (12) and header bytes. Attachment count and size are capped. The socketmap and policy readers are bounded. Retention purges expired data. |
| **Open relay or backscatter** | `reject_unauth_destination`, no relay domains, outbound transports disabled, no bounces after acceptance. |
| **Duplicate processing** | Ingest is idempotent on (mailbox, sha256). Queue leases prevent double delivery. |
| **Race conditions** | Extension limits and expiry are enforced by conditional SQL updates, and TOTP steps are consumed under a lock. |
| **Admin account takeover** | argon2id hashing; lockout after 5 failures; unknown and locked accounts take the same time as a real check; single-use TOTP; sessions stored as hashes with idle and absolute timeouts; network allowlist. |
| **Compromised internal network peer** | Internal API needs the service token. Mailer listeners accept only the protocol subset they need, with bounded input. |
| **Secret exposure** | Docker secrets in a `0700` directory, never in the environment or images. Secrets ≥ 32 characters. Gitleaks in CI. Logs carry no tokens, credentials or content. |
| **Information disclosure** | Generic errors with a request ID, readiness returns only `ok`/`fail`, and `Server` and `Via` headers are removed. Versions are shown to administrators only. |
| **Abuse of the service** | Per-client creation limits, active-mailbox limits, generation emergency switch, per-domain disable and stop-mail controls, abuse metrics and alerts. |

## Privacy controls

- No registration, analytics, tracking scripts or third-party resources
  (CSP `default-src 'self'`).
- Client IPs are used only as in-memory HMAC keys for rate limiting, under
  a key that changes on restart. API logs omit IPs, query strings and
  cookies.
- Postfix logs record the sending server and envelope addresses, as mail
  servers do; this is disclosed in the privacy policy. Docker rotates logs
  by size (`TEMPORA_LOG_MAX_SIZE` × `TEMPORA_LOG_MAX_FILES`).
- Retention: mailboxes 2 h (extendable to 24 h); messages and attachments
  until the mailbox ends; ended-mailbox records 30 days; queue records 24 h
  (failed: 72 h). All configurable ([DATABASE.md](DATABASE.md#retention-worker)).

## Deployment checklist

1. **Secrets:** `make secrets`; keep `secrets/` at `0700` and out of
   backups that leave the host unencrypted. Never commit it.
2. **HTTPS:** set `TEMPORA_SITE_ADDRESS` and
   `TEMPORA_PREVIEW_SITE_ADDRESS` to real hostnames (Caddy obtains
   certificates automatically) and leave `TEMPORA_COOKIE_SECURE=true`.
3. **Preview origin:** a separate registrable domain
   ([EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md)).
4. **SMTP STARTTLS:** put `fullchain.pem` and `privkey.pem` for
   `TEMPORA_MX_HOSTNAME` in `secrets/smtp-tls/` (or point
   `TEMPORA_SMTP_TLS_DIR` elsewhere) and restart `postfix`. Postfix logs
   whether STARTTLS is on. It offers TLS 1.2+ with strong ciphers, and
   senders may still deliver without TLS, as inbound mail requires. Renew
   the certificate before it expires (for example a certbot deploy hook
   that copies the files and runs `docker compose restart postfix`).
5. **Admin console:** set `TEMPORA_ADMIN_ALLOWED_NETWORKS` to your VPN or
   office addresses, and enable MFA for every administrator.
6. **Firewall:** allow inbound 22 (restricted), 25, 80 and 443 only.
   Docker publishes nothing else.
7. **Updates:** merge Dependabot pull requests after CI passes, and
   rebuild images regularly (`docker compose build --pull`) for base-image
   fixes.
8. **Backups:** copy `api_backups` off the host ([MONITORING.md](MONITORING.md#backups)).
9. **Verify:** `make smoke` checks relaying, unknown recipients, VRFY,
   admin authentication, security headers and CSRF on the running stack.

## Security tooling

| Kind | Tool | Where |
|---|---|---|
| Static analysis | `go vet`, golangci-lint with gosec, errorlint, bodyclose, noctx, sqlclosecheck; oxlint and TypeScript strict mode | CI (blocking) |
| Dependency vulnerabilities | govulncheck, `npm audit --omit=dev`, Dependabot (weekly) | CI (blocking), GitHub |
| Secret scanning | gitleaks | CI (blocking) |
| Container scanning | Trivy (images, HIGH/CRITICAL, fixable) | CI (blocking) |
| Configuration checks | Trivy config (Dockerfiles, compose) | CI (blocking) |
| Dynamic testing | OWASP ZAP baseline scan against the running stack; `smoke.sh` security checks | CI (DAST job) and locally |
| Security regression tests | Go tests (authorization, IDOR, CSRF, injection, traversal, sanitiser corpus and fuzzing, limits, rate-limit bypass, internal auth) and UI tests | CI (blocking) |
