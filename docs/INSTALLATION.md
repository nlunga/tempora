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

## Automated server setup

`setup.sh` in the project root automates the server preparation in
[DEPLOYMENT.md](DEPLOYMENT.md) on Ubuntu 22.04/24.04 and Debian 11–13
(Fedora, RHEL, Rocky and AlmaLinux on a best-effort basis). Run it as root
or with sudo; it is safe to run again, and never overwrites an existing
`.env` or secret file.

```sh
git clone https://github.com/nlunga/tempora.git /opt/tempora
cd /opt/tempora
sudo ./setup.sh --check       # report what is missing; change nothing
sudo ./setup.sh               # install, prepare, start when .env is ready
```

It:

1. Checks that the checkout is in `/opt/tempora` (`--install-dir` to
   change it). If it is elsewhere, it offers to copy it there
   (`--relocate` does so without asking) and continues from the copy.
2. Checks the distribution, CPU architecture, memory (1 GB minimum, 2 GB
   recommended), swap, CPU cores and free disk space, and picks the
   `1gb`/`2gb`/`4gb` profile from the memory (`--profile` to override).
3. Checks Docker 24+, Compose v2.20+, buildx and the Docker service, plus
   git, make, curl, netcat, dig, ss and CA certificates; that the
   registries the image builds download from are reachable; and that
   ports 25, 80, 443 and 8090 are free.
4. Installs what is missing, Docker from Docker's own repository (the
   distribution's older packages are removed first), creates the
   unprivileged `tempora` user with your SSH keys and docker group
   membership, and adds a 2 GB swap file on servers with less than 2 GB of
   memory. With `--firewall` it also configures `ufw` (your SSH port, 25,
   80 and 443); this is off by default.
5. Creates `.env` (mode 600) and the secrets, owned by `tempora`.
6. Refuses to start until the production values in `.env` are no longer
   the examples and the preview site is on a different registrable domain,
   and warns about missing DNS records. Edit `.env` and run it again.
7. Runs `make up`, waits for all four services to become healthy and runs
   the smoke test against `TEMPORA_APP_ORIGIN`.

Then create the first administrator as below. `./setup.sh --mode local`
checks a development machine instead (any directory, no user, swap or
firewall changes); `./setup.sh --help` lists every option.

The start step has not yet been run on a real server; the checks,
installation and configuration steps were tested in fresh Ubuntu 24.04
and Debian 12 containers.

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
