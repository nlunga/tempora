#!/bin/sh
# Tempora Postfix entrypoint: apply runtime settings, validate, run in the
# foreground so Docker supervises the master process.
set -eu

: "${TEMPORA_MX_HOSTNAME:=localhost}"
: "${TEMPORA_SMTP_MESSAGE_SIZE_LIMIT:=10485760}"
: "${TEMPORA_SMTP_MAX_RECIPIENTS:=20}"
: "${TEMPORA_MAILER_HOST:=mailer}"

case "$TEMPORA_MX_HOSTNAME" in
  *[!A-Za-z0-9.-]*) echo "invalid TEMPORA_MX_HOSTNAME" >&2; exit 1 ;;
esac
case "$TEMPORA_SMTP_MESSAGE_SIZE_LIMIT" in
  ''|*[!0-9]*) echo "invalid TEMPORA_SMTP_MESSAGE_SIZE_LIMIT" >&2; exit 1 ;;
esac
case "$TEMPORA_SMTP_MAX_RECIPIENTS" in
  ''|*[!0-9]*) echo "invalid TEMPORA_SMTP_MAX_RECIPIENTS" >&2; exit 1 ;;
esac
case "$TEMPORA_MAILER_HOST" in
  ''|*[!A-Za-z0-9.-]*) echo "invalid TEMPORA_MAILER_HOST" >&2; exit 1 ;;
esac

m="$TEMPORA_MAILER_HOST"
postconf -e "myhostname = ${TEMPORA_MX_HOSTNAME}" \
            "message_size_limit = ${TEMPORA_SMTP_MESSAGE_SIZE_LIMIT}" \
            "smtpd_recipient_limit = ${TEMPORA_SMTP_MAX_RECIPIENTS}" \
            "virtual_mailbox_domains = socketmap:inet:${m}:10025:domains" \
            "virtual_mailbox_maps = socketmap:inet:${m}:10025:recipients" \
            "virtual_transport = lmtp:inet:${m}:10024" \
            "smtpd_recipient_restrictions = reject_non_fqdn_recipient, reject_unauth_destination, reject_unlisted_recipient, check_policy_service inet:${m}:10026" \
            "smtpd_end_of_data_restrictions = check_policy_service inet:${m}:10026"

postfix check
exec postfix start-fg
