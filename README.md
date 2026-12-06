<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/svg/wordmark.svg">
    <img src="assets/brand/svg/wordmark-light.svg" alt="Muncher" height="56">
  </picture>
</h1>

**Your movies, shows, music, books and photos, on your own server.**

Muncher is a media server you run at home: one program that keeps your library, streams it
to the browser, phones and TVs, takes requests from the people you share it with, and keeps
the files tidy. FFmpeg is included, so there is nothing else to install.

[![CI](https://github.com/Pro-IT-Services/muncher/actions/workflows/ci.yml/badge.svg)](https://github.com/Pro-IT-Services/muncher/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/Pro-IT-Services/muncher?label=release)](https://github.com/Pro-IT-Services/muncher/releases/latest)
[![Licence: AGPL-3.0-or-later](https://img.shields.io/badge/licence-AGPL--3.0--or--later-blue)](LICENSE)

[Website](https://pro-it-services.github.io/muncher/) ·
[Download](https://github.com/Pro-IT-Services/muncher/releases/latest) ·
[What's new](CHANGELOG.md) ·
[Privacy policy](https://pro-it-services.github.io/muncher/privacy.html) ·
[Credits and licences](https://pro-it-services.github.io/muncher/credits.html)

<p>
  <img src="assets/store/play/screenshots/tablet-1-home.png" alt="Muncher's Home screen with Continue Watching and Next Up" width="49%">
  <img src="assets/store/play/screenshots/tablet-2-title.png" alt="A film's page with its details and play button" width="49%">
</p>
<sub>Muncher's Android app on a tablet, with Tears of Steel and Elephants Dream (© Blender Foundation, CC BY).</sub>

## What it does

**Watching**
- Movies and shows matched with TMDb: artwork, cast, ratings, collections, seasons and
  episodes. Versions and editions of the same film stay together.
- Home with *Continue Watching*, *Next Up*, your watchlist and recommendations worked out on
  your own server, with the reason for each pick.
- *Skip intro* and *Skip credits*, found from chapters, audio fingerprints and the picture,
  and an up-next countdown that asks *Are you still watching?*.
- Subtitles in your own style on every device, timing you can shift, styled ASS subtitles,
  and audio format badges (Dolby Atmos, DTS:X, TrueHD and more).
- Optional spoiler protection for unwatched episodes, and lists of missing episodes.

**Plays everywhere**
- The web app in 17 languages, Muncher's own apps for Android, Samsung TVs and Apple
  devices, the Jellyfin apps (Findroid, Swiftfin, Infuse, Jellyfin for Android TV) and
  Chromecast.
- What a device cannot play is converted on the fly on NVIDIA, AMD and Intel GPUs, Apple's
  VideoToolbox, ARM boards or the processor, with HDR and Dolby Vision tone mapping.
- Quality levels with Auto, admin limits per person at home and away, and downloads as they
  are or as a smaller copy for the road.
- Watch together in step with other people.

**Music, books and photos**
- Music with details and covers from MusicBrainz, gapless playback, ReplayGain, synced
  lyrics and smart playlists that keep themselves up to date.
- E-books in the browser and on e-readers over OPDS, with KOReader keeping your place.
- Photos by date and place, with place names looked up on your server, not online.

**For the whole household**
- An account for everyone, made by you or from an invite link, with age limits, chosen
  libraries and their own progress.
- Requests: people ask for a film or a season, an admin approves, and everyone hears when
  it arrives.
- Notifications in the app or by e-mail, ntfy, Gotify, Discord or a signed webhook, as each
  person chooses, and announcements from admins.

**A tidy library**
- Scanning with move detection and file watching; NFO files and your own artwork respected.
- Renaming and organising with a preview and undo, fixing matches, picking artwork, a
  duplicate finder, and reports of what is missing or broken. Muncher never deletes your
  media.
- SQLite by default or PostgreSQL, and backups that restore on either.

**Moving in**
- Import watched titles, resume positions, favourites, thumbs and playlists from Plex,
  Jellyfin or Emby, with a preview for each person before anything changes.

**Private and safe**
- No account with us, no telemetry, no update checks. Your library and history stay on your
  server; it works offline once your library is matched.
- Two-factor sign-in for everyone (required for admins), single sign-on with your own
  OpenID Connect provider (Authelia, Authentik, Keycloak), sign-in lockouts, and limits per
  person.

Muncher contains no media and does not help anyone obtain it: you add your own, and you are
responsible for having the right to use and share it.

## Quick start

With Docker:

```yaml
# docker-compose.yml
services:
  muncher:
    image: ghcr.io/pro-it-services/muncher:latest
    restart: unless-stopped
    user: "1000:1000"            # an account that can read your media
    ports:
      - "8585:8585"              # web app
      - "8096:8096"              # Jellyfin apps, when switched on in Server → Apps
    volumes:
      - ./config:/config         # database, settings, artwork cache, logs
      - /path/to/media:/media    # add libraries from /media/... in the setup
```

Run `docker compose up -d`, open http://localhost:8585 (or http://&lt;server&gt;:8585) and
follow the setup. GPU settings and more are in
[packaging/docker/README.md](packaging/docker/README.md).

## Install

Downloads are on the [releases page](https://github.com/Pro-IT-Services/muncher/releases),
with a `SHA256SUMS` file to check them. Each installer sets Muncher up as a service that
starts with the computer. Afterwards open http://localhost:8585 (or http://&lt;server&gt;:8585)
to set it up.

**Windows:** run `muncher-windows-amd64.msi`. Muncher goes to
`C:\Program Files\Muncher`, runs as the "Muncher Media Server" service, and keeps its
data in `C:\ProgramData\Muncher`. A firewall rule lets devices on home and work
networks reach it.

**Debian, Ubuntu:**

    sudo apt install ./muncher-linux-amd64.deb

**Fedora, RHEL:**

    sudo dnf install ./muncher-linux-amd64.rpm

The packages install to `/usr/lib/muncher`, run the `muncher` systemd service
as the `muncher` user and keep data in `/var/lib/muncher`. Optional settings are
in `/etc/default/muncher` (Debian, Ubuntu) or `/etc/sysconfig/muncher` (Fedora, RHEL).
The muncher user needs read access to your media folders.
(arm64: `muncher-linux-arm64.deb` / `.rpm`.)

**Behind a reverse proxy** (Caddy, nginx, Traefik): see
[docs/reverse-proxy.md](docs/reverse-proxy.md), and set `MUNCHER_TRUSTED_PROXIES`.

**macOS, or by hand:** download the plain `muncher-<platform>` binary and run
it; it uses the FFmpeg installed on the system (`brew install ffmpeg`). To start
it with the computer, put it in a folder only root (or, on Windows, administrators)
can change, such as `/usr/local/libexec/muncher` or `C:\Program Files\Muncher`, and run

    sudo /usr/local/libexec/muncher/muncher service install

The service runs as root (macOS) or LocalSystem (Windows), so `service install` refuses
a program, or an `ffmpeg` folder beside it, that other users could replace.

`muncher service uninstall` removes the service again; the data is kept.

## Apps

Muncher's own apps are in [`apps/`](apps/): [Android](apps/android/README.md) (TV, phone and
tablet in one app), [Samsung TVs](apps/tizen) and [Apple TV, iPhone and iPad](apps/apple).
They are not in the app stores yet. Until then, use the web app, the Jellyfin apps (switch
them on under *Server → Apps*, see [docs/jellyfin-apps.md](docs/jellyfin-apps.md)) or
Chromecast.

## Signing in

Administrators turn on **two-factor sign-in** (an authenticator app such as Aegis,
Google Authenticator or 1Password) under *Your account* before they can use the admin
pages; the owner can lift that requirement under *Server → Features*. Anyone else may
turn it on too. Keep the recovery codes shown when you turn it on: each signs in once
without the phone. Jellyfin apps cannot ask for the code, so accounts with two-factor
sign-in connect them with Quick Connect.

A lost phone: an admin turns two-factor sign-in off for that person (the owner for
admins), and for the owner, with the server stopped:

    muncher reset-2fa -user NAME

The authenticator secrets, and the secrets of notification channels and sign-in providers,
are encrypted with the server's `secret.key`, which backups do not hold: keep a copy of it
with your backups. Restored without it, people sign in with a recovery code and set
two-factor sign-in up again.

## Documentation

- [Changes in each release](CHANGELOG.md)
- [Docker](packaging/docker/README.md) and [reverse proxies](docs/reverse-proxy.md)
- [Jellyfin apps](docs/jellyfin-apps.md)
- [Intro and credits detection](docs/segments.md)
- [Developing Muncher](docs/DEVELOPMENT.md) and [making a release](docs/RELEASING.md)
- [Security policy](SECURITY.md): report problems privately

## Licence

Copyright © 2026 Pro IT Services. Muncher is free software under the
[GNU Affero General Public License, version 3 or later](LICENSE): you may use, share and
change it, and if you share it or run a changed version for others over a network, you
must offer them its source code under the same licence. It comes with no warranty.

The FFmpeg builds included with Muncher are under the GPL-3.0-or-later; see
[Credits and licences](https://pro-it-services.github.io/muncher/credits.html) for the
rest.
