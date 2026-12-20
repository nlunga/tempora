# Deployment guide

A complete walkthrough for running Tempora on a single Linux VPS: from a
fresh server to a monitored, backed-up production service. It assumes
Ubuntu 24.04 LTS or Debian 12; other distributions work with their own
package commands.

**What was tested and what was not.** The commands that run inside the
project (configuration, `make up`, secrets, smoke test, admin CLI, backup,
restore, key rotation) were run against real stacks during development
([test evidence](test-evidence/)). The host-level steps (provider console,
`ufw`, the Docker installation, DNS at a registrar, certificates from a
public CA) depend on your provider and could not be tested from the
development environment. They follow the vendors' documented procedures.

Placeholders used throughout:

| Placeholder | Meaning |
|---|---|
| `tempora.example.com` | The application site |
| `tempora-view.example.net` | The isolated email preview site (a different registrable domain) |
| `mx.tempora.example.com` | The server's mail hostname (`TEMPORA_MX_HOSTNAME`) |
| `inbox.example.org`, `mail.example.net` | Receiving domains: visitors get addresses at these |
| `203.0.113.10` | The server's public IPv4 address |

Architecture background: [diagrams/deployment-topology.md](diagrams/deployment-topology.md).

## 1. Prepare the server

Choose a size from [PERFORMANCE.md](PERFORMANCE.md#deployment-profiles):
1 GB RAM is a constrained profile, 2 GB is recommended. Make sure the
provider allows **inbound** TCP port 25 (some block it on new accounts; ask
support if `nc -v 203.0.113.10 25` from elsewhere times out later).

As root on the new server:

```sh
apt-get update && apt-get -y upgrade
apt-get -y install git make curl ca-certificates ufw unattended-upgrades
dpkg-reconfigure -plow unattended-upgrades     # automatic security updates

adduser --disabled-password --gecos "" tempora # an unprivileged operator account
mkdir -p /home/tempora/.ssh
cp ~/.ssh/authorized_keys /home/tempora/.ssh/
chown -R tempora:tempora /home/tempora/.ssh && chmod 700 /home/tempora/.ssh
```

Harden SSH in `/etc/ssh/sshd_config` (`PasswordAuthentication no`,
`PermitRootLogin no`), then `systemctl restart ssh`. Keep your current
session open until you have confirmed that a new key-based login as
`tempora` works.

If the server has less than 2 GB of RAM, add swap so builds don't fail:

```sh
fallocate -l 2G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
echo '/swapfile none swap sw 0 0' >> /etc/fstab
```

## 2. Plan the domains

You need four kinds of name. They can all live under domains you already
own:

| Name | Used for | Record |
|---|---|---|
| Application site | The web app and API | A → server |
| Preview site | HTML email rendering, isolated from the app's cookies | A → server; **a different registrable domain** ([why](EMAIL_PREVIEW_SECURITY.md)) |
| Mail hostname | Where senders deliver | A → server |
| Receiving domains | The `@domain` part of addresses | MX → mail hostname |

Use receiving domains that are dedicated to Tempora. Disposable-address
domains end up on blocklists that sites use to refuse sign-ups, which can
affect anything else that shares the domain.

## 3. DNS records

At your DNS provider, create:

```
tempora.example.com.        A    203.0.113.10
tempora-view.example.net.   A    203.0.113.10
mx.tempora.example.com.     A    203.0.113.10
inbox.example.org.          MX   10 mx.tempora.example.com.
mail.example.net.           MX   10 mx.tempora.example.com.
```

Optional but recommended for receive-only domains (they tell other servers
the domain never sends mail, so spoofed mail claiming to be from it is
rejected):

```
inbox.example.org.          TXT  "v=spf1 -all"
_dmarc.inbox.example.org.   TXT  "v=DMARC1; p=reject"
```

Don't publish an AAAA record for the mail hostname: Postfix listens on
IPv4 only (`inet_protocols = ipv4`), so senders trying IPv6 first would
fail and have to fall back. AAAA records for the web hostnames are fine if
the server has IPv6 and Docker is set up for it (not tested). Everything
about receiving-domain DNS, including verification and what the health
states mean, is in [DNS_SETUP.md](DNS_SETUP.md). Check propagation before
continuing:

```sh
dig +short A tempora.example.com
dig +short MX inbox.example.org
```

## 4. Firewall

Open only SSH, SMTP, HTTP and HTTPS:

```sh
ufw default deny incoming
ufw default allow outgoing
ufw allow 22/tcp              # restrict to your address if you can: ufw allow from 198.51.100.7 to any port 22
ufw allow 25/tcp
ufw allow 80/tcp
ufw allow 443/tcp
ufw enable
```

Also open these ports in the provider's cloud firewall or security group
if it has one. Docker writes its own iptables rules for published ports,
which bypass `ufw`. Tempora publishes only 25, 80 and 443 (see
[ARCHITECTURE.md](ARCHITECTURE.md#networks-and-exposure)), so this is
consistent, but don't publish extra container ports expecting `ufw` to
block them.

## 5. Install Docker

Install Docker Engine and the Compose plugin from Docker's repository
(the distribution's `docker.io` package is often too old). From Docker's
documentation for Ubuntu:

```sh
install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
chmod a+r /etc/apt/keyrings/docker.asc
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] \
  https://download.docker.com/linux/ubuntu $(. /etc/os-release && echo "$VERSION_CODENAME") stable" \
  > /etc/apt/sources.list.d/docker.list
apt-get update
apt-get -y install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
usermod -aG docker tempora
```

On Debian replace `ubuntu` with `debian` in both URLs. Membership of the
`docker` group is equivalent to root on the host: give it only to people
who administer the server. Verify:

```sh
docker version && docker compose version
```

## 6. Deploy the project

As `tempora`:

```sh
sudo mkdir -p /opt/tempora && sudo chown tempora:tempora /opt/tempora
git clone https://github.com/nlunga/tempora.git /opt/tempora
cd /opt/tempora
git checkout develop          # latest integrated work; use a release tag once releases are published (CHANGELOG.md)
cp .env.example .env
chmod 600 .env
make secrets                  # creates ./secrets (mode 0700) with random keys
```

`./secrets` holds the internal service token, the mailbox key (verifies
every mailbox credential), the admin key (encrypts MFA secrets) and the
previous mailbox key used during rotations (empty). Never commit it, and
include it in backups ([BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md)):
without the mailbox key, every existing mailbox becomes unreadable.

## 7. Configure the environment

Edit `/opt/tempora/.env`. The values that must change from the example:

```sh
TEMPORA_VERSION=2026.12.20              # any tag; change it per update so old images remain for rollback
TEMPORA_ABUSE_EMAIL=abuse@example.com   # shown on the privacy, terms and abuse pages

TEMPORA_SITE_ADDRESS=tempora.example.com
TEMPORA_APP_ORIGIN=https://tempora.example.com
TEMPORA_PREVIEW_SITE_ADDRESS=tempora-view.example.net
TEMPORA_PREVIEW_ORIGIN=https://tempora-view.example.net

TEMPORA_MX_HOSTNAME=mx.tempora.example.com
TEMPORA_DOMAINS=inbox.example.org,mail.example.net
TEMPORA_DOMAIN_PUBLIC_IPS=203.0.113.10

TEMPORA_ADMIN_ALLOWED_NETWORKS=198.51.100.7/32   # your office or VPN; empty allows any network
```

Keep `TEMPORA_COOKIE_SECURE=true` and `TEMPORA_DOMAIN_HEALTH_CHECKS=true`.
Choose the deployment profile that matches the server's memory: it sets
container memory limits, Go memory limits, worker counts and the Postfix
process limit. Pass it to every `make` command (`make up PROFILE=1gb`).
The Makefile reads `PROFILE` (default `2gb`) and adds
`deploy/profiles/$PROFILE.env`. Plain `docker compose` commands without
that file use the compose defaults, which equal the 2gb profile. How the
configuration layers combine is explained in
[CONFIGURATION.md](CONFIGURATION.md); every variable is listed in
[ENVIRONMENT_VARIABLES.md](ENVIRONMENT_VARIABLES.md).

## 8. SMTP

Postfix runs in the `postfix` container and listens on port 25. It accepts
mail only for active receiving domains and live mailboxes, asking the
mailer for each recipient; everything else is refused during the SMTP
conversation, so Tempora never sends bounces. It never relays and sends no
mail at all. Details: [EMAIL_INFRASTRUCTURE.md](EMAIL_INFRASTRUCTURE.md).

Settings you may want to adjust in `.env`:

| Variable | Default | Purpose |
|---|---|---|
| `TEMPORA_SMTP_MESSAGE_SIZE_LIMIT` | 10 MiB | Largest message accepted |
| `TEMPORA_MAX_ATTACHMENT_BYTES` | 10 MiB | Largest single attachment stored |
| `TEMPORA_SMTP_PROCESS_LIMIT` | set by the profile | Concurrent SMTP sessions |
| `TEMPORA_SMTP_LIMIT_EXCEPTIONS` | — | Networks exempt from per-client SMTP limits (never the open internet) |

STARTTLS is set up in [step 11](#11-tls).

## 9. Multiple receiving domains

Every receiving domain points its MX record at the same mail hostname, and
one server receives for all of them
([diagram](diagrams/multiple-domain-routing.md)). Domains listed in
`TEMPORA_DOMAINS` are created on first start; after that, manage them in
the admin console (*Domains*) or with the CLI:

```sh
make domains ARGS="add mail.example.net"
make domains ARGS="check mail.example.net"
make domains ARGS="list"
```

Add the domain in Tempora before pointing its MX record here, then confirm
it reports `healthy`. New addresses are spread across healthy domains
(least recently used by default). Domain operations, weights and the
selection strategies are in [DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md).

## 10. Reverse proxy

The `web` container runs Caddy, which is the reverse proxy: it terminates
TLS, serves the frontend, proxies `/api/*` to the API (streaming live
events without buffering) and serves the preview site to the API's
isolated preview listener. The internal API is never routed. No other
proxy is needed, and the recommended setup is Caddy directly on ports 80
and 443.

Running behind another proxy on the same host (for example an existing
nginx) is possible by binding Caddy to a local port
(`TEMPORA_HTTP_PORT=127.0.0.1:8088`, `TEMPORA_SITE_ADDRESS=:8080`), but it
is **not tested** and has a consequence: Caddy does not trust the outer
proxy's `X-Forwarded-For`, so every visitor would appear to come from the
proxy and share one set of rate limits. Avoid it unless you also configure
Caddy's `trusted_proxies` for the outer proxy.

## 11. TLS

**Web and preview sites:** automatic. With hostnames in
`TEMPORA_SITE_ADDRESS` and `TEMPORA_PREVIEW_SITE_ADDRESS`, Caddy obtains
and renews Let's Encrypt certificates on first start, using port 80 for
the challenge. Certificates are kept in the `caddy_data` volume. HSTS is
sent for one year.

**SMTP (STARTTLS):** recommended. Postfix offers STARTTLS when
`secrets/smtp-tls/fullchain.pem` and `privkey.pem` exist for the mail
hostname. One way to get them is certbot in standalone mode, briefly
stopping Caddy so certbot can use port 80:

```sh
sudo apt-get -y install certbot
sudo certbot certonly --standalone -d mx.tempora.example.com \
  --pre-hook  "cd /opt/tempora && docker compose stop web" \
  --post-hook "cd /opt/tempora && docker compose start web" \
  --deploy-hook "install -m 0444 \$RENEWED_LINEAGE/fullchain.pem \$RENEWED_LINEAGE/privkey.pem /opt/tempora/secrets/smtp-tls/ && cd /opt/tempora && docker compose restart postfix"
```

The hooks are saved, so automatic renewals repeat them (about 10 seconds
of web downtime every 60 days). A DNS-01 challenge avoids the downtime if
your DNS provider has a certbot plugin. After the first certificate,
`docker compose logs postfix | grep STARTTLS` should show
`STARTTLS enabled with the certificate in /etc/postfix/tls`. Senders may
still deliver without TLS; inbound mail cannot require it.

## 12. Start and initialise the database

```sh
cd /opt/tempora
make up PROFILE=2gb
make ps PROFILE=2gb
```

The first build takes a few minutes. On start the API creates the SQLite
database in the `api_data` volume and applies all migrations; the mailer
does the same for its queue database in `mailer_data`. No separate
initialisation step exists. Confirm:

```sh
docker compose logs api | grep -m1 'database ready'    # shows schema_version
make admin ARGS="users add alice --role=admin"     # first administrator; prints the password once
make admin ARGS="users mfa enable alice"           # scan the printed URI into an authenticator app
```

Sign in at `https://tempora.example.com/admin`. Database schema and
migration details: [DATABASE.md](DATABASE.md).

## 13. Health checks

Each container has a Docker health check, and `make ps` shows
`healthy` when all pass. From outside:

```sh
make smoke TEMPORA_BASE_URL=https://tempora.example.com TEMPORA_SMTP_HOST=mx.tempora.example.com
curl -fsS https://tempora.example.com/api/v1/health      # process up
curl -fsS https://tempora.example.com/api/v1/ready       # database and migrations ok
```

`make smoke` runs 20 checks: the frontend, health and readiness, internal
API not exposed, SMTP banner, relaying refused, unknown recipients
rejected, VRFY disabled, admin authentication, security headers, CSRF and a
full mailbox round trip. Then send a real message from an external mail
account to an address on the site and watch it arrive.

For an external uptime monitor, poll `/api/v1/ready` (HTTP 200 when
healthy, 503 otherwise) and TCP port 25.

## 14. Monitoring

Monitoring is built in: the admin console's *Overview* shows service
health, traffic, abuse signals, mail flow, queue, database, storage and
backups, refreshed every 30 seconds
([diagram](diagrams/monitoring-architecture.md)). Nothing extra needs
installing.

Optionally, scrape Prometheus metrics from both services. They are served
on the internal networks only and require the internal token, so a
scraper has to run on the same host and join the `core` network. Details
and metric names: [MONITORING.md](MONITORING.md#prometheus-metrics).

Container logs are rotated by Docker (`TEMPORA_LOG_MAX_SIZE` ×
`TEMPORA_LOG_MAX_FILES` per container, set by the profile):

```sh
docker compose logs --since 1h api mailer postfix
```

## 15. Alerts

The API evaluates alert rules every minute: SMTP listener down, mailer
unreachable, queue depth or age too high, disk almost full, server-error
rate, a high SMTP rejection ratio, failed mailbox authorizations, stale
backups and others. Active alerts and their history appear on the console.
To be notified, set a webhook that accepts a JSON POST:

```sh
TEMPORA_ALERT_WEBHOOK_URL=https://hooks.example.com/tempora
```

Then `make up PROFILE=2gb` to apply it. Thresholds
(`TEMPORA_ALERT_*`), the payload format and each rule's meaning are in
[MONITORING.md](MONITORING.md#alerts).

## 16. Backups

The API takes a database snapshot every 24 hours into the `api_backups`
volume and keeps 7. Those stay on the same disk. For real protection, run
a full backup (database snapshot, attachments, secrets and `.env`) and copy
it off the server. For example, daily from the `tempora` user's crontab:

```sh
15 3 * * * cd /opt/tempora && sh deploy/scripts/backup.sh /var/backups/tempora >/dev/null && find /var/backups/tempora -name 'tempora-full-*.tar.gz' -mtime +14 -delete
```

The archive contains the secrets. Encrypt it before it leaves the server
and store it somewhere the server itself cannot delete. Full details:
[BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md).

## 17. Restoring

On the same server:

```sh
sh deploy/scripts/restore.sh /var/backups/tempora/tempora-full-20261220T031500Z.tar.gz
```

On a new server, after steps 1–7 (with a fresh clone and any `.env`):

```sh
make up PROFILE=2gb           # creates the volumes once
sh deploy/scripts/restore.sh --with-secrets tempora-full-20261220T031500Z.tar.gz
make up PROFILE=2gb           # applies the restored .env
```

Mailboxes created after the backup are lost; existing visitors keep access
to mailboxes that existed at backup time. Point DNS at the new server last.
The procedure, what to check afterwards and what the restore was tested
against are in [BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md#restoring).

## 18. Updates

```sh
cd /opt/tempora
sh deploy/scripts/backup.sh /var/backups/tempora
git fetch && git log --oneline HEAD..@{u}            # what is coming
git pull
make secrets                                         # adds new secret files, keeps existing ones
sed -i "s/^TEMPORA_VERSION=.*/TEMPORA_VERSION=$(date +%Y.%m.%d)/" .env
make up PROFILE=2gb
make smoke TEMPORA_BASE_URL=https://tempora.example.com TEMPORA_SMTP_HOST=mx.tempora.example.com
```

Read [CHANGELOG.md](../CHANGELOG.md) before updating; it lists required
steps. Migrations run automatically when the API starts. Postfix keeps
accepting mail while the API and mailer restart: recipient checks answer
"try again later" for those seconds, and senders retry. More in
[MAINTENANCE.md](MAINTENANCE.md#updating).

## 19. Rollbacks

Because `TEMPORA_VERSION` changes per update, the previous images are
still on the server:

```sh
cd /opt/tempora
git checkout <previous commit or tag>
sed -i "s/^TEMPORA_VERSION=.*/TEMPORA_VERSION=<previous version>/" .env
docker compose --env-file .env --env-file deploy/profiles/2gb.env up -d --no-build --wait
```

**If the update added a database migration, also restore the backup taken
before the update.** A release from Phase 13 on refuses to start on a
database a newer release has migrated (`database schema is newer than this
release`); older releases start silently on a schema they do not know.
Restoring the pre-update backup loses mailboxes
created since the update. Check with
`git diff <previous>..<new> --stat -- internal/api/store/sqlite/migrations internal/mailer/queue/migrations`.
See [MAINTENANCE.md](MAINTENANCE.md#rolling-back).

## 20. Troubleshooting

| Symptom | First check |
|---|---|
| Site unreachable or certificate errors | DNS A records, ports 80/443 open, `docker compose logs web` |
| No mail arrives | MX record, port 25 reachable from outside, domain health in the console, `docker compose logs postfix mailer` |
| A container restarts | `docker compose ps`, `docker inspect --format '{{.State.OOMKilled}}' <container>`; raise the profile |
| Console says "SMTP unavailable" | Normal for up to 30 s after startup; otherwise `docker compose logs postfix` |
| Admin console answers 404 | `TEMPORA_ADMIN_ALLOWED_NETWORKS` does not include your address |

Many more cases, with causes and fixes: [TROUBLESHOOTING.md](TROUBLESHOOTING.md).
