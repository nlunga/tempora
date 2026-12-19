#!/bin/sh
# Smoke-test a running Tempora stack started with docker compose.
# Exits non-zero on the first failed check.
set -eu

BASE_URL="${TEMPORA_BASE_URL:-http://localhost:${TEMPORA_HTTP_PORT:-80}}"
SMTP_HOST="${TEMPORA_SMTP_HOST:-localhost}"
SMTP_PORT="${TEMPORA_SMTP_PORT:-25}"
fail=0

check() {
  name="$1"; shift
  if "$@" >/dev/null 2>&1; then
    echo "ok    $name"
  else
    echo "FAIL  $name"
    fail=1
  fi
}

check "frontend served"          sh -c "curl -fsS '$BASE_URL/' | grep -q '<div id=\"root\">'"
check "api health via proxy"     curl -fsS "$BASE_URL/api/v1/health"
check "api ready via proxy"      curl -fsS "$BASE_URL/api/v1/ready"
# Unknown paths fall through to the SPA, so a proxied internal API would
# be detectable by a JSON body instead of the HTML shell.
check "internal api not proxied" sh -c "curl -s '$BASE_URL/internal/v1/health' | grep -q '<div id=\"root\">'"
check "smtp banner"              sh -c "(sleep 1; printf 'QUIT\r\n') | nc -w 5 '$SMTP_HOST' '$SMTP_PORT' | grep -q '^220 '"

# SMTP security: an SMTP dialogue with pauses so each reply arrives in order.
smtp() {
  { sleep 1; for line in "$@"; do printf '%s\r\n' "$line"; sleep 1; done; printf 'QUIT\r\n'; } |
    nc -w 10 "$SMTP_HOST" "$SMTP_PORT"
}

relay="$(smtp 'EHLO smoke.test' 'MAIL FROM:<smoke@example.org>' 'RCPT TO:<someone@example.com>' 2>/dev/null || true)"
check "smtp refuses relaying"    sh -c "printf '%s' \"\$1\" | grep -q '^554 5.7.1'" _ "$relay"
# First receiving domain from the public list.
domain="$(curl -fsS "$BASE_URL/api/v1/domains" | sed -n 's/.*"domains":\["\([^"]*\)".*/\1/p')"
check "receiving domain listed"  test -n "$domain"
unknown="$(smtp 'EHLO smoke.test' 'MAIL FROM:<smoke@example.org>' "RCPT TO:<no-such-mailbox-smoke@$domain>" 2>/dev/null || true)"
check "smtp rejects unknown recipient" sh -c "printf '%s' \"\$1\" | grep -q '^550 5.1.1'" _ "$unknown"
vrfy="$(smtp 'EHLO smoke.test' 'VRFY postmaster' 2>/dev/null || true)"
check "smtp VRFY disabled"       sh -c "printf '%s' \"\$1\" | grep -q '^502 '" _ "$vrfy"

# HTTP security.
admin_status="$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/api/v1/admin/overview")"
# 401 without a session; 404 when the client is outside TEMPORA_ADMIN_ALLOWED_NETWORKS.
check "admin api requires sign-in" sh -c "[ '$admin_status' = 401 ] || [ '$admin_status' = 404 ]"
headers="$(curl -sS -D - -o /dev/null "$BASE_URL/")"
for h in 'content-security-policy:' 'x-content-type-options: nosniff' 'x-frame-options: deny' 'referrer-policy: no-referrer'; do
  check "header $h" sh -c "printf '%s' \"\$1\" | tr 'A-Z' 'a-z' | grep -q \"\$2\"" _ "$headers" "$h"
done
check "no server banner"         sh -c "! printf '%s' \"\$1\" | tr 'A-Z' 'a-z' | grep -q -e '^server:' -e '^via:'" _ "$headers"
check "mutation without CSRF header refused" sh -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' -X POST '$BASE_URL/api/v1/addresses')\" = 403 ]"

# Mailbox lifecycle through the proxy (uses a temporary cookie jar).
jar="$(mktemp)"
trap 'rm -f "$jar"' EXIT
api() { curl -fsS -b "$jar" -c "$jar" -H 'X-Tempora-Request: 1' "$@"; }
created="$(api -X POST "$BASE_URL/api/v1/addresses" 2>/dev/null || true)"
id="$(printf '%s' "$created" | sed -n 's/.*"id":"\([0-9a-z]*\)".*/\1/p')"
check "mailbox created"          test -n "$id"
check "inbox readable by owner"  api "$BASE_URL/api/v1/inbox/$id"
check "inbox denied without cookie" sh -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' '$BASE_URL/api/v1/inbox/$id')\" = 404 ]"
check "mailbox deleted"          api -X DELETE "$BASE_URL/api/v1/addresses/$id"

exit "$fail"
