# Changes

What changed in each release. The release workflow publishes a version's section as its
release notes and stops if the tag has no section here, so add one before tagging.

## Unreleased

- The Android app is on Google Play: https://play.google.com/store/apps/details?id=tv.muncher.app
- **Samsung TV app 0.1.2:** the privacy policy can be read on the TV, and the sign-in screen
  says what is sent to your server. An internet address typed without `https://` is tried with
  HTTPS first, with a warning when the server only answers without it. Fixed: a button's name
  covered the line under it on a film's page; Back closed the whole app from the sign-out
  question and from the later sign-in steps; a film is now stopped, with its place saved,
  when switching to another app or a TV channel.
- **Samsung TV app 0.1.3:** the first sign-in screen asks clearly for the server's address,
  with a web address as its example instead of only an IP address, and when the server can't be
  reached it says what to check for a server at home and for one on the internet.
- Privacy policy: names the random device ID the apps use and the network address the server
  keeps for signed-in devices, and has an e-mail address.

## v0.5.2 (2026-12-07)

- New colours: an indigo accent on neutral dark greys replaces amber on warm black, in the
  web app, the website, the logo and icons, and the TV apps. Errors stay red.
- Fixed: *Copy invite link* in Watch Together, and the other copy buttons, did nothing when
  the server was opened at a plain-HTTP address such as `http://192.168.1.5:8585`.
- The README explains setting up PostgreSQL, also in Docker, and moving to it from SQLite.

## v0.5.1 (2026-12-06)

### Project

- Muncher is now free software under the **GNU AGPL v3 or later**. The licence is in every
  download and installer, and the About page links to the source code.
- New website with installation, privacy policy, terms of use and credits:
  https://pro-it-services.github.io/muncher/
- Security policy, and private vulnerability reporting on GitHub.

### Apps

- **Muncher's own apps**, talking to Muncher directly, in `apps/`:
  - **Android:** one app for Android TV, Google TV, Fire TV, phones and tablets, with the
    remote layout on a TV and touch layouts on phones and tablets.
  - **Samsung TVs** (Tizen), tried in a desktop browser so far.
  - **Apple TV, iPhone and iPad** (SwiftUI), tried in the simulators so far.
- They sign in with a code shown on the screen or with a password (and the two-factor code),
  and have Home with Next Up and the watchlist, libraries, search, title and person pages,
  thumbs, spoiler protection, and the server's quality levels with Auto. The player has
  subtitles in your own style, skip intro and credits, the up-next countdown with *Are you
  still watching?*, your skip lengths, admin announcements, and pictures while scrubbing.
- Not in the app stores yet; build them from source (each app's README).
- The server answers what the apps need: header details for many titles in one call, lists
  in reverse order, search within one library, and scrubbing pictures for Apple's players.
- Apps running from another origin may use the API with a sign-in token: the packaged Samsung
  TV app (`file://`) and any origins listed in the new `MUNCHER_APP_ORIGINS` setting. Ordinary
  websites get no access, and browser sessions with cookies keep the same-origin rule.
- The link page warns before approving a code that arrived in a link, since it could come
  from someone else's device, and removes the code from the address bar.

### Home and watching

- *Next Up* joins *Continue Watching* on Home, and any title can be hidden from the row
  (its progress is kept; playing it again brings it back).
- A watchlist, including Discover titles that are not in the library yet; you are told when
  one arrives.
- Thumbs up and down on titles; they steer recommendations and show in Jellyfin apps.
- Options to hide spoilers (unwatched episodes show only their number and a blurred still)
  and to list a show's missing episodes.

### Player and quality

- *Are you still watching?* after a chosen number of episodes in a row, and your own skip
  lengths and starting quality, at home and away, under *Your account*.
- Admins can cap streaming quality per person, separately at home and away; the server
  enforces it for every player. Downloads that are allowed are not affected.
- Audio format badges (Dolby Atmos, DTS:X, DTS-HD MA, DTS, TrueHD, E-AC-3) on title pages,
  in the player and in the API.

### Accounts and sign-in

- Invite links: send a link that lets someone make their own account, with the role,
  libraries, age limit and rights you chose. Links expire, have a number of uses and can be
  withdrawn; the code sits after `#`, so it stays out of server logs. Old finished links are
  removed after 90 days.
- An invite, or an admin, can require two-factor sign-in before an account can be used.
  Per-person download rights. Both are set in the admin user editor under *Rights*.
- Sign in with an OpenID Connect provider (Authelia, Authentik, Keycloak and others): PKCE,
  group-to-role and library mapping, linking from *Your account*. New *public address*
  setting under *Admin → Sign-in*.
- Accounts made by single sign-on have no password: they confirm at their provider before
  changing sign-in settings. A new password or a password reset removes single sign-on links.

### Notifications

- Notification channels: e-mail, ntfy, Gotify, Discord and a signed webhook, set up by
  admins under *Admin → Channels*; each person chooses which events reach them and where.
- Announcements: admins write to everyone, chosen people or people watching now, with a
  banner over the player.
- New requests, reported issues and duplicates go only to admins' own e-mail or ntfy, never
  to shared channels. E-mail addresses are confirmed with a code before anything is sent.
- Outgoing connections refuse private and cloud metadata addresses unless the admin allows
  the local network for that channel, need https otherwise, and spread a flood of messages
  over later hours.

### Music

- ReplayGain (track, album or automatic, with clipping protection and a level for untagged
  songs) and gapless playback in the web player. The settings are kept with your account, so
  every browser plays the same way.
- Lyrics from `.lrc` and `.txt` files and tags, with the current line highlighted and click
  to seek; Jellyfin apps get lyrics and loudness too.
- Thumbs up and down on songs. They do not change film and show recommendations.
- Smart playlists: rules over genre, artist, album, year, added, played, play count,
  favourite, thumbs and length, with sort and limit, always up to date. Made in the web app, shown
  read-only in Jellyfin apps.

### Books

- E-readers: browse and download your books from reading apps over OPDS, with app passwords
  made under *Your account*.
- KOReader sync: point KOReader's progress sync at Muncher and keep your place between
  KOReader and the web reader.
- App passwords need your account password (and two-factor code) to create; changing or
  resetting the account password revokes them all. Admins can list and revoke them.

### Moving from Plex, Jellyfin or Emby

- Import watched titles, play counts, resume positions, favourites, thumbs and song playlists
  into existing accounts, under *Server → Import* (owner only).
- Jellyfin and Emby are read over their API with an admin API key, which is never stored.
  Plex is read from a copy of its database file.
- A preview shows what was found and matched for each person before anything changes.
- Titles match by TMDB, IMDb, TVDB or MusicBrainz id, then by file path (with folder
  rewrites), then by title and year or by show and episode number when only one title fits.
- Your progress in Muncher is never lowered, favourites are only added, thumbs only filled in,
  and titles a person may not see are skipped. Running it again is safe: playlists made earlier
  are added to, not duplicated.

### Upgrading

- Database migrations 00019 to 00027 run at start (with the usual automatic backup first).
- Single sign-on client secrets and channel secrets are encrypted with `secret.key`: keep a
  copy of it with your backups.

(v0.5.0 was tagged but not published.)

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
