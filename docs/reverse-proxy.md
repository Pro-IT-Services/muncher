# Muncher behind a reverse proxy

A reverse proxy (Caddy, nginx, Traefik, Nginx Proxy Manager, a Cloudflare tunnel) gives Muncher a
name like `media.example.com` with HTTPS. Muncher must be at the root of its own name (not
`example.com/muncher`).

## Which port

| Muncher listens on | What it serves |
|---|---|
| 8585 (`MUNCHER_LISTEN`) | The web app and Muncher's API |
| 8096, when "Let apps for Jellyfin connect" is on (Server → Apps and casting) | The Jellyfin API for Jellyfin apps, **and** the whole web app |

With Jellyfin apps, point the proxy at **8096**: one name then serves the browser and the apps.
Without them, point it at 8585.

## Tell Muncher which proxy to trust

Muncher believes `X-Forwarded-For`, `X-Forwarded-Proto` and `X-Forwarded-Host` only from the
proxies you name. Anyone else's copies of those headers are ignored, so nobody can fake their
address. Set one of these:

- `MUNCHER_TRUSTED_PROXIES=10.0.0.5` in the environment (`/etc/default/muncher`,
  `/etc/sysconfig/muncher`, or Docker's `environment:`). Separate several entries with commas.
- or in `config.yaml` in the data folder:

  ```yaml
  trusted_proxies: ["10.0.0.5"]
  ```

Each entry is an address (`10.0.0.5`), a network (`172.18.0.0/16`), `loopback` (a proxy on the
same computer) or `private` (every private network address). Name the proxy as exactly as you
can: with `private`, any device on your network could claim to be someone else. A mistake in the
list stops Muncher at start-up, with the reason in the log, instead of trusting the wrong
addresses. The log says `trusting reverse proxies` with the list when it is set.

Without this setting, behind a proxy:

- every visitor looks like the proxy. Sign-in limits then count everyone together: one person
  guessing passwords can block sign-in for all, and five wrong passwords lock an account for
  everyone for a while. Devices and playback history show the proxy's address.
- with HTTPS at the proxy, the web app cannot sign in or change anything ("cross-origin request
  refused"), because Muncher sees plain HTTP while the browser is on `https://`.

Home network and streaming limits: an admin can cap a person's streaming quality at home and away
from home. "Home" means the visitor's address is private or loopback as Muncher sees it. So every
reverse proxy must be listed in `trusted_proxies` and must set or append `X-Forwarded-For`
(nginx: `$proxy_add_x_forwarded_for`). Otherwise the limits go wrong, in the safe direction only
when the proxy is trusted: a trusted proxy that names no visitor makes everyone it forwards count
as away; a proxy that is not listed and sends no forwarding headers makes everyone it forwards
look like the proxy's own address, so as home. A proxy that is not listed but sends the headers
also counts as away. If the proxy sets both `X-Forwarded-For` and `X-Real-IP` and they name
different addresses, the visitor counts as away.

With it, Muncher sees each visitor's address, the name they used and that they came over HTTPS,
and the sign-in cookie is marked Secure.

## Examples

**Caddy** (sends the forwarded headers by itself):

```
media.example.com {
	reverse_proxy 127.0.0.1:8096
}
```

with `MUNCHER_TRUSTED_PROXIES=loopback`.

**nginx:**

```nginx
server {
    listen 443 ssl;
    server_name media.example.com;
    # ssl_certificate …; ssl_certificate_key …;

    client_max_body_size 0;
    location / {
        proxy_pass http://127.0.0.1:8096;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
        # Live updates and video stream: pass them on as they come.
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

with `MUNCHER_TRUSTED_PROXIES=loopback`.

**Docker:** when the proxy is another container, trust its address on the Docker network (for
example `172.18.0.2`, see `docker network inspect`). Trust a whole network (`172.18.0.0/16`)
only if it holds nothing but the proxy and Muncher: every container on it, and the network's
gateway (through which Docker forwards visitors who connect to a published port directly), could
then claim any client address, and so get around the sign-in lockout. Give the proxy a fixed
address (`ipv4_address` in Compose) rather than trusting the network.

## Good to know

- Apps find Muncher on the local network by themselves (UDP 7359); through a proxy, type the
  address (`https://media.example.com`) into the app.
- The first setup through a proxy asks for the setup token from Muncher's log, even from home.
  Set Muncher up at `http://<server>:8585` on your network to skip that. In Docker the setup
  always asks for the token (`docker logs muncher` shows it): Docker's port forwarding makes
  visitors from anywhere look local.
- Turn off response buffering for Muncher (nginx: `proxy_buffering off`), or live updates arrive
  late and video starts slowly.
