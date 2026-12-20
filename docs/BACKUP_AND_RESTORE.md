# Backup and restore

What to back up, how, and how to restore, on the same server or a new one.
The procedures below were tested end to end on a throwaway stack
([evidence](test-evidence/phase-12/backup-restore.txt)).

## What holds state

| Data | Where | In the database snapshot? | In `backup.sh`? | If lost |
|---|---|---|---|---|
| Core database (mailboxes, credentials, messages, domains, settings, admins, audit log) | `api_data` volume: `tempora.db` | yes | yes | Everything is gone |
| Attachment files | `api_data` volume: `attachments/` | no | yes | Messages remain; downloads answer "Attachment not found" |
| Secrets (`mailbox_key`, `admin_key`, `internal_token`, `mailbox_previous_key`, `smtp-tls/`) | `secrets/` on the host | no | yes | Without `mailbox_key`, every existing mailbox becomes unreadable |
| Configuration | `.env` on the host | no | yes | Re-create it from `.env.example` |
| Mail queue (messages accepted but not yet stored) | `mailer_data` volume | no | no | See [below](#the-mail-queue) |
| Postfix queue | `postfix_spool` volume | no | no | Normally empty: Postfix hands mail to the mailer at once |
| TLS certificates for the web | `caddy_data` volume | no | no | Caddy obtains new ones on start |
| Database snapshots | `api_backups` volume | — | the newest one | Older snapshots only |

## Built-in database snapshots

The API copies the core database with SQLite `VACUUM INTO`: a consistent,
compacted snapshot taken while the service keeps running.

- **Schedule:** every `TEMPORA_BACKUP_INTERVAL` (default `24h`; `0`
  disables it). One is also taken at startup if the last success is older
  than the interval.
- **Location:** the `api_backups` volume, as `tempora-<UTC time>.db`.
  Each file is written as `.partial`, fsynced and renamed. The newest
  `TEMPORA_BACKUP_KEEP` (default 7) are kept.
- **Safety:** refused when free space is below the database size plus 10%
  and 16 MiB; one backup at a time.
- **On demand:** *Back up now* on the console overview, or
  `docker compose exec api tempora-api backup run`. Both are audited.
- **Status:** the console's *Backups* panel,
  `docker compose exec api tempora-api backup status`, and the
  `backup.failed` and `backup.stale` alerts.

These snapshots are on the same disk as the database. They protect against
mistakes and corruption, not against losing the server.

## Full backups with `backup.sh`

`deploy/scripts/backup.sh` takes a fresh snapshot through the running API
and packs it with the attachment files, the secrets directory and `.env`
into one archive:

```sh
cd /opt/tempora
sh deploy/scripts/backup.sh /var/backups/tempora
# /var/backups/tempora/tempora-full-20261220T031500Z.tar.gz
```

The archive is created with mode 0600 and contains:

```
tempora-backup/MANIFEST        creation time, snapshot name, attachment count
tempora-backup/tempora.db      database snapshot
tempora-backup/attachments/    attachment files
tempora-backup/secrets/        the secrets directory
tempora-backup/env             .env
```

The API stays up throughout. Attachments are copied right after the
snapshot, so a message stored in between has its file in the archive but
no database row (the retention worker removes such files after a restore),
and a message deleted in between keeps its row while its file may be
missing. Both affect only mail that arrived or was deleted within those
seconds.

Override paths with `TEMPORA_SECRETS_DIR`, `TEMPORA_ENV_FILE` and the
compose command with `TEMPORA_COMPOSE`. The script uses a short-lived
`alpine` container to read the API's volumes, because the API image has no
shell.

### Keeping backups off the server

The archive contains every secret needed to read the mailboxes, so treat it
as sensitive:

1. **Encrypt** it before it leaves the server, for example with
   [age](https://age-encryption.org):
   `age -r <recipient public key> -o backup.tar.gz.age tempora-full-….tar.gz`.
   Keep the private key off the server.
2. **Copy** it somewhere the server cannot delete or overwrite: object
   storage with versioning or object lock, or a backup host that pulls
   from the server.
3. **Schedule** it, for example daily from cron:

```sh
15 3 * * * cd /opt/tempora && f=$(sh deploy/scripts/backup.sh /var/backups/tempora) && age -r age1… -o "$f.age" "$f" && rm "$f" && find /var/backups/tempora -name '*.age' -mtime +14 -delete
```

4. **Test restores** regularly (for example monthly, on a spare VM). A
   backup that has never been restored is a hope, not a backup.

How long to keep backups is your decision; remember that they contain
users' mail, which Tempora otherwise deletes within hours. Keeping backups
much longer than the mailbox lifetime keeps that mail around too.

## Restoring

`deploy/scripts/restore.sh` replaces the core database and attachment
files with the archive's contents:

```sh
sh deploy/scripts/restore.sh /var/backups/tempora/tempora-full-20261220T031500Z.tar.gz
```

It prints the archive's manifest, stops `api` and `mailer`, deletes the
current database (and its WAL files) and attachments, copies in the backup
with the correct ownership, and starts both services again with
`docker compose up -d --wait`. Postfix keeps running: while the API is
down, recipient checks answer "try again later" (451), so senders retry
rather than bounce.

After a restore:

- Mailboxes and messages are as they were at backup time. Mailboxes
  created later no longer exist; mail for them is rejected as unknown.
- Visitors with a mailbox that existed at backup time keep access, as long
  as the mailbox key is the same (it is, unless the secrets changed).
- If the backup is from an older release, migrations run on start.
- Run `make smoke` and check the console overview.

### Restoring on a new server

1. Prepare the server and clone the project
   ([DEPLOYMENT.md](DEPLOYMENT.md) steps 1–6). Any `.env` will do for now.
2. Start once so the volumes exist: `make secrets && make up PROFILE=2gb`.
3. Restore including secrets and `.env`:

   ```sh
   sh deploy/scripts/restore.sh --with-secrets tempora-full-20261220T031500Z.tar.gz
   make up PROFILE=2gb            # applies the restored .env to every container
   ```

   The secrets and `.env` that were there are kept beside the restored
   ones as `secrets.before-restore-<time>` and `.env.before-restore-<time>`.
4. Point DNS (A records, and MX through the mail hostname) at the new
   server, and copy the SMTP certificate if it was not in the backup.

### What was tested

On a throwaway stack ([evidence](test-evidence/phase-12/backup-restore.txt)):

| Step | Result |
|---|---|
| Backup with one message and an attachment | Archive mode 0600 with database, attachment, secrets and `.env` |
| Message deleted and a second mailbox created after the backup | — |
| Restore | Message back; attachment SHA-256 identical to the original; the later mailbox answers 404 |
| Mailbox key replaced (as on a new server), then `restore --with-secrets` | Before: the original mailbox answers 404. After: 200 |
| Smoke test after restoring | All checks pass |

## The mail queue

`mailer_data` holds mail that Postfix has handed over and the mailer has
acknowledged but not yet stored through the API. Postfix deletes a message
from its own queue once the mailer acknowledges it, so **mail in this queue
exists nowhere else**. It normally drains within a second, so it is not
part of the backup. Before moving to a new server or deleting volumes,
drain it:

```sh
docker compose stop postfix                          # stop accepting new mail (senders queue and retry)
docker compose exec mailer tempora-mailer queue stats # wait until nothing is queued, processing or retrying
```

Failed jobs (kept for `TEMPORA_MAILER_FAILED_RETENTION`, 72 h) are also
only in this volume; deal with them first
([EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md#operating-the-queue)).

## Restoring only the database

To roll the database back to one of the built-in snapshots without a full
archive:

```sh
docker compose exec api tempora-api backup status     # newest snapshot name
docker compose stop api mailer
docker run --rm --volumes-from "$(docker compose ps -aq api)" alpine:3.22 sh -ec '
  rm -f /data/tempora.db-wal /data/tempora.db-shm
  cp /backups/tempora-20261220T031500.000Z.db /data/tempora.db
  chown 65532:65532 /data/tempora.db && chmod 600 /data/tempora.db'
docker compose start api mailer
```

Attachment files are left as they are: files whose messages no longer
exist are removed by the retention worker, and messages whose files were
deleted since the snapshot answer "Attachment not found".
