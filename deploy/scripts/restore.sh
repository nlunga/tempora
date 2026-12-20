#!/bin/sh
# Restores an archive made by backup.sh: replaces the core database and
# attachment files. With --with-secrets it also restores the secrets
# directory and .env (needed on a new server; the current ones are kept
# beside them as *.before-restore). Mailboxes and mail newer than the
# backup are lost. See docs/BACKUP_AND_RESTORE.md.
#
#   deploy/scripts/restore.sh [--with-secrets] <archive.tar.gz>
#
# The api and mailer are stopped during the restore; Postfix keeps running
# and answers recipient checks with a temporary error, so senders retry.
set -eu

compose=${TEMPORA_COMPOSE:-docker compose}
secrets=${TEMPORA_SECRETS_DIR:-./secrets}
envfile=${TEMPORA_ENV_FILE:-.env}
helper=${TEMPORA_HELPER_IMAGE:-alpine:3.22}

with_secrets=no
if [ "${1:-}" = "--with-secrets" ]; then with_secrets=yes; shift; fi
archive=${1:?usage: restore.sh [--with-secrets] <archive.tar.gz>}
[ -f "$archive" ] || { echo "restore: $archive not found" >&2; exit 1; }

umask 077
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -xzf "$archive" -C "$work"
b="$work/tempora-backup"
[ -f "$b/tempora.db" ] && [ -d "$b/attachments" ] || { echo "restore: not a Tempora backup archive" >&2; exit 1; }
cat "$b/MANIFEST"

if [ "$with_secrets" = yes ]; then
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  if [ -d "$secrets" ]; then mv "$secrets" "$secrets.before-restore-$stamp"; fi
  cp -R "$b/secrets" "$secrets"
  if [ -f "$b/env" ]; then
    if [ -f "$envfile" ]; then mv "$envfile" "$envfile.before-restore-$stamp"; fi
    cp "$b/env" "$envfile"
  fi
fi

$compose stop api mailer
api=$($compose ps -aq api)
[ -n "$api" ] || { echo "restore: no api container; run docker compose up -d once first" >&2; exit 1; }

docker run --rm --volumes-from "$api" -v "$b:/restore:ro" "$helper" sh -ec '
  rm -f /data/tempora.db-wal /data/tempora.db-shm
  cp /restore/tempora.db /data/tempora.db
  rm -rf /data/attachments
  mkdir /data/attachments
  cp -R /restore/attachments/. /data/attachments/
  chown -R 65532:65532 /data/tempora.db /data/attachments
  chmod 600 /data/tempora.db
  chmod 750 /data/attachments'

$compose up -d --wait api mailer
echo "restore: done"
