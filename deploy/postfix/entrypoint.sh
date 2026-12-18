#!/bin/sh
# Tempora Postfix entrypoint: apply runtime settings, validate, run in the
# foreground so Docker supervises the master process.
set -eu

: "${TEMPORA_MX_HOSTNAME:=localhost}"
: "${TEMPORA_SMTP_MESSAGE_SIZE_LIMIT:=10485760}"

case "$TEMPORA_MX_HOSTNAME" in
  *[!A-Za-z0-9.-]*) echo "invalid TEMPORA_MX_HOSTNAME" >&2; exit 1 ;;
esac
case "$TEMPORA_SMTP_MESSAGE_SIZE_LIMIT" in
  ''|*[!0-9]*) echo "invalid TEMPORA_SMTP_MESSAGE_SIZE_LIMIT" >&2; exit 1 ;;
esac

postconf -e "myhostname = ${TEMPORA_MX_HOSTNAME}" \
            "message_size_limit = ${TEMPORA_SMTP_MESSAGE_SIZE_LIMIT}"

postfix check
exec postfix start-fg
