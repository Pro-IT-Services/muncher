# Changes

What changed in each release. The release workflow publishes a version's section as its
release notes and stops if the tag has no section here, so add one before tagging.

## Unreleased

- Muncher is now free software under the **GNU AGPL v3 or later**. The licence is in every
  download and installer, and the About page links to the source code.
- New website with installation, privacy policy, terms of use and credits:
  https://pro-it-services.github.io/muncher/
- Security policy, and private vulnerability reporting on GitHub.

## v0.4.0 (2026-12-03)

### Two-factor sign-in

- Two-factor sign-in with an authenticator app (TOTP) for every account, set up under
  *Your account* with a QR code, plus ten one-time recovery codes.
- **Administrators must turn it on before the admin pages open.** The owner can lift that
  under *Server → Features* (on by default).
- Admins can reset it for users, the owner for admins, and `muncher reset-2fa -user NAME`
  for the owner (with the server stopped).
- Turning it off, replacing it and new recovery codes use the sign-in lockout. The Jellyfin
  API's admin endpoints follow the same rule; Jellyfin apps connect with Quick Connect.
- Keep a copy of `secret.key` with your backups: it encrypts the authenticator secrets.

### Recommendations

- *Recommended for you* on Home, with the reason for each pick, then *Because you
  watched …* and *Because you like …* rows. *More like this* and *Not interested* on title
  pages. Worked out on your server only; can be turned off under *Server → Features*.

### Skip intro and credits

- Intros and credits are found from chapter names, audio fingerprints across a season,
  and credits in the picture (movies too), then shown as *Skip intro*, *Skip credits* and
  *Next episode*, or skipped automatically if you choose. Jellyfin apps get them too.
- The analysis runs in the background at low priority and pauses during playback; admins
  can run it now and correct segments by hand.

### Also new

- Duplicate finder, anime watch order list, and reverse proxy support
  (`MUNCHER_TRUSTED_PROXIES`, see `docs/reverse-proxy.md`).

### Security

- Library files are opened only inside their library folder, also when a link is swapped
  in later; sidecar files and subtitles have size limits.
- Sign-in: bounded hashing and lockouts, and tokens only if the password did not change
  meanwhile. Device codes from revoked sessions no longer sign in.
- Viewers see only what they may: live events, search, library counts and
  recommendations respect library access and age limits; country ratings are read per
  country.
- Limits per user for streams, conversions, music, Watch Together groups and requests.
- Setup in a container needs the setup token except from the container itself.
- `service install` refuses a program others could replace; the Windows data folder is
  limited to SYSTEM and Administrators.
- Scans skip file names that are not UTF-8 instead of stopping.

**Upgrading:** admins are asked to set up two-factor sign-in on their next visit to the
admin pages.

## v0.3.3 (2026-12-03)

- **Subtitle timing:** Z earlier, X later (0.1 s, with Shift 1 s), V hides them; also in
  the player menu, remembered per file and track.
- **Subtitle look:** size, height, background, colour, font and outline. The server sets
  the default under *Server → Playback*; everyone can choose their own under *Account*.
- Plain subtitles are drawn by Muncher, 8 % above the bottom and above the controls.
- **The official Jellyfin phone app** (and the webOS and Tizen apps) now open Muncher's
  own interface when connected to the Jellyfin port.
- The player menu fits small and landscape screens.

## v0.3.2 (2026-12-03)

- Fixed: after resuming or seeking in Matroska or AVI files with copied video, the
  picture ran about 10 seconds behind the sound and subtitles.

## v0.3.1 (2026-12-03)

- **HDR and Dolby Vision to SDR on more GPUs:** NVIDIA, AMD and Intel cards that cannot
  tone map themselves now use libplacebo on Vulkan.
- **ARM boards:** video conversion with V4L2.
- **Styled subtitles:** ASS and SSA subtitles are drawn in the browser with the fonts in
  the video file.
- **Blu-ray:** a copied Blu-ray folder or an `.iso` is one title.
- Fixed: resuming converted video could start with seconds of silence and early
  subtitles.
- Disabled buttons say what is missing; confirmations use Muncher's own dialog.
- FFmpeg build 2 (`ffmpeg-9.1-2`): adds libplacebo, V4L2, libbluray, SRT and teletext.
  It is now GPL-3.0-or-later.

## v0.3.0 (2026-12-02)

- **Every graphics device is used for converting video:** Muncher finds NVIDIA, AMD and
  Intel GPUs and Apple's VideoToolbox, tests what each can do, and spreads streams over
  them with a fallback to the next device and finally the processor. Order, limits and
  on/off under *Server → Playback*.
- AMD AMF and Quick Sync on Windows, and AV1 decoding on the GPU.
- **FFmpeg built by the project** from the official sources (`ffmpeg-9.1-1`), with x264,
  x265, SVT-AV1, dav1d, libass and the GPU libraries. It runs on Debian 11+, Ubuntu 20.04+
  and RHEL 9+.
- The Muncher logo and icons, in the web app, the Windows installer and the Linux menus.

## v0.2.2 (2026-12-02)

- Fixed: a finished background task could still be cancelled.

(v0.2.1 was tagged but not published.)

## v0.2.0 (2026-12-02)

- **Languages:** the web app in 17 languages; each person picks theirs, and titles,
  descriptions and genres come from TMDb in every language in use.
- **Installers:** a Windows MSI with a service and firewall rules, `.deb` and `.rpm`
  packages with a systemd service, and a container image on ghcr.io, all with FFmpeg.
  `muncher service` installs the service from the plain program; `muncher health` checks a
  running server.
- First setup from this computer or the local network needs no setup token.
- Switching languages back and forth no longer refreshes every library each time.

## v0.1.1 (2026-12-02)

- The downloads include FFmpeg and FFprobe in an `ffmpeg` folder next to Muncher, with
  their licence and where the sources are. Muncher uses `MUNCHER_FFMPEG` and
  `MUNCHER_FFPROBE` if set, then the bundled copy, then the system's.

## v0.1.0 (2026-12-02)

The first release.

- One program for your media library, with SQLite (default) or PostgreSQL, set up in the
  browser on first start.
- Movies and shows: scanning with move detection, file watching, matching with TMDb,
  descriptions, cast, collections, artwork and search. NFO files and your own artwork are
  respected; hand edits are kept.
- Playback in the browser with resume, up next and subtitles.
- Accounts with secure passwords, background tasks, live updates, and backups that
  restore on either database.
- The TMDb key never appears in logs or error messages.
