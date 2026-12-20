#!/bin/sh
# Full backup of a running Tempora deployment into one archive:
#   tempora.db    consistent database snapshot (VACUUM INTO, taken by the api)
#   attachments/  attachment files (not inside the database)
#   secrets/      the secrets directory (mailbox key, admin key, tokens)
#   env           the .env file
# The archive contains secrets: it is written with mode 0600. Encrypt it and
# keep it off the server. See docs/BACKUP_AND_RESTORE.md.
#
#   deploy/scripts/backup.sh [destination directory]     (default ./backups)
#
# TEMPORA_COMPOSE overrides the compose command (default "docker compose"),
# TEMPORA_SECRETS_DIR and TEMPORA_ENV_FILE the source paths.
set -eu

compose=${TEMPORA_COMPOSE:-docker compose}
secrets=${TEMPORA_SECRETS_DIR:-./secrets}
envfile=${TEMPORA_ENV_FILE:-.env}
helper=${TEMPORA_HELPER_IMAGE:-alpine:3.22}
dest=${1:-./backups}

api=$($compose ps -q api)
[ -n "$api" ] || { echo "backup: the api service is not running" >&2; exit 1; }
[ -d "$secrets" ] || { echo "backup: secrets directory $secrets not found" >&2; exit 1; }

umask 077
mkdir -p "$dest"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
out="$work/tempora-backup"
mkdir "$out"

# A fresh snapshot; backup status names the newest file.
$compose exec -T api tempora-api backup run >/dev/null
snap=$($compose exec -T api tempora-api backup status | sed -n 's/^Last successful backup:.*(\(tempora-[^,]*\.db\),.*/\1/p')
[ -n "$snap" ] || { echo "backup: could not determine the snapshot file" >&2; exit 1; }

docker run --rm --volumes-from "$api:ro" -v "$out:/out" "$helper" sh -ec "
  cp /backups/$snap /out/tempora.db
  mkdir -p /out/attachments
  if [ -d /data/attachments ]; then cp -R /data/attachments/. /out/attachments/; fi
  chown -R $(id -u):$(id -g) /out"

cp -R "$secrets" "$out/secrets"
if [ -f "$envfile" ]; then cp "$envfile" "$out/env"; fi
{
  echo "created_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "snapshot=$snap"
  echo "attachment_files=$(find "$out/attachments" -type f | wc -l | tr -d ' ')"
  echo "env_included=$([ -f "$out/env" ] && echo yes || echo no)"
} > "$out/MANIFEST"

archive="$dest/tempora-full-$(date -u +%Y%m%dT%H%M%SZ).tar.gz"
tar -C "$work" -czf "$archive" tempora-backup
echo "$archive"
