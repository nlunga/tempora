#!/bin/sh
# Captures the documentation screenshots into docs/screenshots/ from a
# throwaway test stack (built images required: docker compose build).
# Takes about 8 minutes: the expired-mailbox screenshot waits for the
# stack's 5-minute mailbox lifetime.
set -eu
here="$(cd "$(dirname "$0")/.." && pwd)"
cd "$here"
mkdir -p ../../docs/screenshots
sh stack.sh up
trap 'sh stack.sh down >/dev/null 2>&1 || true' EXIT
npx playwright test --config docs/playwright.config.ts
