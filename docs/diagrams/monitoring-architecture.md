# Monitoring architecture

The API builds one read-only snapshot from its own state and the mailer's
status. The admin console, the alert rules and the metrics endpoints all
read from it; nothing extra has to be installed.

```mermaid
flowchart LR
  subgraph api["tempora-api"]
    DB[(core DB counts,<br/>pool waits, size)]
    FS[disk usage<br/>statfs]
    HTTP[HTTP metrics<br/>rolling windows]
    RET[retention and<br/>backup state]
    DH[domain health]
    LOG[recent warnings<br/>and errors]
    SNAP[monitor snapshot]
    AL[alert rules<br/>every interval]
  end
  subgraph mailer["tempora-mailer"]
    ST["status :8082<br/>queue, SMTP probe,<br/>traffic counters, warnings"]
  end
  DB --> SNAP
  FS --> SNAP
  HTTP --> SNAP
  RET --> SNAP
  DH --> SNAP
  LOG --> SNAP
  ST -- "service token" --> SNAP
  SNAP --> UI["Admin console /admin<br/>(GET /api/v1/admin/overview)"]
  SNAP --> AL
  AL -- "log + optional webhook" --> WH((Webhook))
  AL --> UI
  PR["Prometheus (optional)"] -- "GET /internal/v1/metrics<br/>(token)" --> api
  PR -- "GET /internal/v1/metrics" --> mailer
```
