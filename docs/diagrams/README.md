# Architecture diagrams

Mermaid diagrams; GitHub renders them in place. The site's `/docs` pages
show pre-rendered SVGs from [`rendered/`](rendered/), named after a hash
of each diagram's source; after editing a diagram, run
`npm run docs:diagrams` in `web/` (see [CONTRIBUTING.md](../CONTRIBUTING.md)).

| Diagram | Shows |
|---|---|
| [Overall architecture](overall-architecture.md) | The four containers, their data and the outside world |
| [Three-component architecture](three-components.md) | Frontend, core backend and email engine, and how they talk |
| [Email receiving flow](email-receiving-flow.md) | SMTP to stored message, including rejections and outages |
| [Multiple domain routing](multiple-domain-routing.md) | MX records, domain checks and domain selection |
| [Database relationships](database-relationships.md) | Core tables and foreign keys |
| [Message processing](message-processing.md) | Queue job states in the mailer |
| [API request flow](api-request-flow.md) | Middleware and mailbox authorization |
| [Preview origin isolation](preview-origin-isolation.md) | How HTML email is rendered safely |
| [Deployment topology](deployment-topology.md) | Networks, ports and volumes |
| [Monitoring architecture](monitoring-architecture.md) | Snapshot sources, alerts, metrics |
| [Cleanup lifecycle](cleanup-lifecycle.md) | Mailbox expiry and data retention |
| [PostgreSQL migration approach](postgresql-migration.md) | Planned migration steps and rollback |
