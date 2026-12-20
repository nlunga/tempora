# Tempora documentation

## Status

| Document | Contents |
|---|---|
| [PRODUCTION_READINESS.md](PRODUCTION_READINESS.md) | Verdict, acceptance criteria with evidence, test results, outstanding infrastructure, known limitations |

## Using Tempora

| Document | Contents |
|---|---|
| [USER_MANUAL.md](USER_MANUAL.md) | Getting an address, reading mail, attachments, phones, dark mode, privacy, with screenshots |
| [FAQ.md](FAQ.md) | Common questions from visitors and operators |

## Installing and running it

| Document | Contents |
|---|---|
| [INSTALLATION.md](INSTALLATION.md) | Local trial, server install in brief, upgrades |
| [DEPLOYMENT.md](DEPLOYMENT.md) | Fresh VPS to production: server, DNS, firewall, Docker, configuration, SMTP, domains, proxy, TLS, health checks, monitoring, alerts, backups, updates, rollbacks |
| [CONFIGURATION.md](CONFIGURATION.md) | How profiles, `.env`, secrets and runtime settings combine; common tasks |
| [ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md) | Every configuration variable |
| [DNS_SETUP.md](DNS_SETUP.md) | DNS records for receiving domains; inbound vs outbound requirements |
| [DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md) | Adding, switching and retiring receiving domains; selection strategies; health |
| [EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md) | Postfix and the mailer: ports, guarantees, limits, queue operations, recovery |
| [ADMIN_MANUAL.md](ADMIN_MANUAL.md) | Administrator accounts, the console with screenshots, settings, abuse controls, retention, alerts, emergencies |
| [MONITORING.md](MONITORING.md) | What is measured, alert rules, webhook, Prometheus metrics |
| [BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md) | What holds state, full backups, restoring on the same or a new server (tested) |
| [MAINTENANCE.md](MAINTENANCE.md) | Updates, rollbacks, key and secret rotation, logs, disk space |
| [TROUBLESHOOTING.md](TROUBLESHOOTING.md) | Symptoms, causes and fixes |
| [PERFORMANCE.md](PERFORMANCE.md) | Choosing a profile, what limits throughput, tuning |

## How it works

| Document | Contents |
|---|---|
| [ARCHITECTURE.md](ARCHITECTURE.md) | Components, networks, boundaries, design decisions |
| [diagrams/](diagrams/README.md) | Twelve architecture diagrams (Mermaid) |
| [DATABASE.md](DATABASE.md) | Schema, indexes, concurrency, retention, migrations |
| [API_REFERENCE.md](API_REFERENCE.md) | Public and administration API (spec: [api/openapi.yaml](../api/openapi.yaml)) |
| [POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md) | What is verified about PostgreSQL (not supported today) and the planned migration |

## Security

| Document | Contents |
|---|---|
| [SECURITY.md](SECURITY.md) | Privacy controls, secure deployment checklist, security tooling |
| [THREAT_MODEL.md](THREAT_MODEL.md) | Assets, trust boundaries, threats and controls, residual risks |
| [EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md) | How HTML email is isolated: preview origin, tickets, sanitiser, CSP, sandbox |
| [SECURITY_REVIEW.md](SECURITY_REVIEW.md) | Phase 9 review: findings, fixes, tool results |
| [CODE_REVIEW.md](CODE_REVIEW.md) | Phase 13 final audit: six review passes, findings, fixes, evidence |

## Developing and testing

| Document | Contents |
|---|---|
| [CONTRIBUTING.md](CONTRIBUTING.md) | Layout, boundaries, setup, gates, conventions |
| [TESTING.md](TESTING.md) | Test layers and how to run them |
| [TEST_REPORT.md](TEST_REPORT.md) | Phase 10 test results |
| [BENCHMARKS.md](BENCHMARKS.md) | Phase 11 measurements per profile, with the exact test environment |
| [test-evidence/](test-evidence/) | Raw outputs behind the reports |
| [CHANGELOG.md](../CHANGELOG.md) | Changes per phase and upgrade steps |
| [CHECKLIST.md](../CHECKLIST.md) | What is implemented and verified |

## Screenshots

[`screenshots/`](screenshots/) holds real captures of the running
application, taken with Playwright by `sh tests/e2e/docs/capture.sh`
(see `tests/e2e/docs/screenshots.spec.ts`). Regenerate them when the UI
changes.
