# Email receiving flow

Postfix asks the mailer about every recipient before accepting data. The
mailer answers 250 only after the message is safely on disk, then
processes it in the background.

```mermaid
sequenceDiagram
  participant S as Sending server
  participant P as Postfix
  participant M as tempora-mailer
  participant A as tempora-api
  S->>P: MAIL FROM, RCPT TO
  P->>M: socketmap lookup (domain, recipient)
  M->>A: GET /internal/v1/recipients/{address}
  A-->>M: active / unknown
  alt unknown or expired
    M-->>P: NOTFOUND
    P-->>S: 550 5.1.1 (rejected, not bounced later)
  else API unreachable
    M-->>P: TEMP
    P-->>S: 451 (sender retries)
  else active
    M-->>P: OK
    S->>P: DATA
    P->>M: policy check (actual size against the domain limit)
    P->>M: LMTP delivery
    M->>M: write to spool, fsync, one job per recipient
    M-->>P: 250
    P-->>S: 250 queued
    M->>M: worker: parse MIME within limits
    M->>A: POST /internal/v1/messages (ingest key = SHA-256)
    A->>A: store in one transaction (duplicates ignored)
    A-->>A: notify live streams
  end
```
