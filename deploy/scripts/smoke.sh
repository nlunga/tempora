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

exit "$fail"
