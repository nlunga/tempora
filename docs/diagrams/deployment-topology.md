# Deployment topology

Containers, Docker networks, volumes and published ports. Only the `edge`
network and the api's outbound-only `egress` network reach the internet.

```mermaid
flowchart TB
  NET((Internet))
  subgraph edge["network: edge"]
    W[web<br/>80, 443 published]
    P[postfix<br/>25 published]
  end
  subgraph app["network: app (internal)"]
    W2[web]
    A1[api :8080 / :8082]
  end
  subgraph core["network: core (internal)"]
    A2[api :8081]
    M1[mailer]
  end
  subgraph mail["network: mail (internal)"]
    P2[postfix]
    M2[mailer :10024 LMTP,<br/>:10025 socketmap, :10026 policy]
  end
  subgraph egress["network: egress (outbound only)"]
    A3[api → DNS]
  end
  NET --> W
  NET --> P
  W --- W2
  P --- P2
  W2 --> A1
  M1 --> A2
  P2 --> M2
  A3 --> NET

  V1[(caddy_data, caddy_config)] --- W
  V2[(api_data: core DB, attachments)] --- A1
  V3[(api_backups)] --- A1
  V4[(mailer_data: queue DB, spool)] --- M1
  V5[(postfix_spool)] --- P
```
