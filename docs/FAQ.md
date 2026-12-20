# Frequently asked questions

## Using Tempora

**Do I need an account?**
No. Opening the site creates an address for you. Access to it is a secret
stored in a cookie in your browser.

**How long does an address last?**
Two hours by default, extendable a few times up to 24 hours. The operator
of each site can change these limits. The card shows the time left.

**Can I send or reply from it?**
No. Tempora only receives mail.

**Why don't I see images in my messages?**
Messages open as plain text so that senders can't track when you open
them. Choose **HTML** for the original layout and **Load remote images**
if you want the images (which tells the sender you opened it).

**Is it safe to open attachments?**
Attachments come from strangers and are not virus-scanned. They are always
downloaded, never opened in the browser, and files that can run programs
are marked with a warning. Open only what you expected.

**Can someone else read my inbox?**
Not without your browser's cookie. Knowing the address lets people send
to it, not read it. The cookie can't be read by scripts and never appears
in links.

**I cleared my cookies (or switched devices) and lost my address.**
The address belongs to the browser that created it, by design: there is
no account to recover it with. Create a new one.

**What happens when it expires?**
The address and all its messages and attachments are deleted from the
server. The address is not handed out again.

**Mail I expected never arrived.**
Check the address was copied exactly and hasn't expired. Some services
refuse disposable addresses or delay their mail. Mail sent after expiry is
rejected, not stored.

**Why can't I create more addresses?**
Each browser can hold a limited number of active addresses (5 by default),
and creation is rate-limited, to prevent abuse. Delete one you no longer
need or wait a little.

## Running Tempora

**What does it need?**
One Linux server with Docker, 1 GB of RAM at the very least (2 GB
recommended), inbound port 25, and domain names you control
([DEPLOYMENT.md](DEPLOYMENT.md)).

**Does it need a database server?**
No. It uses SQLite files inside Docker volumes. PostgreSQL is planned but
**not supported** ([POSTGRESQL_MIGRATION.md](POSTGRESQL_MIGRATION.md)).

**Can one installation serve several domains?**
Yes. Point each domain's MX record at the same mail hostname and add it in
the admin console ([DOMAIN_MANAGEMENT.md](DOMAIN_MANAGEMENT.md)).

**Do I need SPF, DKIM or DMARC?**
Not to receive mail. For receive-only domains, `v=spf1 -all` and a DMARC
`p=reject` record stop others from sending mail in the domain's name
([DNS_SETUP.md](DNS_SETUP.md)).

**Why a separate domain for previews?**
HTML email is untrusted. Rendering it on a different registrable domain
means even a sanitiser bug couldn't reach the app's cookies
([EMAIL_PREVIEW_SECURITY.md](EMAIL_PREVIEW_SECURITY.md)).

**How many users can it handle?**
It depends on the server; see [PERFORMANCE.md](PERFORMANCE.md) for what
each profile was measured to handle on one machine. Those figures are not
a capacity guarantee.

**How do I create an administrator?**
`make admin ARGS="users add alice --role=admin"` on the server. There is no
sign-up page ([ADMIN_MANUAL.md](ADMIN_MANUAL.md)).

**What is logged?**
Application logs contain no message content, mailbox credentials, email
addresses or client IP addresses. Postfix's log records sending servers and
envelope addresses, as every mail server's does. Logs are rotated by size
([SECURITY.md](SECURITY.md#privacy-controls)).

**What must I back up?**
The core database, the attachment files, `secrets/` and `.env`.
`deploy/scripts/backup.sh` packs all four
([BACKUP_AND_RESTORE.md](BACKUP_AND_RESTORE.md)).

**I lost `secrets/mailbox_key`.**
Every existing mailbox becomes unreadable; new ones work after
`make secrets` and a restart. Restore it from a backup if you have one.

**Is it secure?**
It was built and reviewed with security as a requirement: threat model,
security review, automated security tests and scanners in CI
([THREAT_MODEL.md](THREAT_MODEL.md), [SECURITY_REVIEW.md](SECURITY_REVIEW.md)).
No software is free of vulnerabilities, and the residual risks are listed
in the threat model.

**Will my domains get blocklisted?**
Sites that refuse disposable addresses keep lists of such domains, and
Tempora's domains will likely end up on them over time. Use domains
dedicated to Tempora, and rotate in new ones if needed.

**Can I run it behind my existing nginx?**
Not out of the box: client addresses would be lost and every visitor would
share one rate limit. See [DEPLOYMENT.md](DEPLOYMENT.md#10-reverse-proxy).
