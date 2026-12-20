# Message processing

States of a job in the mailer's queue (`ingest_jobs`). A job is created
when Postfix delivers a message over LMTP, one per recipient.

```mermaid
stateDiagram-v2
  [*] --> queued: LMTP accepted (spool file fsynced)
  queued --> processing: worker claims it (lease 5 min)
  retry --> processing: next attempt due
  processing --> delivered: API stored it (or it was a duplicate)
  processing --> dropped: mailbox expired or deleted meanwhile
  processing --> retry: API unreachable, temporary error,<br/>or worker crashed (recovered at startup)
  retry --> failed: attempts exhausted
  processing --> failed: permanent error (e.g. unparseable)
  failed --> queued: operator requeue
  delivered --> [*]: removed after job retention (24 h)
  dropped --> [*]: removed after job retention (24 h)
  failed --> [*]: removed after failed retention (72 h)
```

A spool file is deleted once no unfinished or failed job refers to it.
Retries back off from 30 seconds. The API ignores a second delivery of the
same message to the same mailbox, so a retry never creates a duplicate.
