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
: "${TEMPORA_SMTP_LIMIT_EXCEPTIONS:=}"
: "${TEMPORA_SMTP_PROCESS_LIMIT:=50}"
case "$TEMPORA_SMTP_PROCESS_LIMIT" in
  ''|*[!0-9]*) echo "invalid TEMPORA_SMTP_PROCESS_LIMIT" >&2; exit 1 ;;
esac
if [ "$TEMPORA_SMTP_PROCESS_LIMIT" -lt 5 ] || [ "$TEMPORA_SMTP_PROCESS_LIMIT" -gt 500 ]; then
  echo "TEMPORA_SMTP_PROCESS_LIMIT must be between 5 and 500" >&2; exit 1
fi
case "$TEMPORA_SMTP_LIMIT_EXCEPTIONS" in
  *[!]0-9A-Fa-f.:/[\ ,]*) echo "invalid TEMPORA_SMTP_LIMIT_EXCEPTIONS (networks in CIDR form only)" >&2; exit 1 ;;
esac

m="$TEMPORA_MAILER_HOST"
postconf -e "myhostname = ${TEMPORA_MX_HOSTNAME}" \
            "default_process_limit = ${TEMPORA_SMTP_PROCESS_LIMIT}" \
            "message_size_limit = ${TEMPORA_SMTP_MESSAGE_SIZE_LIMIT}" \
            "smtpd_recipient_limit = ${TEMPORA_SMTP_MAX_RECIPIENTS}" \
            "virtual_mailbox_domains = socketmap:inet:${m}:10025:domains" \
            "virtual_mailbox_maps = socketmap:inet:${m}:10025:recipients" \
            "virtual_transport = lmtp:inet:${m}:10024" \
            "smtpd_recipient_restrictions = reject_non_fqdn_recipient, reject_unauth_destination, reject_unlisted_recipient, check_policy_service inet:${m}:10026" \
            "smtpd_end_of_data_restrictions = check_policy_service inet:${m}:10026"

# Networks exempt from the per-client connection and message rate limits
# in main.cf (for example a trusted relay or a load-test generator).
if [ -n "$TEMPORA_SMTP_LIMIT_EXCEPTIONS" ]; then
  postconf -e "smtpd_client_event_limit_exceptions = \$mynetworks, ${TEMPORA_SMTP_LIMIT_EXCEPTIONS}"
  echo "tempora: per-client SMTP limits do not apply to ${TEMPORA_SMTP_LIMIT_EXCEPTIONS}"
fi

# Opportunistic STARTTLS when a certificate is mounted (TEMPORA_SMTP_TLS_DIR
# in compose). Senders may still deliver without TLS: inbound MX TLS cannot
# be mandatory without refusing legitimate mail.
tls_dir=/etc/postfix/tls
if [ -s "$tls_dir/fullchain.pem" ] && [ -s "$tls_dir/privkey.pem" ]; then
  postconf -e "smtpd_tls_chain_files = $tls_dir/privkey.pem, $tls_dir/fullchain.pem" \
              "smtpd_tls_security_level = may" \
              "smtpd_tls_protocols = >=TLSv1.2" \
              "smtpd_tls_mandatory_protocols = >=TLSv1.2" \
              "smtpd_tls_ciphers = high" \
              "smtpd_tls_exclude_ciphers = aNULL, MD5, RC4, 3DES" \
              "tls_preempt_cipherlist = yes" \
              "smtpd_tls_received_header = no" \
              "smtpd_tls_loglevel = 0"
  echo "STARTTLS enabled with the certificate in $tls_dir"
else
  postconf -e "smtpd_tls_security_level = none"
  echo "STARTTLS disabled: no certificate in $tls_dir (see docs/SECURITY.md)"
fi

postfix check
exec postfix start-fg
