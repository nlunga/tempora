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
