# Tempora SMTP edge (Component C). Receive-only Postfix: it never relays
# and never sends outbound mail. Recipient validation and hand-off to
# tempora-mailer (socketmap + LMTP) are configured in Phase 5; until then
# every recipient is rejected, which is the safe fail-closed default.
ARG ALPINE_VERSION=3.25
FROM alpine:${ALPINE_VERSION}

RUN apk upgrade --no-cache && apk add --no-cache postfix ca-certificates \
 && rm -f /etc/postfix/aliases /etc/postfix/*.db

COPY main.cf /etc/postfix/main.cf
COPY master.cf /etc/postfix/master.cf
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod 0755 /usr/local/bin/entrypoint.sh && postfix check

EXPOSE 25
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD ["postfix", "status"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
