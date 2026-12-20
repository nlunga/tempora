# Security model and hardening guide

How Tempora protects mailboxes, the privacy controls, the secure
deployment checklist and the security tooling. The threat model (assets,
trust boundaries, threats and controls, residual risks) is in
[THREAT_MODEL.md](THREAT_MODEL.md). Findings from the Phase 9 review, with
their severity and status, are in [SECURITY_REVIEW.md](SECURITY_REVIEW.md).

No software is free of vulnerabilities, and Tempora isn't either. Report
suspected issues to the operator's abuse contact (shown on the site's
abuse page).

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
8. **Backups:** take full backups with `deploy/scripts/backup.sh` and keep them encrypted off the host ([BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md)).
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
