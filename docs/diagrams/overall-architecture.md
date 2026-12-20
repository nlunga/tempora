# Overall architecture

One server runs four containers with Docker Compose. Visitors reach the
web container over HTTPS; other mail servers reach Postfix over SMTP.
Nothing else is published.

```mermaid
flowchart LR
  subgraph Internet
    V[Visitor's browser]
    S[Sending mail server]
    DNS((Public DNS))
    WH[Alert webhook<br/>optional]
  end
  subgraph VPS["VPS — docker compose"]
    W["web<br/>Caddy: TLS, static app, reverse proxy"]
    A["api<br/>tempora-api"]
    M["mailer<br/>tempora-mailer"]
    P["postfix<br/>SMTP on port 25"]
    CDB[(core SQLite<br/>+ attachment files)]
    QDB[(queue SQLite<br/>+ spool)]
    BK[(backups)]
  end
  V -- "HTTPS 443" --> W
  W -- "/api/*" --> A
  S -- "SMTP 25" --> P
  P -- "recipient checks, policy, LMTP" --> M
  M -- "internal API, service token" --> A
  A -. "status (monitoring)" .-> M
  A --- CDB
  A --- BK
  M --- QDB
  A -- "domain health checks" --> DNS
  A -. "alerts" .-> WH
```
