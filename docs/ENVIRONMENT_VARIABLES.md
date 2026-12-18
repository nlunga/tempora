# Environment variables

All configuration is explicit. Invalid values stop the service at startup
with a list of every problem found. Secrets should be provided as files via
the `*_FILE` variant (Docker secrets); the plain variable is accepted for
local development.

## Shared (tempora-api and tempora-mailer)

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_INTERNAL_TOKEN_FILE` / `TEMPORA_INTERNAL_TOKEN` | — (required) | Shared service token for the internal API. Minimum 32 characters. Generate with `make secrets`. |
| `TEMPORA_LOG_FORMAT` | `json` | `json` or `text`. |
| `TEMPORA_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `TEMPORA_SHUTDOWN_GRACE` | `15s` | Time allowed for in-flight requests on shutdown (1s–2m). |

## tempora-api

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_API_PUBLIC_ADDR` | `:8080` | Public API listener (proxied by Caddy under `/api`). |
| `TEMPORA_API_INTERNAL_ADDR` | `:8081` | Internal API listener (never published). |
| `TEMPORA_API_DATA_DIR` | `./data/api` (`/data` in Docker) | Data directory. |
| `TEMPORA_API_DB_PATH` | `$TEMPORA_API_DATA_DIR/tempora.db` | Core SQLite database. |
| `TEMPORA_API_DB_READ_CONNS` | `4` | Read-only connection pool size (1–64). |

## tempora-mailer

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_MAILER_HTTP_ADDR` | `:8082` | Health, readiness and authenticated status listener (internal). |
| `TEMPORA_MAILER_DATA_DIR` | `./data/mailer` (`/data` in Docker) | Data directory. |
| `TEMPORA_MAILER_DB_PATH` | `$TEMPORA_MAILER_DATA_DIR/mailer.db` | Queue database. |
| `TEMPORA_MAILER_SPOOL_DIR` | `$TEMPORA_MAILER_DATA_DIR/spool` | Raw message spool. |
| `TEMPORA_API_INTERNAL_URL` | `http://127.0.0.1:8081` | Core API internal base URL (`http://api:8081` in Docker). |
| `TEMPORA_MAILER_API_CHECK_INTERVAL` | `30s` | How often API connectivity is probed. |

## Postfix container

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_MX_HOSTNAME` | `localhost` | SMTP hostname (banner/HELO). Must match your MX target. |
| `TEMPORA_SMTP_MESSAGE_SIZE_LIMIT` | `10485760` | Maximum message size in bytes. |

## docker compose / deployment (`.env`)

| Variable | Default | Description |
|---|---|---|
| `TEMPORA_VERSION` | `dev` | Image tag. |
| `TEMPORA_IMAGE_PREFIX` | `tempora` | Image repository prefix. |
| `TEMPORA_SITE_ADDRESS` | `:8080` | Public hostname for automatic HTTPS, or `:8080` for local HTTP. |
| `TEMPORA_HTTP_PORT` / `TEMPORA_HTTPS_PORT` | `80` / `443` | Host ports for the web container. |
| `TEMPORA_SMTP_PORT` | `25` | Host port for SMTP. |
| `TEMPORA_SECRETS_DIR` | `./secrets` | Directory containing secret files. |
| `TEMPORA_*_MEM_LIMIT`, `TEMPORA_*_GOMEMLIMIT`, `TEMPORA_LOG_MAX_*` | see `deploy/profiles/*.env` | Resource limits set by the deployment profile. |
