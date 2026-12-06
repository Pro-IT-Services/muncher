<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/svg/wordmark.svg">
    <img src="assets/brand/svg/wordmark-light.svg" alt="Muncher" height="56">
  </picture>
</h1>

Your own server for movies, shows, music, books and photos: streams to the web
app, Jellyfin apps and Chromecast, takes requests and keeps the files tidy.
FFmpeg is included, built by the project from the official FFmpeg sources.

[Website](https://pro-it-services.github.io/muncher/) ·
[Privacy policy](https://pro-it-services.github.io/muncher/privacy.html) ·
[Terms of use](https://pro-it-services.github.io/muncher/terms.html) ·
[Credits and licences](https://pro-it-services.github.io/muncher/credits.html)

Muncher contains no media and does not help anyone obtain it: you add your own, and you are
responsible for having the right to use and share it.

## Install

Downloads are on the [releases page](https://github.com/Pro-IT-Services/muncher/releases).
Each installer sets Muncher up as a service that starts with the computer.
Afterwards open http://localhost:8585 (or http://<server>:8585) to set it up.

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

**Docker:** `ghcr.io/pro-it-services/muncher`; see
[packaging/docker/README.md](packaging/docker/README.md) for a compose file.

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
them on under *Server → Apps*) or Chromecast.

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

The authenticator secrets are encrypted with the server's `secret.key`, which backups do
not hold: keep a copy of it with your backups. Restored without it, people sign in with a
recovery code and set two-factor sign-in up again.

## Licence

Copyright © 2026 Pro IT Services. Muncher is free software under the
[GNU Affero General Public License, version 3 or later](LICENSE): you may use, share and
change it, and if you share it or run a changed version for others over a network, you
must offer them its source code under the same licence. It comes with no warranty.

The FFmpeg builds included with Muncher are under the GPL-3.0-or-later; see
[Credits and licences](https://pro-it-services.github.io/muncher/credits.html) for the
rest.
