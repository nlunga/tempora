# Cleanup lifecycle

What happens to a mailbox and its data over time. The retention worker
runs every minute; access checks compare the expiry time on every request,
so an expired mailbox is unreadable even before the worker runs.

```mermaid
stateDiagram-v2
  [*] --> active: created (lifetime, default 2 h)
  active --> active: extended (up to the maximum lifetime)
  active --> expired: expires_at passed —<br/>worker deletes the messages and<br/>revokes the credential
  active --> deleted: user deletes it —<br/>same cleanup at once
  expired --> [*]: tombstone purged after the tombstone retention
  deleted --> [*]: tombstone purged after the tombstone retention
```

The tombstone (address and timestamps, no content) keeps the address
from being reissued and lets late mail be rejected as expired. It is kept
for `TEMPORA_MAILBOX_TOMBSTONE_RETENTION` (30 days). Attachment files
whose messages are gone are removed by the worker's orphan sweep. Other
data with its own retention:

| Data | Removed |
|---|---|
| Queue jobs (delivered, dropped) | after `TEMPORA_MAILER_JOB_RETENTION` (24 h) |
| Failed queue jobs | after `TEMPORA_MAILER_FAILED_RETENTION` (72 h) |
| Spool files | once no unfinished or failed job uses them |
| Database backups | beyond the newest `TEMPORA_BACKUP_KEEP` |
| Admin sessions | at idle or absolute timeout |
