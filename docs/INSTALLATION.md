# Installation

This guide gets Tempora running: first on your own machine to try it, then
the short version of a server install. The full production walkthrough
(VPS preparation, DNS, firewall, TLS, monitoring, backups) is in
[DEPLOYMENT.md](DEPLOYMENT.md).

## Requirements

| | Local trial | Production server |
|---|---|---|
| Docker Engine with Compose v2 (`docker compose`) | yes | yes |
| GNU Make | recommended | recommended |
| Git | yes | yes |
| Memory | 2 GB free for Docker | 1 GB minimum ([constrained profile](PERFORMANCE.md#deployment-profiles)), 2 GB recommended |
| Public IPv4, inbound TCP 25, 80, 443 | no | yes |
| A domain name you control | no | yes |
| Node.js 22+ and Go | only for development without Docker | no |

Images are built from source on the machine that runs them; there is no
image registry to pull from.

## Local trial

```sh
git clone https://github.com/nlunga/tempora.git
cd tempora
cp .env.example .env
make secrets
```

Edit `.env` for plain HTTP on free ports:

```sh
TEMPORA_SITE_ADDRESS=:8080
TEMPORA_HTTP_PORT=8088
TEMPORA_SMTP_PORT=2525
TEMPORA_APP_ORIGIN=http://localhost:8088
TEMPORA_PREVIEW_SITE_ADDRESS=:8090
TEMPORA_PREVIEW_PORT=8089
TEMPORA_PREVIEW_ORIGIN=http://127.0.0.1:8089
TEMPORA_DOMAINS=local.test
TEMPORA_DOMAIN_HEALTH_CHECKS=false
TEMPORA_COOKIE_SECURE=false
```

`TEMPORA_COOKIE_SECURE=false` and `TEMPORA_DOMAIN_HEALTH_CHECKS=false` are
for local use only: the first lets cookies work over plain HTTP, the second
stops `local.test` being marked as failing because it has no public DNS.

Start the stack and check it:

```sh
make up                       # builds the images and starts web, api, mailer, postfix
make ps                       # all four should become "healthy" (about 30 s)
TEMPORA_HTTP_PORT=8088 TEMPORA_SMTP_PORT=2525 make smoke
```

`make smoke` runs 20 checks against the running stack (frontend, health,
SMTP banner, relaying refused, unknown recipients rejected, admin
authentication, security headers, CSRF). Every line should start with `ok`.

Open <http://localhost:8088>. An address is created on arrival. To see mail
arrive, send one to it over the local SMTP port, for example with Python:

```sh
python3 - "$ADDRESS" <<'PY'
import smtplib, sys
from email.message import EmailMessage
m = EmailMessage()
m["From"], m["To"], m["Subject"] = "test@example.org", sys.argv[1], "Hello"
m.set_content("It works.")
smtplib.SMTP("localhost", 2525).send_message(m)
PY
```

Replace `$ADDRESS` with the address shown on the page. The message appears
in the inbox within a second or two.

### First administrator

```sh
make admin ARGS="users add alice --role=admin"
# Created alice (admin).
# Password (shown once, store it securely): …
```

Sign in at <http://localhost:8088/admin>. See [ADMIN_MANUAL.md](ADMIN_MANUAL.md).

### Stopping and removing

```sh
make down                     # stop; data volumes are kept
docker compose down -v        # stop and delete all data (mailboxes, messages, backups)
```

## Server install (summary)

On a prepared server (Docker installed, DNS and firewall set up as in
[DEPLOYMENT.md](DEPLOYMENT.md)):

```sh
git clone https://github.com/nlunga/tempora.git /opt/tempora
cd /opt/tempora
cp .env.example .env          # then set the values below
make secrets
make up PROFILE=2gb           # or 1gb / 4gb to match the server
make admin ARGS="users add alice --role=admin"
make smoke
```

The `.env` values every production install must set:

| Variable | Example |
|---|---|
| `TEMPORA_SITE_ADDRESS` | `tempora.example.com` (Caddy obtains a certificate) |
| `TEMPORA_APP_ORIGIN` | `https://tempora.example.com` |
| `TEMPORA_PREVIEW_SITE_ADDRESS` | `tempora-view.example.net` |
| `TEMPORA_PREVIEW_ORIGIN` | `https://tempora-view.example.net` |
| `TEMPORA_MX_HOSTNAME` | `mx.tempora.example.com` |
| `TEMPORA_DOMAINS` | `inbox.example.org,mail.example.net` |
| `TEMPORA_ABUSE_EMAIL` | `abuse@example.com` |

Leave `TEMPORA_COOKIE_SECURE=true` and `TEMPORA_DOMAIN_HEALTH_CHECKS=true`.
Every variable is described in [ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md);
how they fit together is in [CONFIGURATION.md](CONFIGURATION.md).

## Upgrading an existing install

Take a backup, pull, rebuild:

```sh
sh deploy/scripts/backup.sh /var/backups/tempora
git pull
make secrets                  # adds any secret files new releases need; keeps existing ones
make up PROFILE=2gb
make smoke
```

Read [CHANGELOG.md](../CHANGELOG.md) first: it lists required steps per
release. Updates and rollbacks are covered in detail in
[MAINTENANCE.md](MAINTENANCE.md#updating).

## Development without Docker

```sh
make secrets
make dev-api        # terminal 1: public API :8080, internal API :8081
make dev-mailer     # terminal 2: health and status :8082
make dev-web        # terminal 3: http://localhost:5173 (proxies /api to :8080)
```

This runs the Go services and the Vite dev server directly. Postfix is not
included, so mail reception needs the Docker stack. See
[CONTRIBUTING.md](CONTRIBUTING.md).
