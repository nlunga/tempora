# Preview origin isolation

HTML email is never rendered on the application origin. The browser
fetches it from a separate origin with a single-use ticket, into an iframe
that cannot run scripts.

```mermaid
sequenceDiagram
  participant U as App page (app origin)
  participant A as tempora-api :8080
  participant P as Preview origin (api :8082)
  participant F as Sandboxed iframe
  U->>A: POST /api/v1/messages/{id}/preview (mailbox cookie)
  A->>A: check ownership, sanitise HTML
  A-->>U: preview URL with a ticket (one use, 60 s, one message)
  U->>F: iframe with sandbox, src = preview URL<br/>(no allow-scripts, no allow-same-origin)
  F->>P: GET /v/{ticket}
  P->>P: redeem ticket (single use)
  P-->>F: sanitised document<br/>CSP: default-src 'none' and sandbox
  Note over F,P: No cookies reach the preview origin.<br/>Remote images stay blocked unless the user allows them.
```
