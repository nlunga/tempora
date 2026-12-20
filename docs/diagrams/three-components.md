# Three-component architecture

Each component has its own responsibilities, process and data. The
components talk only through the paths shown.

```mermaid
flowchart TB
  subgraph A["Component A — Frontend (web/)"]
    A1[Public site, generator, inbox, viewer]
    A2[Admin console /admin]
  end
  subgraph B["Component B — Core backend (tempora-api)"]
    B1[Public API :8080]
    B2[Internal API :8081]
    B3[Preview origin :8082]
    B4[Mailboxes, domains, retention,<br/>abuse limits, admin, monitoring]
    B5[(core database — sole owner)]
  end
  subgraph C["Component C — Email engine"]
    C1[Postfix: SMTP reception]
    C2[tempora-mailer: recipient checks,<br/>durable queue, MIME parsing, retries]
    C3[(queue database + spool)]
  end
  A1 -- "HTTPS JSON + live events" --> B1
  A2 -- "admin API (session)" --> B1
  A1 -- "sandboxed iframe" --> B3
  C1 -- "socketmap, policy, LMTP" --> C2
  C2 -- "recipient lookup, ingest" --> B2
  B4 --- B5
  C2 --- C3
```

| Component | Never |
|---|---|
| A | Talks to a database, Postfix or the internal API |
| B | Exposes the internal API through the proxy |
| C | Serves public traffic or decides who may read a mailbox |
