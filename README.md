<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/svg/wordmark.svg">
    <img src="assets/brand/svg/wordmark-light.svg" alt="Muncher" height="56">
  </picture>
</h1>

Your own server for movies, shows, music, books and photos: streams to the web
app, Jellyfin apps and Chromecast, takes requests and keeps the files tidy.
FFmpeg is included, built by the project from the official FFmpeg sources.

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

**macOS, or by hand:** download the plain `muncher-<platform>` binary and run
it; it uses the FFmpeg installed on the system (`brew install ffmpeg`). To start
it with the computer:

    sudo ./muncher service install

`muncher service uninstall` removes the service again; the data is kept.
