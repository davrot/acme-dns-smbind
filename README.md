# acme-dns-smbind

A fork of [acme-dns](https://github.com/joohoi/acme-dns) for ZFN uni-bremen that authenticates
**every update against smbind zone permissions**. Instead of issuing API keys, the server logs in
to the configured [smbind](https://smbind.zfn.uni-bremen.de/) instance with the credentials
presented in each request and accepts the update only if that user is allowed to modify the zone
of the updated subdomain. There is no registration endpoint and no credential store: the smbind
user/password *are* the API credentials.

The original project's motivation (a minimal-surface API exclusively for ACME DNS-challenge TXT
records) is kept: https://www.eff.org/deeplinks/2018/02/technical-deep-dive-securing-automation-acme-dns-challenge-validation

## How it works

```
                    DNS lookup by the CA (e.g. HARICA, Let's Encrypt)
                    ┌──────────────────────────────────────────────┐
                    │  TXT _acme-challenge.your-site.example.gr    │
                    │        └─ CNAME ─┐                           │
                    └──────────────────┼───────────────────────────┘
                                       ▼
                    TXT  a097455b.acme-dns.example.gr
                                       │
                                       ▼
   certbot ◄──auth hook── acme-dns-client ──POST /update──► acme-dns-smbind ──login + zone check──► smbind
   (43-char hash)        (X-Api-User/-Key =                (accepts only if the user may
                          smbind user/pass)                 modify the zone of the subdomain)
```

1. Your zone gets one static `_acme-challenge` **CNAME** pointing to a subdomain on the acme-dns domain.
2. Certbot asks the acme-dns server to store the 43-character challenge hash under that subdomain.
3. The server re-validates the presented smbind credentials on every update and declines the
   change if the user may not modify the zone the subdomain maps to.
4. The CA follows the CNAME, reads the TXT, and issues the certificate.

## Features

- Simplified DNS server that serves ACME DNS challenges (TXT)
- **smbind permission check on every update**: the presented smbind user/password must be
  allowed to modify the zone of the updated subdomain; no other credential mechanism exists
- Minimal storage: exactly one 43-character TXT value per subdomain label, nothing else
  can be stored or served dynamically
- Static records (A, AAAA, NS, SOA) for the acme-dns zone from the operator config
- HTTP API with automatic Let's Encrypt TLS (or bring your own certificate)
- SQLite & PostgreSQL as DB backends

## Permission model

There is **no registration endpoint** and the server issues **no credentials**.
The only credential mechanism is smbind:

- The client presents its **smbind username and password** in the `X-Api-User` / `X-Api-Key`
  headers of every `POST /update`.
- The server logs in to the configured smbind instance (`[smbind] url`) with those credentials.
- The update is accepted **only** if smbind reports that the user is allowed to modify a zone
  that contains the updated subdomain (full domain = `<subdomain>.<general.domain>`).

| Result | HTTP status | Body |
|---|---|---|
| Missing `X-Api-User`/`X-Api-Key` | 401 | `{"error": "missing_credentials"}` |
| smbind rejects the credentials | 401 | `{"error": "invalid_smbind_credentials"}` |
| smbind unreachable | 502 | `{"error": "smbind_unavailable"}` |
| user cannot modify the zone | 403 | `{"error": "zone_not_modifiable"}` |

The server keeps **no per-subdomain ownership**: every user that may modify a given zone may
write to any subdomain label. All users of the same zone share that zone's write access,
mirroring smbind's own permission model.

## DNS records to set up

In this documentation:

- `auth.example.org` is the domain of the acme-dns server (the `[general] domain` in the config)
- `198.51.100.1` is the **public** IP address of the system running acme-dns
- `your-site.example.gr` is a site you want to certificate

You need these records, and nothing else:

1. **For the acme-dns domain** (in the parent zone, e.g. the `example.org` zone):
   - `NS` record for `auth.example.org` delegating the zone to the acme-dns server
   - `A` record for `auth.example.org` pointing to `198.51.100.1` (and `AAAA` if using IPv6)

   These are served by acme-dns itself via the static `records` config (see below).
2. **For each site you want to certificate** (in that site's own zone, e.g. via smbind):
   - one CNAME: `_acme-challenge.your-site.example.gr. CNAME <subdomain>.auth.example.org.`

   The `<subdomain>` is a free label you choose (e.g. `a097455b`) that is only used to key the
   TXT record in the acme-dns server.

The acme-dns server **never** stores or serves A/AAAA/MX or any other record type for you —
only the challenge TXT for the subdomains it knows. What is not in the code cannot be misused.

## Usage

1) **Deploy the server** with a config that points at your smbind instance (see
   [configuration](#configuration); `[smbind] url` is mandatory).

2) **Add the DNS records** from [DNS records to set up](#dns-records-to-set-up) above.

3) **On each web server**, register the acme-dns account with your smbind credentials
   (using the [client](#client)):

   ```
   sudo acme-dns-client register -d your-site.example.gr \
       -s https://auth.example.org \
       -acme-dns-domain auth.example.org \
       -smbind-user your.smbind.user -smbind-pass your-smbind-password \
       -subdomain a097455b
   ```

   The client stores the credentials locally, verifies the CNAME, and from then on just pushes
   new challenge hashes to the server.

4) **Run Certbot** with the client as auth/reauth hook:

   ```
   sudo certbot certonly --manual --preferred-challenges dns \
       --manual-auth-hook 'acme-dns-client' \
       --manual-reauth-hook 'acme-dns-client' -d your-site.example.gr
   ```

5) **Crontab and forget** — `certbot renew` re-runs the hooks automatically.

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
    "txt": "___43_character_hash_received_from_the_ca___"
}
```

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
# protocol, "both", "both4", "both6", "udp", "udp4", "udp6" or "tcp", "tcp4", "tcp6"
protocol = "both"
# domain name to serve the requests off of (the acme-dns domain, e.g. auth.example.org)
domain = "auth.example.org"
# zone name server
nsname = "auth.example.org"
# admin email address, where @ is substituted with .
nsadmin = "admin.example.org"
# static records served in addition to the TXT (e.g. the A/NS records of the acme-dns domain)
records = [
    # domain pointing to the public IP of your acme-dns server
    "auth.example.org. A 198.51.100.1",
    # specify that auth.example.org will resolve any *.auth.example.org records
    "auth.example.org. NS auth.example.org.",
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
# credentials must be allowed to modify the zone of the updated subdomain.
url = "https://smbind.example.org/src/main.php"

[api]
# listen ip eg. 127.0.0.1
ip = "0.0.0.0"
# listen port, eg. 443 for default HTTPS
port = "443"
# possible values: "letsencrypt", "letsencryptstaging", "cert", "none"
tls = "letsencryptstaging"
# only used if tls = "cert"
tls_cert_privkey = "/etc/tls/example.org/privkey.pem"
tls_cert_fullchain = "/etc/tls/example.org/fullchain.pem"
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
loglevel = "debug"
# possible values: stdout, TODO file & integrations
logtype = "stdout"
# file path for logfile TODO
# logfile = "./acme-dns.log"
# format, either "json" or "text"
logformat = "text"
```

## HTTPS API

The RESTful API can be exposed over HTTPS in two ways:

1. Using `tls = "letsencrypt"` and letting acme-dns issue its own certificate automatically.
1. Using `tls = "cert"` and providing your own certificate chain and private key via
   `tls_cert_fullchain` / `tls_cert_privkey`.

**Warning**: if you use `tls = "cert"` the certificate *must not expire*. If it does, and the
ACME client used to issue it depends on this API to update TXT records, you are stuck in a
chicken-and-egg situation where the API cert has expired but cannot be renewed through the API.

## Installation

1) Install [Go 1.23 or newer](https://golang.org/doc/install).

2) Build acme-dns-smbind:
```
git clone https://github.com/davrot/acme-dns-smbind
cd acme-dns-smbind
go build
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

1) Build the image from the repository (no prebuilt fork image is published):
```
docker build -t acme-dns-smbind .
```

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
 -d acme-dns-smbind
```

## Testing it out

1) Confirm that DNS lookups for the acme-dns domain work: `dig auth.example.org`.

2) Call the `/update` API endpoint to set a test TXT record. Pass a **smbind username** and
**smbind password** that may modify the zone of the subdomain:
```
$ curl -X POST \
  -H "X-Api-User: jane.doe" \
  -H "X-Api-Key: <smbind password>" \
  -d '{"subdomain": "a097455b", "txt": "___43_character_hash_received_from_the_ca___"}' \
  https://auth.example.org/update
```

3) Perform a DNS lookup to the subdomain to confirm the TXT record is being served:
```
$ dig -t txt @auth.example.org a097455b.auth.example.org
```

## Client

The matching client is [acme-dns-client (davrot fork)](https://github.com/davrot/acme-dns-client),
which stores your smbind credentials locally and works as a Certbot auth/reauth hook.

The [upstream client](https://github.com/acme-dns/acme-dns-client) and other acme-dns
integrations (acme.sh API, pyacmedns, ...) rely on the removed registration/API-key protocol
and **do not work** with this server.

## Upstream

This project is a fork of [joohoi/acme-dns](https://github.com/joohoi/acme-dns); see upstream for
the original design and issue tracker.

## License

acme-dns-smbind is released under the [MIT License](https://www.opensource.org/licenses/MIT).
