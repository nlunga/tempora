#!/bin/sh
# Isolated Tempora stack for end-to-end and load tests: its own compose
# project, ports, volumes and throwaway secrets, so it never touches a
# development or production stack. Uses already built images
# (TEMPORA_VERSION, default "dev"; CI uses "ci").
#
#   tests/e2e/stack.sh up      start (fresh data) and wait until healthy
#   tests/e2e/stack.sh down    stop and delete its volumes and secrets
#   tests/e2e/stack.sh exec …  run a command in a service (docker compose exec)
#   tests/e2e/stack.sh compose …  any other docker compose command
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
project="${TEMPORA_E2E_PROJECT:-tempora-e2e}"
state="$here/.stack/$project"

compose() {
  docker compose -p "$project" -f "$root/docker-compose.yml" \
    --env-file "$state/e2e.env" --env-file "$root/deploy/profiles/${E2E_PROFILE:-2gb}.env" "$@"
}

case "${1:-}" in
  up)
    mkdir -p "$state"
    cat > "$state/e2e.env" <<ENV
TEMPORA_VERSION=${TEMPORA_VERSION:-dev}
TEMPORA_SITE_ADDRESS=:8080
TEMPORA_HTTP_PORT=${E2E_HTTP_PORT:-8188}
TEMPORA_HTTPS_PORT=${E2E_HTTPS_PORT:-8543}
TEMPORA_SMTP_PORT=${E2E_SMTP_PORT:-2625}
TEMPORA_PREVIEW_PORT=${E2E_PREVIEW_PORT:-8189}
TEMPORA_PREVIEW_SITE_ADDRESS=:8090
TEMPORA_APP_ORIGIN=http://localhost:${E2E_HTTP_PORT:-8188}
TEMPORA_PREVIEW_ORIGIN=http://127.0.0.1:${E2E_PREVIEW_PORT:-8189}
TEMPORA_DOMAINS=alpha.e2e.test,beta.e2e.test
TEMPORA_DOMAIN_HEALTH_CHECKS=false
TEMPORA_COOKIE_SECURE=false
TEMPORA_RATE_CREATE_PER_HOUR=${E2E_CREATE_PER_HOUR:-120}
TEMPORA_RATE_CREATE_BURST=${E2E_CREATE_BURST:-60}
TEMPORA_RATE_API_PER_MINUTE=${E2E_API_PER_MINUTE:-}
TEMPORA_MAILER_WORKERS=${E2E_MAILER_WORKERS:-2}
TEMPORA_MAILBOX_LIFETIME=${E2E_MAILBOX_LIFETIME:-2h}
TEMPORA_SMTP_LIMIT_EXCEPTIONS=${E2E_SMTP_LIMIT_EXCEPTIONS:-}
TEMPORA_SECRETS_DIR=$state/secrets
TEMPORA_SMTP_TLS_DIR=$state/secrets/smtp-tls
ENV
    sh "$root/deploy/scripts/generate-secrets.sh" "$state/secrets" >/dev/null
    compose down -v --remove-orphans >/dev/null 2>&1 || true
    compose up -d --no-build --wait --wait-timeout 180
    # Optionally confine the whole stack to a set of CPUs (e.g. "0" for a
    # 1-vCPU server), as on a small VPS where all services share the cores.
    if [ -n "${E2E_CPUSET:-}" ]; then
      docker update --cpuset-cpus "$E2E_CPUSET" $(compose ps -q) >/dev/null
    fi
    ;;
  down)
    if [ -f "$state/e2e.env" ]; then compose down -v --remove-orphans; fi
    rm -rf "$state"
    ;;
  exec)
    shift
    compose exec -T "$@"
    ;;
  logs)
    shift
    if [ ! -f "$state/e2e.env" ]; then echo "stack $project was not started"; exit 0; fi
    compose logs "$@"
    ;;
  compose)
    shift
    compose "$@"
    ;;
  *)
    echo "usage: $0 up|down|exec <service> <cmd…>|logs [service]|compose <args…>" >&2
    exit 2
    ;;
esac
