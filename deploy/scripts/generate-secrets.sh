#!/bin/sh
# Generate Tempora secret files. Existing secrets are never overwritten.
# Usage: generate-secrets.sh [directory]   (default: ./secrets)
set -eu

dir="${1:-secrets}"
umask 077
mkdir -p "$dir"
chmod 0700 "$dir"

gen() {
  file="$dir/$1"
  if [ -s "$file" ]; then
    echo "keep     $file"
    return
  fi
  # 32 random bytes, hex encoded (64 characters).
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > "$file"
  # Readable by the unprivileged container user through the bind mount;
  # the enclosing directory stays 0700.
  chmod 0444 "$file"
  echo "created  $file"
}

gen internal_token
gen mailbox_key
gen admin_key

# Previous mailbox key, used only while rotating the mailbox key
# (docs/MAINTENANCE.md). Empty means no rotation in progress.
if [ ! -e "$dir/mailbox_previous_key" ]; then
  : > "$dir/mailbox_previous_key"
  chmod 0444 "$dir/mailbox_previous_key"
  echo "created  $dir/mailbox_previous_key (empty)"
fi

# Optional SMTP STARTTLS certificate: put fullchain.pem and privkey.pem here
# (see docs/SECURITY.md). Postfix offers STARTTLS only when both exist.
mkdir -p "$dir/smtp-tls"
chmod 0700 "$dir/smtp-tls"
