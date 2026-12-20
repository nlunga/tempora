# API request flow

A mailbox request from the browser, through Caddy and the API's layers.
Every failure to prove ownership returns the same 404.

```mermaid
sequenceDiagram
  participant B as Browser
  participant C as Caddy (web)
  participant H as API middleware
  participant R as Route handler
  participant D as core database
  B->>C: GET /api/v1/inbox/{id} + cookie __Host-tm_{id}
  C->>H: proxy to api:8080 (sets X-Forwarded-For)
  H->>H: request log and metrics, security headers
  H->>H: CSRF check on unsafe methods<br/>(X-Tempora-Request, Origin, Sec-Fetch-Site)
  H->>H: per-client rate limit (429 when exceeded)
  H->>R: dispatch
  R->>D: load mailbox and credential hash
  R->>R: constant-time HMAC compare, status, expiry
  alt not the owner, unknown or deleted
    R-->>B: 404 (identical for every case)
  else expired (owner only)
    R-->>B: 410
  else owner
    R->>D: SELECT … WHERE address_id = {id}
    R-->>B: 200 JSON
  end
```
