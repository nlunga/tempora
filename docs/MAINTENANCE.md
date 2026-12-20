# Maintenance

Routine operation of a running Tempora deployment: updates, rollbacks,
secret rotation, logs, disk space and periodic checks. Commands assume the
project lives in `/opt/tempora` and use the 2gb profile; substitute yours.

## Routine checks

| How often | Check |
|---|---|
| Daily (or via the alert webhook) | Console overview: no active alerts, queue empty, backups recent |
| Weekly | Domain health on *Domains*; *Activity* for unexpected admin actions and recurring warnings |
| Monthly | Restore a backup on a spare machine ([BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md)); apply updates; `docker system df` |
| Before certificates expire | Caddy renews web certificates itself; check the SMTP certificate's renewal (`sudo certbot renew --dry-run`) |

## Updating

```sh
cd /opt/tempora
sh deploy/scripts/backup.sh /var/backups/tempora     # always back up first
git fetch
git log --oneline HEAD..@{u}                          # what changes
git pull
make secrets                                          # creates any new secret file a release needs
sed -i "s/^TEMPORA_VERSION=.*/TEMPORA_VERSION=$(date +%Y.%m.%d)/" .env
make up PROFILE=2gb
make smoke TEMPORA_BASE_URL=https://tempora.example.com TEMPORA_SMTP_HOST=mx.tempora.example.com
```

- **Read [CHANGELOG.md](../CHANGELOG.md) first.** It lists steps a release
  requires (for example, new secret files).
- **Changing `TEMPORA_VERSION`** tags the new images separately, so the
  previous images stay on disk for a rollback.
- **Migrations** run automatically when the API and mailer start. The API
  logs `database ready` with the schema version.
- **Interruption** is a few seconds per service. While the API restarts,
  the web app shows an error with a *Try again* button; Postfix keeps accepting mail and
  answers recipient checks with "try again later", so senders retry.
- **Base images**: rebuild regularly for operating-system fixes in the
  images even when Tempora itself hasn't changed:
  `docker compose --env-file .env --env-file deploy/profiles/2gb.env build --pull && make up PROFILE=2gb`.

## Rolling back

```sh
cd /opt/tempora
git log --oneline -5                                  # find the previous commit
git checkout <previous commit>
sed -i "s/^TEMPORA_VERSION=.*/TEMPORA_VERSION=<previous version>/" .env
docker compose --env-file .env --env-file deploy/profiles/2gb.env up -d --no-build --wait
make smoke
```

**Schema changes need a restore.** Migrations only move forward. From
Phase 13 on, a release refuses to start on a database migrated by a newer
one (`database schema is newer than this release …`); releases before
Phase 13 do not check and would run against tables they don't know. If the update
included a migration, restore the backup taken just before it, after
switching back:

```sh
git diff --stat <previous>..<new> -- internal/api/store/sqlite/migrations internal/mailer/queue/migrations
sh deploy/scripts/restore.sh /var/backups/tempora/tempora-full-<before the update>.tar.gz
```

Restoring loses mailboxes and mail created since that backup. If the
previous images were already pruned, `--no-build` fails; drop it to build
the old version from source (a few minutes).

## Rotating the mailbox key

The mailbox key turns each visitor's access token into the hash stored in
the database. Rotate it if it may have leaked, or as routine. With the
previous key kept for a while, nobody loses access. This procedure was
tested end to end.

1. **Keep the current key as the previous key** and create a new one:

   ```sh
   cd /opt/tempora
   rm -f secrets/mailbox_previous_key
   cp secrets/mailbox_key secrets/mailbox_previous_key
   rm secrets/mailbox_key
   make secrets                                       # creates a new mailbox_key only
   chmod 0444 secrets/mailbox_previous_key
   ```

2. **Bump the versions** in `.env` (the first rotation shown; next time use
   3 and 2):

   ```sh
   TEMPORA_MAILBOX_KEY_VERSION=2
   TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION=1
   ```

3. **Apply:** `make up PROFILE=2gb`. The API logs
   `mailbox key rotation active` with both versions. Existing mailboxes
   keep working (verified with the previous key); new ones use the new key.

4. **Wait** at least the maximum mailbox lifetime (*Settings* → *Maximum
   lifetime*; 24 hours by default). By then every mailbox created with the
   old key has expired.

5. **Remove the previous key:**

   ```sh
   rm secrets/mailbox_previous_key
   : > secrets/mailbox_previous_key && chmod 0444 secrets/mailbox_previous_key
   docker compose up -d --force-recreate api
   ```

   An empty file means no previous key. Any mailbox still on the old key
   now answers 404 (as tested).

If the key leaked, skip the waiting and the previous key: replace
`mailbox_key`, bump `TEMPORA_MAILBOX_KEY_VERSION` and recreate the API.
Every existing mailbox becomes unreadable at once, which is the point.

## Rotating other secrets

| Secret | How | Effect |
|---|---|---|
| `internal_token` | `rm secrets/internal_token && make secrets && docker compose up -d --force-recreate api mailer` | None for visitors. Recreate both together: until both have the new token, the mailer can't reach the API and mail waits in its queue. |
| `admin_key` | Disable MFA for every administrator (`admin users mfa disable <name>`), replace the key as above, recreate `api`, re-enable MFA | MFA secrets sealed with the old key can no longer be opened, so they must be re-enrolled. |
| Administrator password | `make admin ARGS="users passwd <name>"` | Ends that administrator's sessions. |
| SMTP certificate | Replace the files in `secrets/smtp-tls/`, `docker compose restart postfix` | None. |

## Logs

```sh
docker compose logs --since 1h api mailer          # application logs (JSON)
docker compose logs --since 1h postfix             # SMTP: sending servers and envelope addresses
docker compose logs -f                             # follow everything
```

The console's *Activity* page shows the latest warnings and errors from the
API and the mailer without shell access. Docker rotates each container's
log by size (`TEMPORA_LOG_MAX_SIZE` × `TEMPORA_LOG_MAX_FILES` from the
profile), so logs never fill the disk. Application logs contain no message
content, credentials, email addresses or client IPs. Postfix's log does
contain sending servers and envelope addresses, as every mail server's
does; its retention is the same rotation.

## Disk space

The console shows free space on the data volume, and `disk.low` fires
below 10%.

```sh
docker system df                                    # images, build cache, volumes
docker image prune                                  # dangling images from rebuilds
docker builder prune --keep-storage 2GB             # build cache
docker image ls tempora/*                           # old versions; remove those you will not roll back to
```

Data itself is bounded by retention: messages and attachments are deleted
when their mailbox ends, ended-mailbox records after 30 days, finished queue
jobs after 24 hours, and failed ones after 72 hours. The SQLite file doesn't
shrink when rows are deleted; it reuses the space. Each backup is a
compacted copy, so restoring one also compacts the live database.

## Restarting services

```sh
docker compose restart api          # or mailer, postfix, web
docker compose up -d --wait         # start anything stopped, wait until healthy
```

Each service can restart on its own. The mailer keeps accepting mail while
the API is down, and Postfix keeps the SMTP conversation going while the
mailer restarts (senders get "try again later" for those seconds).

## Retiring a receiving domain

1. *Domains* → turn off *Active* (or `tempora-api domains disable <domain>`).
   No new addresses are created on it; existing ones keep working.
2. Wait for the maximum mailbox lifetime to pass.
3. Turn off *Accepts mail* (Postfix rejects its mail within 30 seconds),
   then move or remove its MX record.
4. Remove it from Tempora once no address records reference it, which
   includes ended mailboxes kept for `TEMPORA_MAILBOX_TOMBSTONE_RETENTION`
   (30 days), so an address is never reissued to someone else. Details:
   [DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md).

## Host maintenance

- Keep the OS patched (`unattended-upgrades`, set up in
  [DEPLOYMENT.md](DEPLOYMENT.md#1-prepare-the-server)). After a kernel
  update, reboot: every container has `restart: unless-stopped` and comes
  back by itself; check with `make ps`.
- Updating Docker Engine restarts the containers. Do it in a quiet period
  and run `make smoke` afterwards.
