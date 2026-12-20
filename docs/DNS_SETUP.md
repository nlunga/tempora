# DNS setup for receiving domains

Tempora **receives** mail. It does not send any. This guide separates what
receiving requires from what only matters for sending (outbound
authentication). The only records needed to receive mail are an **MX** record
for each receiving domain and an **A/AAAA** record for the MX hostname.

Placeholders used below:

| Placeholder | Meaning | Example |
|---|---|---|
| `mail.example` | A receiving domain (addresses look like `k7m2…@mail.example`) | `inbox.example.net` |
| `mx.example.net` | The server's MX hostname (`TEMPORA_MX_HOSTNAME`) | `mx.tempora.example.net` |
| `203.0.113.10` / `2001:db8::10` | The server's public IPv4 / IPv6 | |

## Summary

| Record | Needed to receive? | Purpose |
|---|---|---|
| MX for each receiving domain | **Yes** | Tells senders where to deliver mail |
| A (and optionally AAAA) for the MX hostname | **Yes** | Lets senders reach the MX host |
| TCP port 25 reachable from the internet | **Yes** | Where SMTP delivery happens (not DNS, but required) |
| TLS certificate for the MX hostname | Recommended | Encrypts delivery (STARTTLS); most senders fall back to plaintext without it |
| PTR (reverse DNS) | No | Matters for **sending** reputation; good hygiene only |
| SPF | No | Outbound authentication; for a receive-only domain, use it to say "never sends" |
| DKIM | No | Outbound signing; Tempora signs nothing, so no keys are needed |
| DMARC | No | Outbound policy; for a receive-only domain, use it to reject spoofed mail |

## 1. MX record (required, per receiving domain)

```
mail.example.    3600  IN  MX  10  mx.example.net.
```

- The target must be a **hostname** with A/AAAA records, not an IP address
  and not a CNAME (RFC 2181 §10.3, RFC 5321 §5.1).
- Every receiving domain can point to the same MX hostname. One server and
  one certificate serve them all.
- Do not add MX records for other servers (for example a "backup MX")
  unless they forward to Tempora. Senders deliver to whichever host they
  reach, and mail delivered elsewhere never reaches the inbox. The health
  check reports this as **degraded**.
- A domain whose only MX is `.` (a "null MX", RFC 7505) refuses all mail.
  The health check reports this as **failing**.
- If a domain has no MX record at all, some senders fall back to its A
  record. Tempora treats that as **failing**, because the fallback is
  unreliable. Always publish an MX record.

## 2. A/AAAA record for the MX hostname (required)

```
mx.example.net.   3600  IN  A     203.0.113.10
mx.example.net.   3600  IN  AAAA  2001:db8::10    ; only if Postfix listens on IPv6 (not by default)
```

- Publish AAAA **only** if the server accepts SMTP on IPv6. Otherwise senders
  that try IPv6 first fail and have to retry over IPv4, which delays mail.
  Tempora's Postfix listens on IPv4 only (`inet_protocols = ipv4` in
  `deploy/postfix/main.cf`), so with the shipped configuration publish an
  A record only.
- Set `TEMPORA_DOMAIN_PUBLIC_IPS=203.0.113.10,2001:db8::10` and the health
  check will confirm the MX hostname resolves to this server.

## 3. Port 25

Inbound TCP 25 must reach the server, so check the provider's firewall or
security group as well as the host firewall. Some providers block port 25
on new accounts. That block is usually on outbound traffic, which Tempora
does not need, but confirm inbound is open. You can test from another
machine with `nc -v mx.example.net 25`; a `220` banner means it works.

## 4. TLS certificate (recommended)

Senders use STARTTLS when the server offers it. Tempora's Postfix offers
STARTTLS once a certificate for `mx.example.net` is placed in
`secrets/smtp-tls/` as `fullchain.pem` and `privkey.pem` (see
[SECURITY.md](SECURITY.md#deployment-checklist)). Notes:

- The certificate must cover the MX hostname, not the receiving domains.
- Most senders accept any certificate in opportunistic mode. A valid,
  publicly trusted certificate is still recommended.
- MTA-STS and DANE can require TLS for delivery. Both are optional and
  not needed to receive mail.

## 5. Reverse DNS (PTR): not needed to receive

PTR records affect the reputation of a server that **sends** mail. Senders
do not check the receiving server's PTR. Setting the server IP's PTR to
`mx.example.net` (through your hosting provider) is still good practice, but
nothing in Tempora depends on it.

## 6. SPF, DKIM, DMARC: outbound authentication

These let *receivers* verify mail that claims to come *from* a domain.
**None of them is needed for Tempora to receive mail.** Mail arriving from
senders that lack SPF or DKIM is still delivered to the inbox.

Receiving domains never send mail, so the recommended setup tells
the world that and stops spammers from forging them:

```
mail.example.           3600  IN  TXT  "v=spf1 -all"
_dmarc.mail.example.    3600  IN  TXT  "v=DMARC1; p=reject"
```

- **SPF** `-all`: no server is authorised to send as `mail.example`.
- **DKIM**: nothing to publish, because Tempora signs no mail.
- **DMARC** `p=reject`: receivers should reject mail that fails SPF/DKIM
  for this domain. Since nothing legitimate is sent, that is all forged mail.

`tempora-api domains check` reports whether these records exist, for
information only. They never change a domain's health.

## 7. Verify

After DNS changes propagate (up to the old record's TTL), run:

```sh
make domains ARGS="check mail.example"
# or: docker compose exec api tempora-api domains check mail.example
```

Example output for a domain whose MX still points at the previous provider:

```
[fail] mx      MX points to mx.oldprovider.example (priority 10), not this server (mx.example.net). Mail for mail.example will not arrive here.
[info] spf     SPF record: "v=spf1 include:_spf.oldprovider.example ~all".
[info] dmarc   No DMARC record. …
Result: failing
```

Manual checks:

```sh
dig +short MX mail.example
dig +short A mx.example.net
dig +short TXT mail.example
```

## What health means

| Status | Meaning | New addresses? |
|---|---|---|
| `unknown` | Not checked yet (or checks are off) | Yes |
| `healthy` | MX → this server, and the MX host resolves (to the expected IPs, if set) | Yes |
| `degraded` | Works, but with a problem: extra MX hosts not managed by Tempora, or a temporary DNS failure | Only when no healthy domain is available |
| `failing` | Mail cannot arrive: no MX, null MX, MX pointing elsewhere, MX host unresolvable or at the wrong IP | **Never** |

Checks run every `TEMPORA_DOMAIN_HEALTH_INTERVAL` (default 15 minutes) and
on `domains add`. A temporary DNS error makes a domain degraded, never
failing, so a resolver outage cannot take every domain out of service.

Visitors never see health information. A failing domain is simply left out
of the public domain list.

## Before you change DNS

- Lower the TTL (e.g. to 300) a day before moving MX records, so the change
  propagates quickly.
- Add the domain in Tempora (`domains add`) **before** pointing its MX
  records here, and confirm it reports healthy afterwards.
- To retire a domain, first `domains disable` it so no new addresses are
  created. Wait for existing mailboxes to expire (`TEMPORA_MAILBOX_MAX_LIFETIME`),
  then move its MX records away.
