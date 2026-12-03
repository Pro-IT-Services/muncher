# Muncher in Docker

The image is `ghcr.io/pro-it-services/muncher` (`latest` and each version, for
amd64 and arm64). It holds Muncher and its FFmpeg build and runs as user 1000.

```yaml
# docker-compose.yml
services:
  muncher:
    image: ghcr.io/pro-it-services/muncher:latest
    container_name: muncher
    restart: unless-stopped
    user: "1000:1000"            # an account that can read your media
    ports:
      - "8585:8585"              # web app
      - "8096:8096"              # Jellyfin apps, when switched on in Server → Apps
    environment:
      - TZ=Europe/Bratislava
    volumes:
      - ./config:/config         # database, settings, artwork cache, logs
      - /path/to/media:/media    # add libraries from /media/... in the setup
    # Intel or AMD GPU (VA-API, Quick Sync):
    # devices:
    #   - /dev/dri:/dev/dri
    # group_add:
    #   - "105"                  # the host's render group id: getent group render
    # NVIDIA GPU (needs the NVIDIA Container Toolkit):
    # deploy:
    #   resources:
    #     reservations:
    #       devices:
    #         - capabilities: [gpu]
```

Then open http://<host>:8585 and follow the setup.

- Converted video is written to `/config/cache/transcode` while it plays; mount a
  tmpfs there (`--tmpfs /config/cache/transcode`) to spare the disk.
- Behind a reverse proxy, name it in `MUNCHER_TRUSTED_PROXIES` (its address on the
  Docker network, for example `172.18.0.2`) so Muncher sees each visitor's address and
  HTTPS; see [docs/reverse-proxy.md](../../docs/reverse-proxy.md).
- PostgreSQL instead of SQLite: choose it in the setup, or set
  `MUNCHER_DB_DRIVER=postgres` and the `MUNCHER_DB_PG_*` variables.
- Managed libraries (renaming, NFO and artwork files) need the media mount to
  be writable by the container's user.
