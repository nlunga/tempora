# Multiple domain routing

Every receiving domain points its MX record at the same mail host. Postfix
accepts mail only for domains and mailboxes the API knows; new mailboxes
are spread across eligible domains.

```mermaid
flowchart LR
  subgraph DNS
    D1["alpha.example MX → mx.tempora.example"]
    D2["beta.example MX → mx.tempora.example"]
    D3["gamma.example MX → mx.tempora.example"]
  end
  MX["mx.tempora.example<br/>A / AAAA → server IP"]
  D1 --> MX
  D2 --> MX
  D3 --> MX
  MX --> P[Postfix :25]
  P -- "is this domain ours?" --> M[tempora-mailer]
  M -- "GET /internal/v1/domains/{name}" --> A[tempora-api]
  A --> T[(email_domains:<br/>status, accepts_mail, health)]

  subgraph Generation["New mailbox"]
    R["POST /api/v1/addresses"] --> PK["domain.Service.Pick"]
    PK -- "active, selectable, receiving,<br/>not failing; healthy first" --> T
  end
  HW["Health worker (every 15 min)"] -- "MX and A/AAAA lookups" --> DNS
  HW --> T
```
