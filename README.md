# acme-dns-smbind

A fork of [acme-dns](https://github.com/joohoi/acme-dns) for ZFN, University of Bremen, that
authenticates **every update against smbind zone permissions and a per-site DNS check**.
Instead of issuing API keys, the server logs in to the configured
[smbind](https://smbind.zfn.uni-bremen.de/) instance with the credentials presented in each
request and accepts the update only if (1) the user is allowed to modify the zone of the
request's site domain and (2) that site's `_acme-challenge` record CNAMEs to the label being
written. There is no registration endpoint and no credential store: the smbind user/password
*are* the API credentials.

The original project's motivation (a minimal-surface API exclusively for ACME DNS-challenge TXT
records) is kept: https://www.eff.org/deeplinks/2018/02/technical-deep-dive-securing-automation-acme-dns-challenge-validation

This service supports the university's **[HARICA](https://www.harica.gr/)** certificate
provisioning with the **dns-01** challenge for hosts that cannot do the usual http-01
validation. See [Working with HARICA](#working-with-harica).

> **Examples below:** all examples use the dedicated smbind zone **`acme.uni-bremen.de`** as the
> acme-dns domain. If a different zone name was chosen, substitute it throughout.

## How it works

```
                    DNS lookup by the CA (HARICA)
                    ┌──────────────────────────────────────────────┐
                    │  TXT _acme-challenge.your-site.uni-bremen.de │
                    │        └─ CNAME ─┐                           │
                    └──────────────────┼───────────────────────────┘
                                       ▼
                    TXT  a097455b.acme.uni-bremen.de
                                       │
                                       ▼
   certbot ◄──auth hook── acme-dns-client ──POST /update──► acme-dns-smbind ──login + zone check──► smbind
   (43-char hash)        (X-Api-User/-Key =                (accepts only if the user may modify
                          smbind user/pass,                     the site's zone AND the site's
                          subdomain + domain)                   _acme-challenge CNAMEs to the label)
```

1. Your zone gets one static `_acme-challenge` **CNAME** pointing to a subdomain on the acme-dns
   domain (`acme.uni-bremen.de`). This CNAME is the per-site authorization artifact.
2. Certbot asks the acme-dns server to store the 43-character challenge hash under that subdomain,
   naming the site domain (`domain` field) in the same request.
3. The server re-validates on every update: the presented smbind credentials, the user's right to
   modify the site's zone, and that the site's `_acme-challenge` CNAME actually points to the
   label being written. Any failure declines the change.
4. HARICA follows the CNAME, reads the TXT, and issues the certificate.

## Features

- Simplified DNS server that serves ACME DNS challenges (TXT)
- **smbind permission check + per-site CNAME check on every update**: the presented
  smbind user/password must be allowed to modify the zone of the request's site domain, AND
  that site's `_acme-challenge` record must CNAME to the label being written;
  no other credential mechanism exists
- Minimal storage: exactly one 43-character TXT value per subdomain label, nothing else
  can be stored or served dynamically
- Static records (A, AAAA, NS, SOA) for the acme-dns zone from the operator config
- HTTP API with your own TLS certificate (HARICA) or automatic Let's Encrypt
- SQLite & PostgreSQL as DB backends

## Permission model

There is **no registration endpoint** and the server issues **no credentials**.
The only credential mechanism is smbind, combined with a per-site DNS check. Every
`POST /update` is accepted **only** if all three of these hold, at that moment:

1. The presented **smbind username and password** (`X-Api-User` / `X-Api-Key` headers)
   are valid for the configured smbind instance (`[smbind] url`).
2. smbind reports that the user is allowed to modify **the zone containing the site
   domain** — the `domain` field of the request (e.g. `your-site.uni-bremen.de`),
   matched by suffix, exactly like smbind's own zone permissions.
3. **The site is linked to the label:** a live DNS check verifies that
   `_acme-challenge.<domain>` CNAMEs to `<subdomain>.<general.domain>` — the one-time
   CNAME the DNS operators create per site. The label the request wants to write must
   be the label that this site's challenge actually points at.

| Result | HTTP status | Body |
|---|---|---|
| Missing `domain` field | 400 | `{"error": "missing_domain"}` |
| Invalid `domain` syntax | 400 | `{"error": "bad_domain"}` |
| Missing `X-Api-User`/`X-Api-Key` | 401 | `{"error": "missing_credentials"}` |
| smbind rejects the credentials | 401 | `{"error": "invalid_smbind_credentials"}` |
| smbind unreachable | 502 | `{"error": "smbind_unavailable"}` |
| user cannot modify the site's zone | 403 | `{"error": "site_zone_not_modifiable"}` |
| no CNAME / CNAME to a different label | 403 | `{"error": "cname_not_linked"}` |
| no definitive CNAME answer (all nameservers failed) | 502 | `{"error": "cname_check_failed"}` |

**Consequences for the university:**

- A user can write **only the labels the DNS operators assigned to sites in zones the
  user may modify**. Overwriting a foreign group's label is impossible: the CNAME of the
  foreign site points to the foreign label, so writing your own label changes nothing for
  them, and writing *their* label requires both a CNAME check against your own site (which
  fails) and zone rights you don't have.
- **Write access to the acme-dns zone itself is not required** — the acme-dns zone is
  operator-only. Site owners need only the zone rights they already have for their A
  records (regular smbind users may modify their own zone for A records; that is enough).
- The CNAME check is fail-closed: if no nameserver yields a definitive answer, the update
  is rejected with 502. Configure `[smbind] cname_dns` with the university's
  authoritative nameservers (recommended; see the [configuration](#configuration) section).

## Working with HARICA

The University of Bremen obtains its certificates from
[HARICA](https://www.harica.gr/) (Hellenic Academic & Research Institutions Certification
Authority) through [CertManager](https://cm.harica.gr/) with the university's Academic Login.
HARICA's own guides: [ACME Instructions](https://www.harica.gr/en/guides/acme-instructions/)
and [Flexible ACME](https://www.harica.gr/en/guides/harica-flexible-acme/).

**Which path do you need?**

- **http-01 (default, no acme-dns):** if your host can serve
  `http://<domain>/.well-known/acme-challenge/`, use plain certbot http-01. See the
  university's existing guide:
  <https://mscneuro.neuro.uni-bremen.de/index.php/AMCE_SSL>
- **dns-01 (this service):** use acme-dns when http-01 is impossible — Docker hosts without
  port 80 exposed, cloud VMs, firewalled or NATed systems, etc. This server plus the
  [acme-dns-client](https://github.com/davrot/acme-dns-client) implement that flow. HARICA
  follows CNAMEs for dns-01 validation, which is how acme-dns works.

**ACME account & EAB:** log in to [CertManager](https://cm.harica.gr/Login) (Academic Login),
go to **ACME** and create your endpoint. The **Details** tab gives you:

- the **Server URL** (`https://acme.harica.gr/<alias>/directory`),
- the **Key ID** and **HMAC Key** of the External Account Binding (EAB).

Enterprise admins create endpoints for their organization and manage domain allow-list rules
per EAB; non-admin users should request an endpoint from their enterprise admin. Pass the
Server URL / Key ID / HMAC Key to certbot — see the
[client README](https://github.com/davrot/acme-dns-client) for the exact commands.

**Important — the DCV shortcut:** for domains that already have an active **Domain Control
Validation (DCV)** in CertManager, HARICA will *not* initiate an ACME challenge at all — it
reuses the existing validation. For such domains you need no challenge setup (http-01 *or*
dns-01) and simply request the certificate. acme-dns matters for domains **without** an
existing DCV.

**CAA (optional):** to restrict issuance of your domain to HARICA, add in your domain's zone
(e.g. via smbind):

```
your-site.uni-bremen.de.  IN  CAA  0 issue "harica.gr"
```

If no CAA records exist anywhere in your domain's zone hierarchy, any CA is allowed; a CAA
record naming a *different* CA would block HARICA.

## DNS records to set up

In this documentation:

- `acme.uni-bremen.de` is the domain of the acme-dns server (the `[general] domain` in the
  config and a dedicated smbind zone)
- `198.51.100.1` is the **public** IP address of the system running acme-dns
- `your-site.uni-bremen.de` is a site you want to certificate
- `a097455b` is the free subdomain label a user picks for their site (any unique label works)

**How the university's DNS works:** `uni-bremen.de` is one authoritative, DNSSEC-signed zone,
served by the university's nameservers (IPv4 `134.102.20.20` / `134.102.200.14`, IPv6
`2001:638:708:20::20` / `2001:638:708:30c8::14`; DNS-over-TLS on port 853 at
`ines.zfn.uni-bremen.de`). The "zones" in [smbind](https://smbind.zfn.uni-bremen.de/) —
including `neuro.uni-bremen.de`, `pip.uni-bremen.de`, etc. — are **permission units inside
that one zone, not DNS delegations** (they have no NS records). See the university's
[DNS service page](https://www.uni-bremen.de/dezernat8/basisdienste/weitere-it-dienste/domain-name-service-dns)
(subdomains of `uni-bremen.de` are free; permanent staff request domains via the
[domain application form](https://onlinetools.zfn.uni-bremen.de/server/content/onlinetools/domainantrag/domain_antrag.php)).

You need these records, and nothing else:

1. **A real delegation of the acme-dns zone** (one-off, by the DNS operators — the ZFN team
   that runs smbind and the `uni-bremen.de` zone):
   - an `NS` record for `acme.uni-bremen.de` pointing at the acme-dns server
     (self-delegation, matching `nsname` in the config), **plus a glue `A` record** for that
     NS name pointing at `198.51.100.1` — both in the `uni-bremen.de` zone
   - **no `DS` record** for `acme.uni-bremen.de`: the acme-dns server does not sign its zone.
     An unsigned delegation is a *trust cut-off* (resolvers that validate DNSSEC simply stop
     validating below it — normal recursion is unaffected); a `DS` record would make the whole
     delegated zone fail validation. This is the one place in the setup where "less is more".
2. **The smbind zone** (in smbind, at `smbind.zfn.uni-bremen.de`):
   - create the zone `acme.uni-bremen.de` — it holds the per-site challenge labels. It is
     **operator-only**: site owners do **not** need any rights on it (they need rights on
     their own site's zone instead, which they already have for A records)
   - the server itself serves these static records (from the `records` config, see
     [configuration](#configuration)):
     - `A` record for `acme.uni-bremen.de` → `198.51.100.1` (and `AAAA` if using IPv6)
     - `NS` record for `acme.uni-bremen.de`
3. **For each site that uses dns-01** (in that site's zone):
   - one CNAME: `_acme-challenge.your-site.uni-bremen.de. CNAME a097455b.acme.uni-bremen.de.`
   - **created by the central DNS team** on the site owner's request — regular smbind users
     may only add A records to their own zones (`newtype` is server-side fixed to `A`).
     One record per site, created once, reused by all renewals of that site.
   - optionally the CAA record from above (same request)

The acme-dns server **never** stores or serves A/AAAA/MX or any other record type for you —
only the challenge TXT for the subdomains it knows. What is not in the code cannot be misused.

## For the DNS admin (uni-bremen.de zone)

**What is being requested:** one delegation inside the `uni-bremen.de` zone so the acme-dns
server can serve `*.acme.uni-bremen.de` authoritatively (the ACME dns-01 challenge records).
**One-time change, two records, and explicitly no DS.**

**Current setup (fingerprinted 2026-12-19, for orientation):** the zone is served by
`ines.zfn.uni-bremen.de` (`134.102.20.20` / `2001:638:708:20::20` — primary) and
`ns.informatik.uni-bremen.de` (`134.102.200.14` / `2001:638:708:30c8::14` — secondary),
with `dns-2.dfn.de` as the DFN secondary. **The primary runs ISC BIND 9** — confirmed by
the authoritative built-in `id.server CHAOS` response (the minimal CHAOS zone
`id.server hostmaster.id.server` with serial 0 is generated only by BIND 9.13+), and the
advertised EDNS UDP size 4096 points to **9.13–9.15** (9.16+ defaults to 1232) or a newer
release with `edns-udp-size 4096` set; the exact release is hidden (`version
"Not supported"` in BIND's built-in `_bind` view — note that `version.server` is not part
of that view and gets REFUSED, while `id.server`/NSID are left disabled). The same server
also provides recursion for campus clients (no DNSSEC validation, AD flag unset), and
answers can depend on the source network (BIND views/ACLs) — verify changes from the same
network segment where you expect them to apply. The zone is DNSSEC-signed with **NSEC**
(not NSEC3) and **ECDSAP256** (algorithm 8), SOA rname `REDACTED@zfn.uni-bremen.de`,
minimum TTL 1400. If you manage the zone through smbind rather than a zone file, the same
two records go into the zone editor; delegations with glue may require the ZFN DNS admins
rather than a regular smbind user.

**Records to add to the `uni-bremen.de` zone** (adjust the addresses to the actual acme-dns
host; these lines are valid BIND zone-file syntax as-is):

```bind
; delegation of the acme-dns zone (ACME dns-01 challenge records)
acme.uni-bremen.de.  IN  NS   acme.uni-bremen.de.
; glue - mandatory because the NS name is inside the delegated zone:
acme.uni-bremen.de.  IN  A    134.102.58.42
acme.uni-bremen.de.  IN  AAAA 2001:638:708:20::42      ; only if the host has IPv6
```

No `DS` line, no `RRSIG` line — the signing run takes care of signatures (see below).

**Deliberately NOT added:**

- **No `DS` record.** The acme-dns server does not sign its zone. An unsigned delegation is
  a *trust cut-off*: validating resolvers simply stop validating below
  `acme.uni-bremen.de`; normal recursion (and HARICA's challenge lookups) are unaffected.
  A `DS` record would make the whole delegated zone fail validation — please also make sure
  your signing tooling does not auto-create one.
- No other record types for `acme.uni-bremen.de.` (A/AAAA live only as glue above; no MX,
  no TXT, no CAA). The acme-dns server serves its own A/NS/SOA inside the delegated zone.

**After the change:**

- `rndc reload` (or `rndc reload uni-bremen.de` if the server runs multiple zones) —
  or however your zone-management pipeline picks the change up.
- Zone transfer propagates it to `ns.informatik` and `dns-2.dfn.de` automatically — no
  per-server work.
- The next signing run (dnssec-signzone or the zone's key-management job) signs the new
  `NS` RRset and the glue automatically — no manual re-signing, and no serial handling
  beyond the usual.

**Matching configuration on the acme-dns server side** (the ZFN operator's `config.cfg`,
see [configuration](#configuration)): the `nsname` must be the delegated name
(`acme.uni-bremen.de`), and the `A` record in `records` must point at the **same IP as
the glue** above — if glue and served A record disagree, resolvers see inconsistent data.
Everything else in the server config is independent of how the zone is edited.

**Verification (expected results):**

```bash
# delegation + glue exist in the parent zone (RRSIGs appear with +dnssec):
$ dig @134.102.20.20 +dnssec acme.uni-bremen.de NS
# → acme.uni-bremen.de. NS acme.uni-bremen.de.  +  RRSIG
$ dig @134.102.20.20 acme.uni-bremen.de A
# → the host's IP (glue)

# the delegated zone now answers for itself (SOA is served by acme-dns, not the parent):
$ dig acme.uni-bremen.de SOA
# → nsname/nsadmin + serial from the acme-dns server's zone

# sanity: the parent zone itself still validates as before:
$ dig +dnssec zfn.uni-bremen.de A
```

*How the setup above was fingerprinted (2026-12-19, for reproducibility):*
*`dig @134.102.20.20 id.server CH TXT` → authoritative minimal CHAOS zone (BIND 9.13+);
`dig @134.102.20.20 version.server CH TXT` → REFUSED and `version.bind CH TXT` →
`"Not supported"` (version hidden via the `_bind` view); `dig @134.102.20.20 +nsid +norec`
→ root-NS referral with RA but no NSID (recursion on, NSID off); `dig @134.102.20.20
+dnssec zfn.uni-bremen.de A` → RRSIGs, NSEC on NXDOMAIN, algorithm 8; PTR of the NS IPs
→ `ines.zfn` / `ns.informatik.uni-bremen.de`.*

## Deployment (operator, ZFN)

> **Running the docker-compose stack?** See [DEPLOY.md](DEPLOY.md) for the three-service
> layout (nginx / acmedns / bind), the static IP plan, the port-53 binding decision
> (`0.0.0.0` vs Option B), bootstrap order and ufw rules.

1) **Create the delegation and the smbind zone** (the "For the DNS admin (uni-bremen.de
   zone)" section above has the exact records — NS + glue, **no DS** — and
   [DNS records to set up](#dns-records-to-set-up) the rest):
   the DNS operators add the one-off `NS` + glue delegation of `acme.uni-bremen.de` to the
   acme-dns host in the `uni-bremen.de` zone, and the matching smbind zone is created for
   the permission checks.

2) **Give the API host a HARICA certificate** for `acme.uni-bremen.de` — the plain http-01
   flow from the university guide (the host must serve port 80 once, for this one-off
   bootstrap):

   ```
   sudo certbot certonly --standalone --key-type rsa \
       --eab-kid <Key ID> --eab-hmac-key <HMAC Key> \
       --server <Server URL from CertManager> \
       --email <your-email> --agree-tos --non-interactive \
       -d acme.uni-bremen.de
   ```

   The certbot timer renews it automatically; add a deploy hook that runs
   `systemctl reload acme-dns` (or restarts the container) so the server picks up the new
   certificate.

3) **Build and install** acme-dns-smbind (see [Installation](#installation)), write the config
   (see [configuration](#configuration)) with:

   - `domain = "acme.uni-bremen.de"`, the A record in `records` pointing at the host's public IP
   - `[smbind] url = "https://smbind.zfn.uni-bremen.de/src/main.php"`
   - `tls = "cert"` with `tls_cert_privkey` / `tls_cert_fullchain` pointing at the
     `acme.uni-bremen.de` certificate

4) **Run it** (systemd unit or Docker — see below). It must be able to bind port 53.

5) **Grant smbind modify rights** on the `acme.uni-bremen.de` zone to the people/roles that
   will use dns-01.

6) **Test** with [Testing it out](#testing-it-out).

7) Tell the people on the web servers to follow the
   [client README](https://github.com/davrot/acme-dns-client) (register + certbot dns-01).

## Hardened DNS front: dnsdist in front of acme-dns

For a permanent, internet-facing deployment a hardened DNS front sits in front of the
acme-dns container, so the internet never talks to the Go server directly. The front
currently in use is **dnsdist** (PowerDNS); an equivalent **BIND 9** front is kept in
`bind/` as an alternative. Wire in exactly **one** at a time — both want host :53 and
network slot `.4`.

**dnsdist** (the current front) is a purpose-built DNS front:

- **Zone filter**: everything outside the delegated acme-dns zone is REFUSED
  (`NotRule(SuffixMatchNodeRule(...))`), and ANY queries are refused (amplification fodder).
- **Per-source-IP QPS limit** (`MaxQPSIPRule(20)` + `DropAction()`) blunts floods and
  noisy-neighbor abuse before they reach acme-dns.
- **Query logging** to `/var/log/dnsdist/queries.log` (text, appended, unbuffered).
- **Backend health check**: dnsdist sends an SOA query for the zone apex every second
  (`mustResolve = true`) and marks acme-dns down while it answers
  NXDOMAIN/SERVFAIL/REFUSED — clients never see a half-dead chain.
- The **acme-dns container's port 53 is not published** to the host; only dnsdist's is.

Files (in `/docker/compose` on the server):

- `dnsdist/dnsdist.conf` — the rule chain (zone filter, ANY refusal, QPS limit, logging)
- `dnsdist/compose.yaml` — the dnsdist service (image `powerdns/dnsdist-21`)
- `compose.yaml` — root compose wiring nginx + acmedns + dnsdist onto `acme-network`

IP plan used here: nginx `172.30.0.2`, acmedns `172.30.0.3`, dnsdist `172.30.0.4`.
Adjust the container IPs / backend address in `dnsdist/dnsdist.conf` if your subnet differs.

Deploy:

```
docker compose up -d            # brings up nginx + acmedns + dnsdist
```

Then:

- The **parent zone delegation** (`acme.neuro.uni-bremen.de` NS + glue, no DS) must point at
  the host's public IP, and the host firewall must forward external port 53 to the front
  container's address (e.g. `172.30.0.4`), **not** to acme-dns directly.
- Verify the chain: `dig @<public IP> acme.neuro.uni-bremen.de SOA` should return NOERROR
  (served by acme-dns through dnsdist), and a query for an external name should be
  REFUSED by dnsdist.

The **BIND 9 alternative** (`bind/named.conf` + `bind/compose.yaml`, image
`internetsystemsconsortium/bind9:9.20`) does the same job with `recursion no`, a
`rate-limit` block and a `type forward` zone. Note the BIND gotchas recorded in
[DEPLOY.md](DEPLOY.md#gotchas-learned-the-hard-way): a config edit does **not** reach a
running named (restart the container), and `dig ... || exit 1` healthchecks pass on
REFUSED.

This is **optional hardening for the production deployment** — it is not required for the
functioning of acme-dns itself, and it adds one more component to operate (a SPOF: if the
front is down, all challenges fail). Run it when the service graduates from test to
permanent.

## Usage (web server side)

1) **On each web server**, register the acme-dns account with your smbind credentials
   (using the [client](#client)):

   ```
   sudo acme-dns-client register -d your-site.uni-bremen.de \
       -s https://acme.uni-bremen.de \
       -acme-dns-domain acme.uni-bremen.de \
       -smbind-user your.smbind.user -smbind-pass your-smbind-password \
       -subdomain a097455b
   ```

   The client stores the credentials locally, verifies the CNAME, and from then on just pushes
   new challenge hashes to the server.

2) **Run Certbot** with the client as auth/reauth hook and your HARICA account (Server URL,
   Key ID, HMAC Key from CertManager):

   ```
   sudo certbot certonly --manual --preferred-challenges dns-01 \
       --manual-auth-hook 'acme-dns-client' \
       --manual-reauth-hook 'acme-dns-client' \
       --eab-kid <Key ID> --eab-hmac-key <HMAC Key> \
       --server <Server URL from CertManager> \
       --email <your-email> --agree-tos --non-interactive \
       -d your-site.uni-bremen.de
   ```

3) **Crontab and forget** — `certbot renew` re-runs the hooks automatically (the EAB flags are
   only needed for the very first certificate; certbot remembers the account afterwards).

## API

### Update endpoint

Updates the TXT answer content of a subdomain. Usually called automatically by the ACME client.

```POST /update```

#### Required headers
| Header name   | Description                                | Example                               |
| ------------- |--------------------------------------------|---------------------------------------|
| X-Api-User    | smbind username                             | `X-Api-User: jane.doe`                |
| X-Api-Key     | smbind password                             | `X-Api-Key: <smbind password>`        |

#### Example input
```json
{
    "subdomain": "a097455b",
    "domain": "your-site.uni-bremen.de",
    "txt": "___43_character_hash_received_from_the_ca___"
}
```

`domain` is the site's fully qualified domain (the domain the certificate is issued for) —
it is mandatory and is what the permission checks run against (see the
[permission model](#permission-model)).

#### Response

```Status: 200 OK```
```json
{
    "txt": "___43_character_hash_received_from_the_ca___"
}
```

The `txt` field must be exactly 43 characters long, otherwise the request is rejected.
Error responses follow the [permission model](#permission-model) table.

### Health check endpoint

```GET /health```

Returns status code 200 when the server is up, or is unreachable.

## Configuration

`acme-dns` reads the configuration file from `/etc/acme-dns/config.cfg` or `./config.cfg`, or
a location specified with the `-c` flag.

```bash
[general]
# DNS interface. Note that systemd-resolved may reserve port 53 on 127.0.0.53
# In this case acme-dns will error out and you will need to define the listening interface
# for example: listen = "127.0.0.1:53"
listen = "127.0.0.1:53"
# protocol, "both", "both4", "both6" or "udp", "udp4", "udp6" or "tcp", "tcp4", "tcp6"
protocol = "both"
# domain name to serve the requests off of (the acme-dns domain, e.g. acme.uni-bremen.de)
domain = "acme.uni-bremen.de"
# zone name server
nsname = "acme.uni-bremen.de"
# admin email address, where @ is substituted with .
nsadmin = "admin.zfn.uni-bremen.de"
# static records served in addition to the TXT (e.g. the A/NS records of the acme-dns domain)
records = [
    # domain pointing to the public IP of your acme-dns server
    "acme.uni-bremen.de. A 198.51.100.1",
    # specify that acme.uni-bremen.de will resolve any *.acme.uni-bremen.de records
    "acme.uni-bremen.de. NS acme.uni-bremen.de.",
]
# debug messages from CORS etc
debug = false

[database]
# Database engine to use, sqlite3 or postgres
engine = "sqlite3"
# Connection string, filename for sqlite3 and postgres://$username:$password@$host/$db_name for postgres
# Please note that the default Docker image uses path /var/lib/acme-dns/acme-dns.db for sqlite3
# For sqlite, SQLite pragmas can be set with _pragma, eg. "acme-dns.db?_pragma=busy_timeout(10000)".
# busy_timeout (milliseconds) is how long a write waits for a lock held by another process, such as
# a backup, and defaults to 5000 when not set.
connection = "/var/lib/acme-dns/acme-dns.db"
# connection = "postgres://user:password@localhost/acmedns_db"

[smbind]
# URL of the smbind DNS-administration endpoint (the main.php login page).
# MANDATORY: every update request is checked against smbind - the presented
# credentials must be allowed to modify the zone of the updated site's
# domain, and the site's _acme-challenge record must CNAME to the label
# being written (see README, "Permission model").
url = "https://smbind.zfn.uni-bremen.de/src/main.php"
# Optional: nameservers (host:port) used to verify the per-site
# _acme-challenge CNAME on every update, tried in order. "system" or an
# empty list uses the system resolver. University of Bremen authoritative
# nameservers (recommended, no recursion-cache surprises):
# cname_dns = ["134.102.20.20:53", "134.102.200.14:53"]

[api]
# listen ip eg. 127.0.0.1
ip = "0.0.0.0"
# listen port, eg. 443 for default HTTPS
port = "443"
# possible values: "letsencrypt", "letsencryptstaging", "cert", "none"
# "cert" (recommended here): your own certificate, e.g. the HARICA cert of the acme-dns domain
tls = "cert"
# only used if tls = "cert"
tls_cert_privkey = "/etc/letsencrypt/live/acme.uni-bremen.de/privkey.pem"
tls_cert_fullchain = "/etc/letsencrypt/live/acme.uni-bremen.de/fullchain.pem"
# only used if tls = "letsencrypt"
acme_cache_dir = "api-certs"
# optional e-mail address to which Let's Encrypt will send expiration notices for the API's cert
notification_email = ""
# CORS AllowOrigins, wildcards can be used
corsorigins = [
    "*"
]

[logconfig]
# logging level: "error", "warning", "info" or "debug"
loglevel = "info"
# possible values: stdout, file
logtype = "stdout"
# file path for logfile
# logfile = "./acme-dns.log"
# format, either "json" or "text"
logformat = "text"
```

## The API's own TLS certificate

The client pushes **smbind credentials** to the API, so the API *must* run over HTTPS.
Options:

1. **`tls = "cert"` (recommended for the university deployment):** a HARICA certificate for
   `acme.uni-bremen.de`, obtained with the standard http-01 flow and renewed by certbot.
   **Warning**: this certificate *must not expire*. If it does, and the certbot renewal for it
   does not reach the host (port 80 blocked), you are stuck. Keep the renewal working and add a
   deploy hook that reloads acme-dns after each renewal.
2. `tls = "letsencrypt"`: the server issues its own certificate automatically (Let's Encrypt
   only, via its own dns-01 solver). Fine if you have no HARICA cert for the acme-dns domain.
3. `tls = "none"`: plain HTTP — only sensible behind a TLS-terminating reverse proxy.

## Installation

1) Get Go 1.27 or newer — install it from [go.dev](https://golang.org/doc/install), or just
run `make setup` after cloning (it finds Go on your PATH, and installs it to
`~/.local/go` if missing).

2) Build acme-dns-smbind:
```
git clone https://github.com/davrot/acme-dns-smbind
cd acme-dns-smbind
make            # or: go build
```

3) Move the built binary to a directory in your $PATH, for example:
`sudo mv acme-dns /usr/local/bin`

4) Edit `config.cfg` to suit your needs (see [configuration](#configuration)) and place it at
`/etc/acme-dns/config.cfg`, or pass its location with `-c`.

5) systemd (optional): create a minimal service unit that runs
`/usr/local/bin/acme-dns -c /etc/acme-dns/config.cfg` with `AmbientCapabilities=CAP_NET_BIND_SERVICE`
if it should not run as root.

6) Without systemd: run `acme-dns` directly. Note it needs to open privileged ports (53), so it
must run with elevated privileges.

### Using Docker

The image builds from the local source (no prebuilt fork image is published upstream).
`make` handles build and push:

```
make docker            # build + push to ollitex/acme-dns-smbind (latest + git-hash tag)
make docker-build      # build only
make docker-push       # push only
make docker TAG=dev    # override the tag (default: latest)
```

`IMAGE` can be overridden for another registry, e.g.
`make docker IMAGE=ghcr.io/ollitex/acme-dns-smbind`. Without Docker or a registry you can also
build locally: `docker build -t acme-dns-smbind .`

The image is tagged `latest` and with the short git commit hash (so you can pin exactly which
source is in a running container).

2) Create directories: `config` for the configuration file, and `data` for the sqlite3 database.

3) Copy the [configuration template](https://raw.githubusercontent.com/davrot/acme-dns-smbind/master/config.cfg)
to `config/config.cfg` and modify it to suit your needs.

4) Run Docker, this example expects `port = "80"` in your `config.cfg`:
```
docker run --rm --name acmedns                 \
 -p 53:53                                      \
 -p 53:53/udp                                  \
 -p 80:80                                      \
 -v /path/to/your/config:/etc/acme-dns:ro      \
 -v /path/to/your/data:/var/lib/acme-dns       \
 -d ollitex/acme-dns-smbind
```

## Testing it out

1) Confirm the delegation exists in the parent zone (query the university's authoritative
   nameserver directly):

   ```
   $ dig @134.102.20.20 acme.uni-bremen.de NS
   $ dig @134.102.20.20 acme.uni-bremen.de A
   ```

2) Confirm that DNS lookups for the acme-dns domain work through the delegation:
`dig acme.uni-bremen.de`.

3) Call the `/update` API endpoint to set a test TXT record. Pass a **smbind username** and
**smbind password** that may modify the zone of the *site domain*, and include the site domain
itself. The site's `_acme-challenge` record must already CNAME to the subdomain's label (see
the [permission model](#permission-model)) — until then the request is rejected with
`cname_not_linked`:
```
$ curl -X POST \
  -H "X-Api-User: your.smbind.user" \
  -H "X-Api-Key: <smbind password>" \
  -d '{"subdomain": "a097455b", "domain": "your-site.uni-bremen.de", "txt": "___43_character_hash_received_from_the_ca___"}' \
  https://acme.uni-bremen.de/update
```

4) Perform a DNS lookup to the subdomain **via the public delegation** (no `@server` — this
   is the path the CA uses):
```
$ dig -t txt a097455b.acme.uni-bremen.de
```

   (A direct lookup at the server itself — `dig -t txt @<server IP> a097455b.acme.uni-bremen.de`
   — only proves the server works, not that the delegation is correct.)

## For other institutions

This fork is tuned for the University of Bremen, but it is institution-agnostic. To run it
elsewhere, change:

- `[smbind] url` — the URL of your smbind instance (any smbind deployment with the zone
  permission model works)
- `[general] domain` / `nsname` / `records` — your own acme-dns zone
- the DNS records (delegation + per-site CNAMEs) accordingly
- the CA: the server is CA-agnostic — it only serves TXT records. Point your ACME client
  (certbot, ...) at your CA and use the client's `-s`/`-acme-dns-domain` flags with your
  acme-dns domain.

The defaults in the client ([`acme-dns-client`](https://github.com/davrot/acme-dns-client))
point at the Bremen deployment; override `-s` if your acme-dns server lives elsewhere.

## Client

The matching client is [acme-dns-client (davrot fork)](https://github.com/davrot/acme-dns-client),
which stores your smbind credentials locally and works as a Certbot auth/reauth hook. Its README
has the step-by-step web-server-side instructions for the University of Bremen (HARICA account,
register, certbot dns-01, renewals).

The [upstream client](https://github.com/acme-dns/acme-dns-client) and other acme-dns
integrations (acme.sh API, pyacmedns, ...) rely on the removed registration/API-key protocol
and **do not work** with this server.

## Upstream

This project is a fork of [joohoi/acme-dns](https://github.com/joohoi/acme-dns); see upstream for
the original design and issue tracker.

## License

acme-dns-smbind is released under the [MIT License](https://www.opensource.org/licenses/MIT).
