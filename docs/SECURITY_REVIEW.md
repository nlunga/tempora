# Security review — Phase 9

**Date:** 2026-12-19 · **Scope:** the whole repository at the start of
Phase 9 (`develop` at `7a2c4f2`): core API, mailer, Postfix
configuration, frontend, admin console, deployment files and CI.
**Method:** threat modelling ([SECURITY.md](SECURITY.md)), manual code
review against the brief's checklist, automated tools (listed with their
real results below), and dynamic tests against the running Docker stack.

This review lowers risk; it does not prove the absence of
vulnerabilities. The tools used find known classes of problems, not
everything.

## Summary

| Severity | Found | Fixed in Phase 9 | Accepted / open |
|---|---|---|---|
| Critical | 0 | — | — |
| High | 0 | — | — |
| Medium | 2 | 2 | 0 |
| Low | 9 | 5 | 4 |
| Informational | 8 | 2 | 6 |

No release-blocking issue remains open.

## Findings

### M-1 — Rate-limit table exhaustion and IPv6 prefix rotation · Medium · Fixed

Each limiter tracked at most 100,000 clients and refused new ones once
full (fail closed). An IPv6 client was one /64, so a single subscriber
with a /48 (65,536 /64s) could multiply every per-client limit and fill
the table, denying service to all new visitors. With the table full,
every request from a new key triggered a full table scan under the
limiter's lock (CPU amplification). Idle buckets were only removed at
that point.

*Fix (`ffe1a4f`):* two-level limits. IPv6 clients are also limited per
/48 at 16 times one client's allowance, and a request refused at the
network level never creates a client bucket. Sweeps start at half
capacity and run at most every 5 seconds. *Tests:*
`TestTieredLimitsANetworkOfClients`, `TestSweepsAreThrottled`,
`TestIdleBucketsAreSweptBeforeTheTableFills`, `TestKeysGroupIPv6Networks`,
`TestIPv6PrefixRotationDoesNotBypassCreateLimit`.
*Residual:* an attacker controlling over 100,000 distinct IPv4 addresses
(a large botnet) could still fill a table. New clients would then be
refused for at most a minute at a time. See L-6.

### M-2 — SMTP accepted mail only in plaintext · Medium · Fixed (needs a certificate at deployment)

Postfix offered no STARTTLS, so mail (verification codes, reset links)
crossed the internet unencrypted to the MX.

*Fix:* Postfix offers opportunistic STARTTLS (TLS 1.2+, high ciphers,
no TLS details in `Received` headers) whenever `fullchain.pem` and
`privkey.pem` are mounted from `secrets/smtp-tls/`. *Verified* in Docker
with a temporary self-signed certificate: TLS 1.3 negotiated, TLS 1.0 and
1.1 refused, and STARTTLS not offered without a certificate. Obtaining a
real certificate for the MX hostname is a deployment step.

### L-1 — Locked admin accounts answered faster · Low · Fixed

Unknown usernames already spent dummy argon2id work, but locked accounts
returned immediately, so timing could reveal that an account exists.
*Fix (`342df43`):* locked accounts spend the same work.

### L-2 — Authenticator codes reusable within their window · Low · Fixed

A TOTP code observed by an attacker who also had the password could be
replayed for up to 90 seconds. *Fix (`342df43`):* the matched time step
is recorded per account, and that step or an earlier one is refused.
*Test:* `TestMFA` (replay, earlier code, next code). *Residual, since
fixed:* the record was kept in memory, so a code from the 90 seconds
before an API restart could be used once more. It is now stored per
account (core migration 00007) and consumed by one conditional `UPDATE`,
which also refuses parallel sign-ins with the same code. *Tests:*
`TestMFACodeNotReplayableAfterRestart` (fails against the in-memory
version), `TestMFACodeSingleUseUnderParallelLogins`,
`TestConsumeAdminTOTPStep`.

### L-3 — Unbounded line reads in the mailer's Postfix protocols · Low · Fixed

The socketmap length prefix and policy lines were read with
`ReadString`, which buffers until the delimiter arrives. A peer sending
an endless line could grow memory before any length check. Only Postfix
on the internal `mail` network can connect. *Fix (`f8c43ae`):* bounded
reads. *Test:* `TestReadersAreBoundedOnEndlessInput`.

### L-4 — Executable attachments not distinguished · Low · Mitigated

Attachments are never rendered and are served as downloads with safe
headers, but users got no warning about files that run code.
*Fix (`91b9b1a`):* the viewer flags programs, scripts, shortcuts, disk
images, installers, macro-enabled Office files and HTML/SVG files.
*Accepted:* attachments are **not** virus-scanned. A scanner such as
ClamAV needs roughly 1 GB of RAM, which conflicts with the 1–2 GB VPS
target. Users are told files come from unknown senders.

### L-5 — No automated dependency updates · Low · Fixed

*Fix:* Dependabot weekly for Go modules, npm, base images and GitHub
Actions (`.github/dependabot.yml`), each validated by CI.

### L-6 — Large IPv4 botnets can still fill limiter tables · Low · Accepted

See M-1. Memory stays bounded and the system fails closed for creation.
Operators can turn off generation (emergency switch) and watch the
`Rate limited` and `abuse.auth_failures` signals.

### L-7 — Log age bounded by size, not time · Low · Accepted

Docker's `json-file` driver rotates by size (default 3 × 10 MB). On a
quiet server, Postfix logs, which contain sending IPs and envelope
addresses, could persist for weeks. *Recommendation:* in production use
journald or logrotate with a time limit (for example 7 days). Tracked
for the deployment documentation.

### L-8 — Base images pinned by tag, not digest · Low · Accepted

A re-tagged upstream image would change builds silently. Dependabot now
proposes base-image updates, and Trivy scans every build. Digest pinning
can be added with the release process.

### L-9 — Admin console shares the public origin · Low · Accepted

`/admin` runs on the same origin as the public site. It uses its own
`HttpOnly`, `SameSite=Strict` cookie (`__Host-tmadmin`), the same strict
CSP, CSRF checks, MFA, and an optional network allowlist that answers
`404` to everyone else. Operators who want stronger separation can
serve the admin API only through a VPN by setting
`TEMPORA_ADMIN_ALLOWED_NETWORKS`.

### Informational

| ID | Finding | Status |
|---|---|---|
| I-1 | `Via: 1.1 Caddy` response header revealed the proxy. | Fixed: removed on both sites. |
| I-2 | Third-party-based images (Caddy, Alpine/Postfix) were scanned without blocking CI, and the web image carried 16 fixable HIGH findings. | Fixed: 10 cleared by rebuilding Caddy; blocking scans with two dated exceptions (see *Container images* below). |
| I-3 | `Cross-Origin-Embedder-Policy` not set (ZAP 90004). | Accepted: `require-corp` would block the cross-origin preview iframe. COOP `same-origin` and CORP are set, and the app holds no data worth a Spectre-style read beyond what the user's own tab already has. |
| I-4 | `TEMPORA_TRUSTED_PROXIES` defaults to loopback and private ranges. A client inside those ranges could set `X-Forwarded-For`. | Accepted: the API isn't published, and only Caddy reaches it. Set it to Caddy's network when clients share a private network with the server. |
| I-5 | Secret files are world-readable (`0444`) inside a `0700` directory, because Compose file secrets can't set the container user's ownership. | Accepted: only users who can enter `secrets/` can read them. |
| I-6 | No CAPTCHA. | Accepted: rate limits, active-mailbox limits and the generation switch cover current abuse levels. A privacy-preserving challenge can be added if monitoring shows automated creation. |
| I-7 | Inbound SPF/DKIM/DMARC results are not shown, so a spoofed sender looks genuine in the inbox. | Open: planned with deployment (Postfix milter or header parsing). |
| I-8 | Postfix logs sending IPs and envelope addresses. | Accepted: needed to operate a mail server, and disclosed in the privacy policy. |

## Areas reviewed with no new findings

- **Mailbox credentials:** 256-bit tokens from `crypto/rand`, stored as
  HMAC-SHA256 with key versioning, compared in constant time; cookies
  `HttpOnly`, `SameSite=Strict`, `__Host-`/`Secure` over HTTPS, lifetime
  equal to the mailbox's. Never in URLs, logs or `localStorage`.
- **Access control:** every inbox, message, attachment, preview and event
  path authorizes against the owning mailbox's cookie. Unknown and
  unauthorized look identical (`TestCrossMailboxAccessIsDenied`,
  `TestAuthorize`, `TestExpiredMailboxAccess`,
  `TestDeleteInvalidatesCredential`). The admin API passes allowlist,
  session and role checks on every route.
- **CSRF and CORS:** a custom header plus Fetch Metadata and Origin
  checks; no CORS headers anywhere (`TestCSRFProtection`).
- **Injection and traversal:** parameterised SQL, escaped `LIKE`, IDs
  validated before queries, storage keys and spool names validated by
  shape (`TestSearchTreatsQueryAsLiteralText`,
  `TestTraversalAndInjectionInResourceIDs`).
- **Email processing:** MIME limits on parts, depth and headers;
  malformed input never fails a job; idempotent ingest; size enforcement
  at Postfix, policy, mailer and API; filename sanitisation including
  bidi overrides.
- **Preview isolation:** separate origin, single-use tickets, sanitiser
  with a 40+ vector corpus, re-parse and fuzz tests, CSP `sandbox`,
  sandboxed iframe (Phase 7 tests, all passing).
- **Retention:** expiry and purge of mailboxes, messages and attachment
  files, orphan cleanup, queue retention (`TestExpiredMailboxAttachmentsAreRemoved`).
- **HTTP hardening:** server timeouts, header and body limits, generic
  errors, readiness without detail, security headers on every response.
- **Infrastructure:** non-root distroless images for the Go services, all
  capabilities dropped (Postfix gets back only what binding port 25 and
  privilege dropping need), read-only root filesystems,
  `no-new-privileges`, internal networks without egress for app, core
  and mail, only 25/80/443 published, healthchecks, graceful shutdown,
  backups.

## Tool results

All of these were run during this review. The numbers are real output.

| Tool | Target | Result |
|---|---|---|
| `go test -race` | all Go packages | pass |
| golangci-lint v2.16.0 (incl. gosec) | Go | 0 issues |
| govulncheck | Go modules | No vulnerabilities found |
| `npm audit` | web | 0 vulnerabilities |
| vitest, tsc, oxlint | web | 41 tests pass; no type errors; 2 known lint warnings (accepted effect usage) |
| gitleaks | repository | no leaks found |
| OWASP ZAP baseline (passive, 30 URLs) | running stack via Caddy | 64 rules pass, 0 fail, 4 warnings (non-storable content, modern web app, session management response, COEP), reviewed above and accepted in `deploy/zap/baseline-rules.tsv`; re-run with that file: 0 warnings, exit 0 |
| `smoke.sh` security checks | running stack | 20/20 pass: relay refused (554 5.7.1), unknown recipient 550 5.1.1, VRFY 502, admin API 401, CSP / nosniff / frame / referrer headers, no `Server`/`Via`, CSRF 403, mailbox isolation |
| STARTTLS probe | Postfix with test certificate | TLS 1.3 negotiated; TLS 1.0 and 1.1 refused |

### Container images

Trivy 0.67.2, fixable HIGH/CRITICAL only, scanned locally on 2026-12-19:

| Image | Before | After Phase 9 |
|---|---|---|
| `api` (distroless) | 0 | 0 |
| `mailer` (distroless) | 0 | 0 |
| `web` (Caddy on Alpine 3.24) | 16: busybox (2 CVEs × 3 packages); the Caddy binary's Go standard library, `golang.org/x/net` and `klauspost/compress` | 6: busybox only |
| `postfix` (Alpine 3.25) | 3: busybox (1 CVE × 3 packages) | 3: busybox only |

- **Caddy binary:** Caddy 2.11.9 is the latest release, and its official
  binary was built with older Go and dependencies. The `web` image now
  compiles the same Caddy version with the current Go 1.26 toolchain,
  `x/net` v0.64.0 and `compress` v1.20.2 (a `caddy-build` stage in the
  `Dockerfile`), which cleared those 10 findings. `caddy version` still
  reports v2.11.9, and the stack passes all smoke checks on it.
- **busybox (CVE-2026-124747, CVE-2026-38754):** the fixed packages had
  not yet been published in the Alpine 3.24/3.25 repositories (checked
  with `apk policy busybox` on 2026-12-19). Both images run `apk upgrade`
  at build time and pick the fix up once it ships. The two CVEs are listed
  in `.trivyignore.yaml` with that reason and an expiry of 2027-01-19, after
  which CI fails until they are re-reviewed.
- **Configuration (Trivy config):** one HIGH finding, `AVD-DS-0002` (no
  non-root `USER` in `deploy/postfix/Dockerfile`). Postfix's master must
  start as root for port 25 and drops privileges itself, and Compose
  limits its capabilities. Accepted in `.trivyignore.yaml` for that file
  only.

All four image scans and the configuration scan are now **blocking** in
CI. Any new fixable HIGH/CRITICAL finding fails the build.
