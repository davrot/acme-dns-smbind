# Deployment (docker compose)

Three services on one docker network (`acme-network`, `172.30.0.0/24`):

| Service | Container | Network IP | Role | Published |
|---|---|---|---|---|
| **nginx** | `nginx` | `172.30.0.2` | Edge: serves the http-01 challenge webroot on :80; terminates TLS on :443 and reverse-proxies the API to acmedns (once the cert exists) | 80, 443 |
| **acmedns** | `acmedns` | `172.30.0.3` | The acme-dns-smbind server — source of truth for the challenge TXT. **Internal-only** (no published ports) | — |
| **bind** | `bind` | `172.30.0.4` | Hardened authoritative-only front: `recursion no`, rate-limited; forwards the delegated acme zone to acmedns | 53 |

Compose files: root `compose.yaml` wires them via `extends:` from `nginx/compose.yaml`,
`acmedns/compose.yaml`, `bind/compose.yaml`. Each pins a static IP on `acme-network`.

## Request flow

- **DNS** (the CA and any resolver): query the delegated `acme.<zone>` → **bind** (.4:53)
  → forwarded to **acmedns** (.3:53) over the docker network. BIND is a pass-through face;
  acmedns holds the actual TXT values.
- **API** (the `acme-dns-client` on each web server): `https://<acme-domain>/update`
  → **nginx** (.2:443) → reverse-proxy to **acmedns** (.3:8080). *(The :443 server block
  and proxy pass are added once the HARICA cert for the acme domain exists — see bootstrap.)*
- **http-01 bootstrap**: nginx serves `/.well-known/acme-challenge/` from the host's
  `/var/www/acme` on :80; that is how the API's own certificate is obtained.

## Network

```bash
docker network create --subnet 172.30.0.0/24 \
  -o com.docker.network.bridge.name=br-acme acme-network
```

All three compose files declare `acme-network` as `external: true`, so it must exist first
(the repo's `0_create_network.sh` does this).

## The port-53 binding decision (`bind/compose.yaml`)

BIND must publish port 53, and how it binds depends on what **unbound** (the host's local
recursive resolver) is doing. **Pick one and keep repo + server consistent:**

| | **`0.0.0.0:53`** (repo default — chosen here) | Option B: `<public-ip>:53` |
|---|---|---|
| Binds | every host interface | the host's public IP only |
| unbound on `127.0.0.1:53` | **conflicts** — unbound must be stopped/moved | **no conflict** — different addresses, both work |
| Keeps local DNSSEC resolver | no | yes |
| Use when | you don't need unbound | you want to keep unbound |

**Decision for this deployment: `0.0.0.0:53`.** The host's local unbound resolver is
disabled (and `/etc/resolv.conf` points straight at the university NS), so nothing holds
`127.0.0.1:53` to conflict with BIND, and the public IP may be NAT'd (not directly
bindable). BIND therefore publishes on all interfaces. External reachability of the zone
is still governed by ufw allowing :53 and the parent-zone delegation pointing at this host
(bootstrap steps below) — not by the 0.0.0.0-vs-public-IP choice itself.

## Bootstrap order

1. `0_create_network.sh` — create `acme-network`.
2. `docker compose up -d` — nginx + acmedns + bind.
3. Verify the BIND → acme-dns chain (before any delegation exists):
   `docker exec bind dig @127.0.0.1 acme.<zone> SOA +short` and from the host
   `dig @<public-ip> acme.<zone> SOA +short`. A **REFUSED** here means the forward zone or
   the acme-dns side is not answering — resolve before going further.
4. Obtain the API's HARICA certificate via http-01 (nginx webroot on :80), then add the
   `:443` server block + `proxy_pass` to acmedns in `nginx/nginx.conf`.
5. DNS operator adds the parent-zone delegation for `acme.<zone>` (NS + glue, **no DS**)
   pointing at this host — see the main README's "DNS records to set up".
6. Create the smbind zone and grant modify rights; per-site `_acme-challenge` CNAMEs are
   created by the central DNS team (see the client README).
7. Web servers run `acme-dns-client register` and use certbot dns-01.

## Firewall (ufw)

External **:53** must reach the **bind** container, and :80/:443 the **nginx** container.
Match the existing style (the nginx rules already present), e.g.:

```
ufw route allow to 172.30.0.4 53/udp comment 'acme-dns BIND front'
ufw route allow to 172.30.0.4 53/tcp comment 'acme-dns BIND front'
ufw route allow to 172.30.0.2 80/tcp  comment 'nginx http-01 + redirect'
ufw route allow to 172.30.0.2 443/tcp comment 'nginx api tls'
```

> Do **not** publish acmedns's ports — it is reached only over `acme-network` (BIND forwards
> to `172.30.0.3`, nginx proxies to `172.30.0.3:8080`).
