# Muncher master plan

Status: draft for approval. Nothing is built yet.
Name: **Muncher** (working folder is still `MovieSrv`). Binary, Docker image and config prefix are `muncher`. Planned domains: `muncher.tv`, with `getmuncher.com` as a second address; both unregistered when checked on 2026-12-01. Trademark search (TMview, USPTO classes 9 and 42) still to do.
Background research: [reports/Plex Jellyfin Emby comparison.md](../reports/Plex%20Jellyfin%20Emby%20comparison.md)

## 1. What we are building

One self-hosted server, one binary, that combines four products:

| Role | Comparable to | Module |
|---|---|---|
| Media server: scan, browse, stream, transcode | Plex, Jellyfin, Emby | `library`, `metadata`, `playback` |
| Media manager: rename, organise, edit metadata, NFO and artwork | tinyMediaManager | `manager` |
| Media requests: discover, request, approve, track | Jellyseerr / Overseerr | `requests` |
| Viewing statistics and notifications | Tautulli | `stats`, `notify` |

Fixed decisions (from you):

- Language: Go.
- Database: SQLite by default, PostgreSQL as an alternative. Both are first-class.
- First startup runs a setup wizard, which includes the database choice.

Non-goals:

- No cloud account, relay service or telemetry. The server works fully offline on a LAN.
- No paid tiers or feature gating.
- No built-in downloader. The requests module hands approved requests to external tools (Radarr, Sonarr, webhook) the way Jellyseerr does.
- No native TV apps in the first phases. TV reach comes from a Jellyfin-compatible API (decision D1).

## 2. Open decisions (defaults assumed below)

| # | Decision | Default assumed in this plan | Why it matters |
|---|---|---|---|
| D1 | Jellyfin-compatible API layer | Yes, as an optional module in Phase 7, pinned to one Jellyfin API version | Only realistic route to TV, console and mobile apps without writing them. Jellyfin's API changes (12.0 removed legacy auth headers), so it is isolated from our own API. |
| D2 | Web UI stack | React + TypeScript + Vite, built to static files and embedded in the binary | Largest ecosystem for video players (hls.js, Shaka) and component libraries. |
| D3 | License | **Decided 2026-12-04: AGPL-3.0-or-later** (LICENSE). Was: undecided. Affects D1: a clean-room compat layer written from the public OpenAPI spec keeps any license possible; copying Jellyfin code forces GPL. | Must be settled before the first public commit. |
| D4 | Requests fulfilment | Radarr, Sonarr and generic webhook adapters; manual "mark as handled" | Defines the scope of `requests`. |
| D5 | TheTVDB provider | Optional, off by default (it needs a paid/licensed API key). TMDb is the default for movies and shows. | Provider terms. |
| D6 | Minimum PostgreSQL version | 15 | Needed for conformance testing matrix. |

## 3. Design principles

These are the rules every module follows. Most come from failures seen in the three existing servers.

1. **Modular monolith.** One process, one binary. Modules talk through Go interfaces and an in-process event bus, never through each other's tables.
2. **Never lose user data.** Watch state, ratings and manual metadata edits survive rescans, re-matches, file moves and database migration between backends.
3. **Never damage media.** The server is read-only on media folders unless the user turns on a write feature. Every write to a media folder is planned, previewed, journaled and undoable.
4. **An unreachable drive is not a deleted library.** Missing files are marked missing, not removed. If a library root is unreachable or empty, the scan aborts and removes nothing.
5. **One writer.** All database writes go through one path with short transactions. No module holds a transaction while doing I/O (network, ffprobe, file hashing).
6. **Both databases are equal.** One conformance test suite runs against SQLite and PostgreSQL on every commit. A feature is not done until it passes on both.
7. **The playback decision is a pure function.** Inputs in, plan out, no I/O. It is tested with a fixture corpus.
8. **FFmpeg is a subprocess.** Never linked. Shipped or located separately, version-checked at startup.
9. **The API is the product.** The web UI uses only the public API. The OpenAPI file is the source of truth; handlers and the TypeScript client are generated from it.
10. **Secure by default.** No default credentials, setup protected by a one-time token, secrets encrypted at rest, tokens stored hashed.

## 4. Architecture

```
            Web UI (embedded)        Jellyfin-compatible apps (D1)       Radarr / Sonarr
                  |                              |                            ^
        +---------v------------------------------v-----------+                |
        |  api/v1 (OpenAPI)        api/jfcompat              |                |
        +----------------------------------------------------+                |
        | auth | users | library | metadata | playback | manager | requests --+
        | stats | notify | search | backup | setup                            |
        +----------------------------------------------------+
        | jobs (queue + scheduler) | events (bus -> WebSocket/SSE)            |
        +----------------------------------------------------+
        | db.Store interface                                 |
        |   sqlite adapter (default)   postgres adapter      |
        +----------------------------------------------------+
        | filesystem: media (read-only by default), data dir, cache, transcode temp |
        | subprocesses: ffmpeg, ffprobe                                             |
```

### 4.1 Technology choices

| Concern | Choice | Notes |
|---|---|---|
| HTTP | Go standard library `net/http` router | Fewer dependencies. Middleware written in-house. |
| API contract | OpenAPI 3.1 file, server stubs via `oapi-codegen`, TS client generated for the UI | Spec is reviewed like code. |
| SQL | `sqlc`, one query set per dialect, both implementing the same `Store` interface | No ORM. |
| Migrations | `goose`, embedded, one directory per dialect, same version numbers | Forward-only in releases; automatic backup before migrating. |
| SQLite driver | `modernc.org/sqlite` (pure Go) | Keeps cross-compilation free of cgo. |
| PostgreSQL driver | `pgx/v5` | |
| Jobs | Table-backed queue in the main database, worker pool in-process | No Redis or external broker. |
| Live updates | WebSocket with SSE fallback | Fed from the event bus. |
| Config | One small bootstrap file plus environment overrides; everything else lives in the database | See section 7. |
| Passwords | argon2id | |
| Logging | `log/slog`, structured, rotating file plus stdout | |
| Images | Pure-Go resize where possible, blurhash placeholders | Avoids cgo. |

Exact versions are chosen at implementation time and pinned in `go.mod` and `package-lock.json`.

Implementation notes (Phase 0):

- Query files in `internal/db/queries` are shared by both dialects (sqlc compiles them twice);
  dialect-only queries go in `queries/sqlite` or `queries/postgres`. Less to keep in step.
- Default port is 8585 (Plex 32400, Jellyfin/Emby 8096, Jellyseerr 5055, Radarr 7878, Sonarr 8989
  and Tautulli 8181 are all avoided).
- OpenAPI (principle 9): `internal/api/openapi.yaml` is the reference and is served at
  `/api/v1/openapi.yaml`. A test fails if a route is missing from it or it documents a route that does
  not exist. Handlers are still hand-written; generating them (and the TypeScript client) is deferred
  until the API is larger.
- Live updates use Server-Sent Events only. WebSocket is not needed until something must flow from
  client to server in real time (SyncPlay-style watch together, Phase 7).
- Backups are zip archives of JSON Lines with a manifest of column types, restorable into either
  database and from older schema versions. `muncher backup` / `muncher restore` on the command line;
  a daily scheduled backup (keeps 7) and "Back up now" in the web interface. Before a migration,
  SQLite gets an exact file copy and PostgreSQL a neutral backup.
- Make replaces Taskfile; golangci-lint is not set up yet (`go vet`, the race detector and
  `govulncheck` run in CI).

Implementation notes (Phase 1):

- Item identity (`items.group_key`): movies by normalised title + year, so two folders of the same
  film become two versions of one item; shows by title (+ year), seasons and episodes by number
  under their show (or air date for date-based shows). Split files (`cd1`, `part2`) are parts of one
  version. Phase 2 matching by TMDb id can regroup on top of this.
- A file is recognised after a move or rename by size + a 192 KiB content fingerprint (start, middle,
  end). The file row is kept, so its item and everyone's watch state survive; if the rename moves it
  to a different item, the watch state is copied over and the emptied item is removed.
- Offline-drive rule: a root that cannot be read, or that has no videos while the catalogue has
  present files there, is skipped entirely. Consequence: deleting every file in a library folder
  looks like an unplugged drive and marks nothing missing (the scan logs a warning). Removing items
  is only ever an explicit admin action ("forget missing files").
- Availability is a stored flag, recomputed after each scan; browsing shows available items only.
- Probing runs after the database walk, two ffprobe processes at a time, outside transactions. The
  full ffprobe JSON is kept per file for Phase 3 playback decisions.
- External `.srt`/`.vtt` subtitles are served as WebVTT, decoding legacy Windows-1250/1252 files.
  Embedded and image subtitles need FFmpeg and wait for Phase 3.
- The file watcher (fsnotify) triggers a scan 30 s after changes settle; a scheduled scan of all
  libraries every 6 hours is the safety net for network shares and WSL `/mnt` drives, where inotify
  does not see outside changes.
- Direct play only: the browser decides. Unsupported formats get a clear message; audio codecs a
  browser cannot decode (AC-3, DTS, TrueHD) get a warning because the video still plays silently.
- No artwork until Phase 2: cards use a colour derived from the title.
- Deleting a library deletes its watch history (warned in the UI). Keeping history across library
  re-creation needs external ids (Phase 2, section 6.4).

Implementation notes (Phase 2):

- Precedence per field: hand edits (locked fields) > NFO > TMDb. Local artwork (`poster.jpg`,
  `<name>-fanart.jpg`, `season01-poster.jpg`, `<episode>-thumb.jpg` …) beats provider artwork; an
  admin's artwork choice survives refreshes. Without a TMDb key only files and NFO are used.
- Matching scores folded-title similarity, year (exact +25, ±1 +12, else −25) and popularity.
  Accepted at 80 with a year; without a year only an exact title with a margin of 8 over the
  runner-up. Anything less stays unmatched rather than guessed ("Halloween" has three films).
  Country hints such as "The Office (US)" filter shows by origin country. The corpus test (22
  real-world movie names plus shows) matches 100 % with no wrong matches; that is the agreed rate.
- A manual match is stored as `match_state = manual` and never changed automatically; "Remove
  match" resets the item to what its file name and NFO say.
- Two items that turn out to be the same TMDb film are merged: the older survives, the newer one's
  versions and everyone's watch state move to it.
- New titles get metadata right after the scan that found them; a show with new episodes is
  refreshed too. Everything is refreshed weekly if older than 30 days, and fully when the key,
  language or country changes.
- Remote artwork is downloaded on first view into `<cache>/images`, only from the TMDb image host,
  only if it is really an image, at most 15 MB. Local artwork is served only from inside the library
  folders (symlinks resolved).
- The TMDb key is checked with TMDb before it is stored, stored encrypted (AES-GCM with
  `<data dir>/secret.key`) and never returned by the API. `MUNCHER_TMDB_KEY` overrides it.
- Built-in keys (2026-12-02): release builds carry Muncher's own TMDb and fanart.tv keys, set from
  the build environment (`MUNCHER_BUILD_TMDB_KEY`, `MUNCHER_BUILD_FANART_KEY`; never in the
  repository), so metadata works with no setup, as in Jellyfin and Emby. For each provider the key in
  use is the first of: the server's environment variable, the admin's own stored key, the built-in
  key. The setup wizard's Metadata step offers "Use Muncher's keys" or "Use my own keys" (checked
  with the providers there) plus language and country; Server, Metadata can switch built-in keys off.
  A built-in key is never stored. OMDb has no built-in key (1,000 requests a day per key).
- Bundled FFmpeg (2026-12-02): release downloads carry Muncher's own build of FFmpeg in an ffmpeg
  folder next to Muncher, with its licence (GPL-3.0-or-later) and a notice saying where the sources
  are. Muncher looks there after MUNCHER_FFMPEG and MUNCHER_FFPROBE and before PATH; the Server page
  says which FFmpeg is in use. The build (packaging/ffmpeg/build) compiles the official FFmpeg
  release and every library it uses (x264, x265 8+10-bit, SVT-AV1, dav1d, Opus, LAME, zimg, libass
  with FreeType/FriBidi/HarfBuzz/fontconfig, Chromaprint, NVENC/NVDEC headers, oneVPL for Quick Sync,
  libva for VA-API, AMF headers, V4L2 for ARM boards, libplacebo with glslang and the Vulkan headers,
  mbedTLS and SRT for network streams, zvbi for teletext, libbluray, and libiconv on Windows) from
  sources pinned by checksum or commit in sources.lock, linked statically: only the system's C
  library is needed (Vulkan's loader is the system's, loaded when used). mbedTLS (Apache-2.0) makes
  the build GPL-3.0-or-later. Linux builds run on Ubuntu 20.04 (glibc 2.31) so
  they work on Debian 11+, Ubuntu 20.04+ and RHEL 9+; Windows is cross-built with MinGW. The FFmpeg
  workflow publishes each build as a release of this repository (ffmpeg-<version>-<n>, not marked
  latest) with the complete sources; packaging/ffmpeg/ffmpeg.lock names the release and pins each
  file's SHA-256 (scripts/package.sh refuses a mismatch). The plain binaries stay in each release for
  systems with their own FFmpeg.
- Installers (2026-12-02): each release also has a Windows MSI (WiX 5, packaging/windows: Program
  Files, the "muncher" service as LocalSystem with data in C:\ProgramData\Muncher and restart on
  failure, firewall rules for ports 8585 and 8096 on private and domain networks, a Start menu
  shortcut), .deb and .rpm packages (nfpm, packaging/linux: /usr/lib/muncher, a systemd unit
  running as the muncher user, who is added to video and render for hardware encoding, data in
  /var/lib/muncher, kept on removal), and a container image ghcr.io/pro-it-services/muncher for
  amd64 and arm64 (packaging/docker, health check `muncher health`). `muncher service
  install|uninstall|start|stop|status` sets up the same service from the plain download (Windows
  service, systemd, launchd). Not done: an apt/dnf repository for updates, macOS .pkg (needs
  signing and notarisation), code signing of the MSI and muncher.exe (Windows SmartScreen warns
  until then).
- Anime and documentary libraries (2026-12-02): two more library kinds, chosen under TV shows when a
  library is added (Shows, Anime, Documentaries). Both are "mixed": a file is an episode when its
  name says so (S01E02, "Title - 05", "Title S2 - 05", a season folder) and a movie otherwise, so
  films sit next to series, even inside a series' folder. Fansub names ("[Group] Title - 01 [1080p]")
  are understood, also in the library root. Anime details come from AniList (GraphQL, no key, under
  30 requests a minute, answers cached a week): English or romaji titles per library, native title,
  description, genres, studios, score, voice cast, poster and banner; a show's seasons follow
  AniList's sequel links. With a TMDb key, TMDb adds backdrops, logos, the age rating and episode
  titles. Documentaries use TMDb for films and series. Fix match searches AniList for anime. Not
  done: remapping absolute episode numbers across seasons (all in season 1 unless a season folder or
  "S2" says otherwise), AniDB, and ASS subtitle rendering in the web player.
- Extras, films in series folders, watch order (2026-12-03): trailers and other extras are no longer
  catalogued as titles: the Plex, Jellyfin and Kodi names ("tvshow-trailer.mp4", "Movie-trailer",
  "Movie.teaser2", "-behindthescenes", "-deleted", "-featurette", "-interview", "-scene", "-short",
  "-other", "trailer.mp4", "theme.mp4") and folders ("Trailers", "Featurettes", "Clips", "Backdrops",
  "theme-music" …). Words that end real titles ("The Big Short", "Show.S01E05.The.Other") count only
  after "-" or "_". Extras catalogued before show as missing after the next scan (Forget them clears
  them). In mixed libraries a film in a series' folder is named by its own file ("Demon Slayer/
  Demon Slayer Mugen Train.mkv"), not by the series' folder. A series' next season steps over a
  film or special between two seasons (Demon Slayer: season 1, the Mugen Train film, then the next
  series). Anime pages show the watch order: every series, film, OVA, ONA and special joined by
  AniList's prequel and sequel relations, in release order, side stories marked, each linked to the
  library when it is there (GET /api/v1/items/{id}/watch-order; one AniList request per step of the
  chain, cached a week). A series' Seasons row follows that order, with the story's films that are in
  the library placed between the seasons. The whole list (titles not in the library included) is
  hidden unless the server's default (Features.watchOrderList, off) or the person's own choice
  (prefs watchOrderList; null follows the server) turns it on. Not done: playing local trailers and extras on the title page, TMDb episode
  groups (DVD, absolute and story-arc orders) for other series, and "next up" across a film between
  seasons.
- Duplicates (2026-12-03): Server → Duplicates lists every title the server has more than once, in
  all libraries: a movie or episode with several files, and a movie or show catalogued twice (two
  libraries, or two folders the scan could not join), joined by the same TMDb, TheTVDB, IMDb or
  AniList id or the same name and year. Each copy shows its paths (a show: its folder, episodes,
  seasons and the episodes only it has), library, size, container, running time, resolution, codec,
  HDR, bitrate, edition, audio and subtitles; what differs is highlighted, and byte-identical copies
  are marked (GET /api/v1/admin/duplicates). A movie's or episode's page shows its copies compared to
  admins (GET /api/v1/admin/items/{id}/copies). After a scan and refresh that brought a new copy,
  admins get a notification. Muncher never deletes a copy, or any media file: the admin tidies up the
  folders themselves.
- Trusted reverse proxies (2026-12-03): `trusted_proxies` in config.yaml or MUNCHER_TRUSTED_PROXIES
  (addresses, networks, "loopback", "private") names the proxies whose X-Forwarded-For, -Proto and
  -Host (and X-Real-IP, X-Forwarded-Ssl) are believed, on the main port and the Jellyfin port. The
  visitor is the rightmost X-Forwarded-For hop that is not a trusted proxy. Sign-in limits, devices
  and playback history then see each visitor; the cross-site check and the Secure cookie flag follow
  the visitor's HTTPS and host name (before, an HTTPS proxy made every web sign-in fail as
  cross-origin). An invalid list stops start-up. Headers from anyone else are ignored; the setup
  wizard still asks proxied callers for the token. docs/reverse-proxy.md has Caddy and nginx examples.
- Languages (2026-12-02): the web app is in 17 languages (English, Slovak, Czech, German, French,
  Spanish, Italian, Portuguese (Brazil), Polish, Dutch, Hungarian, Russian, Ukrainian, Turkish,
  Chinese (simplified), Japanese, Korean). Each user has a language (`users.language`); on their
  first sign-in the app asks for it, and Account can change it. The server's default language is
  the metadata language (Server, Metadata; the wizard sets it and the owner's language). Items keep
  their text in the server's language; titles, overviews and taglines in every other language a
  user has chosen are stored in `item_translations` (TMDb's translations, one request per title;
  seasons and episodes per language; generic names like "Episode 5" are dropped). A new language
  queues a refresh of every library. Shown text falls back: the user's language, then for Slovak
  Czech and for Czech Slovak, then English, then the server's text. Jellyfin clients get the same.
  Anime titles stay the library's choice (English or romaji); only overviews come from TMDb.
  Genres keep their stored name (filters and links use it); their names in other languages come
  from TMDb's genre lists (matched by TMDb's genre id, refreshed after each library refresh) into
  `tag_translations`, and are shown with the same fallback. Genres TMDb does not list (AniList's,
  NFO files', music's) are shown as stored.
- Features and the top bar (2026-12-02): Server, Features switches problem reports and playlists
  off for everyone (setting `features`; their pages, links and API go away, answering 404
  `feature_off`; what they hold is kept). Requests and Discover keep their own switch in the request
  settings. Each person arranges their own top bar in Account (show or hide each place, move it up
  or down; stored in the user's prefs as `nav`); hidden places stay reachable by link.
  The web app's text: English is the source (`t("...")`, `count(n, "song")`, `N_("...")` for
  constants), catalogs are `web/src/locales/<code>.json`, and `node scripts/i18n.mjs check` lists
  missing entries, plural forms and placeholders. The catalogs were machine-written and need a
  native speaker's review.
- Search: SQLite FTS5 and a PostgreSQL GIN index over accent-folded titles; every word matches a word
  start ("bla run" finds Blade Runner, "amelie" finds Amélie). People are searched by name.
- Not done in Phase 2 (moved to Phase 5, the manager): OMDb and fanart.tv providers, and caching
  provider responses in `cache.db`. TMDb answers are rate-limited (20/s) and retried instead.

Implementation notes (Phase 3):

- `playback/decision` is a pure function of the file, the client profile and the request. It
  returns direct play, remux (video copied, audio converted if needed) or transcode, with stable
  reason codes that are kept in play history. Built-in profiles (Chrome, Firefox, Safari, Android
  TV, generic) are YAML files; the web player sends what it has tested with Media Source instead.
  The fixture matrix (`decision/testdata/matrix.golden`, 25 kinds of real-world file against
  every profile) is the exit criterion's "fixture matrix"; a reported playback bug becomes a new
  fixture. Picture subtitles a client cannot draw, or any picture subtitle in a stream, are burned
  in; text subtitles are separate WebVTT tracks. Transcodes are H.264 8-bit, 1080p unless asked
  otherwise, HDR tone mapped to SDR.
- HLS uses fMP4 chunks that each start on a keyframe: the file's own keyframes when video is
  copied (a keyframe index read with ffprobe, cached), keyframes forced every 6 s when
  transcoding. FFmpeg cuts at every keyframe and keeps the source clock, so a chunk made after a
  restart has exactly the timestamps the playlist promises. The playlist lists the whole file
  (VOD), so any player can seek; a request far from what FFmpeg is producing restarts it there.
  Tests check the timestamps of chunks made after seeks, for copy, software and NVENC.
- Sessions: at most N simultaneous transcodes (default 3, remuxes do not count), FFmpeg paused
  (SIGSTOP) when 2 minutes ahead of the viewer, stopped after 60 s without requests, deleted after
  15 minutes. A hardware run that fails before its first chunk is retried in software and the
  reason is shown to admins. Leftover session folders are removed at startup.
- Hardware: NVENC, Quick Sync, VA-API and VideoToolbox command lines (golden tests), plus a test
  encode and test decodes (H.264, HEVC 8/10-bit, AV1) per backend at startup, so the result
  reflects the actual GPU. Tone mapping: zscale on the CPU after GPU scaling for NVENC (stock
  FFmpeg has no CUDA tone mapping), `vpp_qsv` and `tonemap_vaapi` on Intel/AMD. Dolby Vision
  profile 5 is decoded in software. AMF and RKMPP are not implemented yet.
- Trickplay: 320 px thumbnails every 10 s in 10×10 JPEG sheets, keyframes only, made by a daily
  task and after scans. Segments (intro, recap, credits, preview; see docs/segments.md): manual
  times, then chapter names, then Chromaprint fingerprints of each episode's head and tail
  compared with up to 8 neighbours in the season (clustered, so a repeated cold open or one odd
  episode does not win), then the show's other seasons, then credits found in the picture (dark
  keyframes with text; movies too, and a scene after the credits ends them); black frames and
  silence snap the edges. Each segment has a confidence; only sure ones are skipped by
  themselves. Incremental (signature per version, fingerprints cached per file), at low priority
  with every core while nobody watches, paused the moment someone plays (or slowed, by choice).
  Served to Jellyfin apps as MediaSegments and Intro Skipper timestamps.
- Exit criteria: the fixture matrix passes, and software and NVENC transcodes (including HDR tone
  mapping with burned-in subtitles) are verified on real hardware (RTX 3090, through WSL).
  **Quick Sync and VA-API are not verified yet**: the development PC's i5-14600KF has no
  integrated GPU, and VA-API through WSL's D3D12 bridge does not start. They need an Intel (or AMD)
  machine; `MUNCHER_EXPECT_HW=qsv,vaapi make test` there runs the same tests on that hardware.

Implementation notes (Phase 4):

- Roles: owner (one), admin, user ("Adult" in the interface), child. Admins and the owner see
  everything. Only the owner makes or removes admins; nobody changes their own role, and the owner
  can be neither disabled nor deleted. Disabling an account or setting its password signs it out
  on every device; changing your own password signs out your other devices.
- Library access and age limits are enforced in SQL, by one predicate shared by every card query,
  count, search, people search, genre list and item check, so paging and totals stay right.
  Users see all libraries (including ones added later) or a chosen set. The age limit compares
  the title's minimum age (from its content rating; episodes and seasons use their show's) with
  the user's; titles without a rating are shown unless "hide unrated" is set. Ratings from many
  countries are understood ("PG-13", "TV-MA", "FSK 12", "12A", "-16"); `internal/ratings` maps them.
- Every route that serves something from a library names what its {id} is (library, item,
  file, stream, version, image, collection) and answers 404 to someone who may not see it, so
  hidden titles cannot be found by guessing ids either. A conformance test checks the rules on
  both databases.
- Device-code sign-in (RFC 8628 style): a TV asks for a code, shows `BDFG-HJKL`, someone signed in
  approves it at `/link`, and the TV's polling then gets its own token for that person. Codes
  last 10 minutes, are used once, avoid vowels (no words), and are rate-limited per address
  (waiting codes) and per person (wrong guesses). Pending codes are in memory: a restart cancels
  them, which only means starting again on the TV.
- Notifications are stored per person and pushed live. New titles are announced after the
  metadata refresh that follows a scan (so the age rating is known), one notification per person
  per scan, only to people allowed to see the titles. Admins hear about background tasks that
  failed for good and library folders that could not be reached (at most once an hour for the
  same message). Notifications are kept 60 days.
- History is per person (`/me/history`); admin statistics cover plays, hours watched, delivery
  methods, transcode reasons, plays per day, top titles (episodes count towards their show) and
  people. Playback preferences (audio language, subtitles off/forced/always and their language)
  choose the player's default tracks.
- Scheduled backups were done in Phase 0 (daily, seven kept).
- Exit criterion: `internal/app/household_test.go` runs a family end to end against the real
  server: accounts and roles, what each person sees and cannot reach, a TV signing in with a code
  and being signed out, per-person history and statistics, notifications only for visible titles,
  limits changed and lifted, disabling an account, preferences and passwords.
- Fixed after Phase 4 (with Phase 5): an admin could list and sign out the owner's (or another
  admin's) devices, and could set their own password without the current one through the user
  admin API; both are refused now. Changing your display name no longer writes back a stale copy
  of your account.

Implementation notes (Phase 5):

- Libraries are read-only unless an admin makes them `managed` on the library's Manage files
  page (the change is logged as a warning). Plans can be made on read-only libraries; applying,
  undoing and saving subtitles need `managed`.
- Every change is a batch in `operation_batches` with its steps in `file_operations`: mkdir, move,
  write, trash and rmdir. A plan is made first and shown with paths relative to the library;
  applying runs as the `manager.apply` job, one batch per library at a time. Each step is done on
  disk first and then recorded, in the same transaction that moves the catalogue's paths (files,
  external subtitles, local artwork; exact paths and folder prefixes), so items, watch state and
  ids stay put. Every step is safe to repeat: a move whose source is gone and whose target exists
  counts as done, a write whose target already has the content counts as done. Batches left
  running or undoing are resumed at startup. Undo walks the done steps backwards; a written file
  that was changed afterwards is kept, with a note on the step.
- Nothing is deleted. Replaced files go to `<library folder>/.muncher-trash/<batch>/`, which the
  scanner skips; writes are staged in `<data dir>/manager/<batch>/` and put in place with a
  temporary file, fsync and rename. Every path must be inside a library folder (symlinks
  resolved) and never the folder itself.
- Templates per library: `{title}[ ({year})]` folders, `{show} - S{season:02}E{episode:02}[ - {title}]`
  episodes and so on; `[ ]` drops a part whose field is empty. Names are made safe for Windows,
  macOS and Linux (reserved names, `:`, control characters, 200 bytes). Sidecar files (NFO,
  subtitles, `-poster.jpg` …) move with their video. Titles whose new names would clash are left
  alone and listed, so a plan never overwrites anything.
- Export writes Kodi-layout NFO files (read back by our own NFO reader in the tests) and the
  selected artwork: `poster.jpg`/`fanart.jpg` in a movie's own folder (or `<name>-poster.jpg`
  when several share one), `tvshow.nfo`, `seasonXX-poster.jpg`, `<episode>-thumb.jpg`. Existing
  files are kept unless "replace" is chosen, and then go to the trash.
- Reports: unmatched, broken (missing or unreadable files), duplicates, low quality (below a chosen
  height), missing subtitles in a language (embedded or next to the file) and missing episodes
  (aired episodes from TMDb, specials skipped).
- Bulk edit adds or removes genres and sets the age rating for up to 1000 titles; edited fields
  are locked as with single edits, and can be unlocked the same way.
- Subtitles come from OpenSubtitles.com with the admin's own API key and account (stored
  encrypted, never returned). Search uses the file's OpenSubtitles hash plus TMDb ids, exact-file
  matches first. A download is checked (5 MB, HTTPS link, really a subtitle), converted to UTF-8
  and saved as `<video>.<lang>[.forced].srt` through a batch, so it can be undone.
- Exit criterion: `internal/manager/journal_test.go` crashes a real child process twice during a
  rename (once after a step is done on disk but before it is recorded, once after it is
  recorded), resumes, then crashes the undo half-way and resumes that too; the folder tree and the
  catalogue end up exactly as they began. `rename_test.go` renames a scanned messy library, checks
  that a rescan finds nothing new and a second plan is empty, then undoes it byte for byte;
  `internal/app/manager_test.go` runs the same through the API with export, reports, bulk edit
  and subtitles against a stand-in OpenSubtitles. Checked in the browser too.
- Not done in Phase 5: OMDb and fanart.tv providers and caching provider responses in `cache.db`
  were moved here from Phase 2 and are moved again, to Phase 6, where Discover needs ratings,
  logos and cached TMDb lists anyway. Manual match and the artwork picker were done in Phase 2.
- Fixed after Phase 5 (with Phase 6): the manager writes through a randomly named temporary file
  opened exclusively, and checks each step's paths again right before running it, so a folder
  swapped for a symlink while a batch runs is not followed (`TestSymlinkSwappedMidBatch`).

Implementation notes (Phase 6):

- Discover shows TMDb's lists (trending, popular movies and shows, upcoming, top rated) and a
  search of movies and shows, each title marked "in library" (linked when the viewer may see it)
  or with its request's status. Title pages show seasons with how many episodes are here, cast,
  the requests for the title and TMDb's recommendations. Posters come straight from TMDb's image
  server, as match candidates already did.
- Workflow: pending → approved or declined → processing → partial (shows) → available, plus
  failed when a target refuses. Shows are requested per season; seasons already complete in the
  library or in an open request are left out. A request for a title already here, or already
  requested (per quality: 4K is separate), is refused. Requesters may withdraw pending requests.
- Rules: requests can be switched off; users get movie and season quotas per number of days (0
  is unlimited), may be approved at once, and may be allowed 4K; children cannot request unless
  allowed (TMDb lists are not filtered by age). Each person can have their own exceptions
  (`user_request_rules`, null fields follow the defaults). Admins always may, at once, in 4K.
- Targets (`fulfil_targets`, API keys encrypted): Radarr and Sonarr through their v3 API
  (Radarr 3–5, Sonarr 3–4; Sonarr 3's language profiles handled), with quality profile, root
  folder, tags, minimum availability, series type, season folders and search-on-add, chosen from
  lists the server itself provides ("Test and load profiles"). A title already in Radarr or
  Sonarr is monitored and searched instead of added twice; only the requested seasons are
  monitored. A webhook target gets a signed JSON body (`X-Muncher-Signature`, HMAC-SHA256). The
  default target per kind and quality is used unless the admin picks one; without targets,
  approved requests wait for an admin and close by themselves. Each hand-over is recorded in
  `request_fulfilments`. Sending is a job, retried on network trouble, failed (and admins told)
  otherwise.
- Closing the loop needs no polling of our own library: after every scan that adds titles and
  its metadata refresh, open requests are matched by TMDb id to available items (4K requests
  only by a 4K copy; seasons complete when every aired episode is here, by TMDb's guide), and
  requesters are told. A task every 10 minutes does the same as a safety net and asks Radarr and
  Sonarr how downloads are going (queue progress, downloaded, removed). Radarr and Sonarr can
  also call `/api/v1/hooks/arr` (HTTP Basic, a generated password) on import, which scans the
  library the files landed in, or every library of that kind when the path is unknown (Docker).
- Issues: anyone who can see a title can report a problem (picture, sound, subtitles, details,
  other); the reporter and admins talk in comments, either side can mark it solved, and each is
  told of the other's replies. `request_comments` from the sketch was left out: a decline
  reason and the requester's note cover it.
- OMDb (IMDb, Rotten Tomatoes, Metacritic scores in `item_ratings`) and fanart.tv (logos,
  banners, landscapes, extra posters and backgrounds, stored as provider `fanart`) are optional
  keys under Server → Metadata. Provider answers are kept in `cache.db` in the cache folder
  (TMDb lists 3 h, details a day, OMDb 3 days, fanart.tv a week); an admin's refresh skips the
  cache. The file is rebuilt if damaged and pruned every few hours.
- Exit criterion so far: `internal/app/requests_test.go` runs the whole loop through the API
  against stand-ins for TMDb, OMDb, fanart.tv, Radarr and Sonarr (`arrfake`): discover, quota,
  approve, send, download progress, import webhook, scan, available, notifications, seasons,
  declines and issues. `fulfil_test.go` covers the adapters against the stand-ins (Sonarr 3 and
  4). Checked in the browser against the stand-ins. Verifying against real Radarr and Sonarr is
  the remaining step.
- Fixed after Phase 6 (with Phase 7): a stored Radarr or Sonarr key is only ever sent to the
  address it was entered for (testing or saving another address needs the key again), and
  Discover and requests treat titles in libraries a person cannot see as not there for them, so
  their existence is not revealed. Reporting a problem checks visibility in the service too.

Implementation notes (Phase 7, first part: the Jellyfin-compatible API):

- Agreed app list (2026-12-02): Findroid, Swiftfin, Infuse, Jellyfin for Android TV / Fire TV.
  Muncher's web interface stays the web client; the official Jellyfin phone app and the webOS
  and Tizen apps show Jellyfin's own web interface from the server and are not covered.
  Since 2026-12-03 the Jellyfin port also serves Muncher's web interface: /web/ (what those apps
  open) goes to it on the same address, so they connect and show Muncher's interface and player
  inside them (not Jellyfin's). Only the web interface's own paths (/, /api/v1/, /assets/, its
  lower-case page paths and root files) go there; everything else stays with the Jellyfin API.
  Chromecast, offline downloads and watch together follow as the next parts of Phase 7.
- Written from the public description of Jellyfin's HTTP API (D3 stays open: no Jellyfin code),
  answering as Jellyfin 10.10.7 for the calls these apps make. It runs on its own port (8096 by
  default, off until an admin switches it on under Server → Apps for Jellyfin, or
  `MUNCHER_JELLYFIN_LISTEN`), because the apps expect the API at the server's root. Paths are
  case-insensitive and an `/emby` or `/jellyfin` prefix is ignored, as in Jellyfin. Apps on the
  network can find it through Jellyfin's discovery on UDP 7359.
- Sign-in uses Muncher's accounts, devices and tokens: the `Authorization: MediaBrowser …`
  header (also `X-Emby-Authorization`, `X-Emby-Token`, `api_key`) names the app and device, so
  apps appear in the user's devices and can be signed out from there. Quick Connect is Muncher's
  TV sign-in code: approve it under Account → Link a TV or from another app.
- Items are Muncher's items with Jellyfin's ids (the same UUIDs without dashes) and units (ticks
  of 100 ns). Libraries are CollectionFolders. Browsing goes through one new store query
  (`ItemRepo.Query`: library, parent, recursion, kinds, ids, genre, person, favourite, played,
  resumable, years, name prefix, sort, paging) with the same access rules as everywhere,
  conformance-tested on both databases. Search uses the existing full-text search. Artwork
  follows Jellyfin's types (Primary, Backdrop, Logo, Thumb, Banner), borrowing the show's for
  seasons and episodes. Apps load artwork without their sign-in headers, so an image request
  needs either a sign-in that may see the item or the image's tag (a random id apps only get in
  item answers they were allowed to see). Discovery answers only local-network senders, once a
  second each.
- Playback: PlaybackInfo turns the app's device profile into a Muncher profile and asks the same
  decision as the web player. A file it can play is streamed as it is (ranges); otherwise the
  answer has an HLS address, and the conversion starts when the app opens it, through the same
  sessions, hardware encoding and limits as the web player. Playlists carry the token, as apps
  fetch the parts without headers. Text subtitles are served as WebVTT; picture subtitles stay
  in a file played as it is and are drawn into a converted one. Progress reports update watch
  state with the web player's rules (watched at 90 %, no resume under 30 s) and the play history.
- Not answered yet: WebSocket live updates and remote control, SyncPlay, trailers and extras,
  music, live TV, downloads, metadata editing from apps; images are not resized.
- Exit criterion so far: `internal/app/jellyfin_test.go` signs in, finds libraries, browses
  movies and a show, loads artwork, plays a file directly with a subtitle, plays a converted HLS
  stream (real FFmpeg), reports progress to the end, marks watched and favourite, signs in a TV
  with Quick Connect and checks library access, with the calls these apps make. Trying the
  apps themselves on devices is the remaining step: the checklist is `docs/jellyfin-apps.md`.

Implementation notes (Phase 7, second part: downloads, watch together, Chromecast):

- Downloads: people may download a title's file as it is (named after the title), or ask for a
  smaller copy (1080p, 720p, 480p; H.264, stereo AAC, the file's text subtitles, MP4 with
  faststart) that a job makes with FFmpeg, one at a time, kept in `<cache>/downloads` for a set
  number of days (7 by default) and then removed by an hourly task. Copies belong to their
  owner; progress updates live. Admins decide who may (adults by default, children not), whether
  copies may be made, how long they are kept and how many each person may have. Apps made for
  Jellyfin download through `/Items/{id}/Download`, and their policy says whether they may. The
  `downloads` table is not backed up: its files are in the cache and can be made again. Copies
  are encoded in software (hardware encoders are left to playback).
- Watch together: a group per title, kept in memory (groups need no history and end when the
  last member leaves or after 12 hours). The server holds the group's state (playing or paused,
  where, since when, with its own clock time so players can allow for clock differences);
  members send play, pause, seek, loading and ready, and every change reaches all members as a
  `together` event on the existing event stream, so no WebSocket was needed after all. A member
  who is loading holds the group until it is ready; one that stops sending heartbeats for 45
  seconds is dropped. Players move when they drift more than 1.5 seconds. The invite link opens
  the player for anyone who may see the title; it is no way round age limits or library access.
  The web player only, for now; apps made for Jellyfin do not get SyncPlay.
- Chromecast: the web player casts to Google's Default Media Receiver (no developer
  registration needed) with Google's Cast framework, loaded only when an admin switches casting
  on (it changes the content security policy to allow www.gstatic.com) and only works in Chrome
  over https:// or on localhost. Casting starts playback with a built-in Chromecast profile
  (MP4 and WebM as they are, HLS H.264 and AAC otherwise, 1080p, stereo, WebVTT subtitles).
  The Chromecast has no sign-in, so the addresses it loads carry a token signed with a key made
  at start-up, valid for six hours, that opens only that playback's file or stream and
  subtitle, for a user who may still see the title; those addresses allow cross-origin requests.
  An optional address in the settings tells the Chromecast where to find the server. While
  casting, the player shows controls for the Chromecast, saves progress, and carries on locally
  where the cast stopped.
- Tests: downloads with a real conversion (`internal/app/downloads_test.go`), watch-together
  rules (`internal/together`) and its API with live events, and cast tokens, CORS and access
  (`internal/app/cast_test.go`). Casting itself needs a Chromecast and https, so it is to be
  tried on a real one, like the Jellyfin apps.

Implementation notes (Phase 8, first round: music):

- Scope agreed for this round: music only (libraries, artists, albums, songs, playlists, a web
  player) with file tags plus MusicBrainz, and the Jellyfin-compatible API for Finamp and
  Symfonium. Live TV and DVR, photos, books, DLNA and plugins are later rounds.
- Model: music fits the four-layer model. A music library holds artists; an album's parent is
  its artist; a song's parent is its album, and `show_id` points at the artist as it points at
  the show for episodes. A song's `index_number` is its track number and
  `parent_index_number` its disc; the song's own artists (guests, compilations) are in its
  `extra` JSON. Migration 00010 widens the kind checks; SQLite cannot change a CHECK
  constraint, so it rebuilds `libraries` and `items` outside a transaction with foreign keys
  off (SQLite's documented procedure) and recreates the indexes and search triggers; a test
  migrates a database with data through it. Music without a rating counts as "for everyone",
  so an age limit that hides unrated titles does not hide a music library.
- Scanning: music is filed by tags, so a new or changed audio file is probed before it is filed
  (in batches of 64, probes in parallel, filing one at a time). Tags first (Picard's MusicBrainz
  ids too), then folder and file names (`Artist/Album (1997)/CD2/01 - Title.flac`). Albums group
  under the album artist, a compilation under Various Artists. A retagged file moves to its new
  song with its play counts; moved files are recognised as before. "Bonus" and "Extras" folders
  are scanned in music libraries.
- Metadata: albums and artists refresh like movies and shows. Covers come from the album's
  folder (`cover.jpg`, `folder.jpg` …, also above a `CD1` folder), then from inside the files
  (taken out with FFmpeg when first shown and cached), then from the Cover Art Archive; artist
  pictures from their folder and, with a fanart.tv key, from fanart.tv. MusicBrainz (no key; on
  by default, can be switched off in the metadata settings) gives ids, genres and release dates;
  the files' own genres win. Requests to MusicBrainz go out at most one a second with a User-Agent
  naming only the software, and answers are cached for a month. The Cover Art Archive redirects to
  the Internet Archive, so `*.archive.org` is an allowed image host (HTTPS only).
- Playing: the web player is one `<audio>` element with a queue (play next, add to queue,
  shuffle, repeat, volume), lock-screen and media-key controls, and a queue that survives a
  reload (per person). Files the browser plays are streamed as they are; others are converted
  by the server to MP3 (or AAC or Opus) as they play, starting again where you seek, at most 8
  at once. A song counts as played after half of it or four minutes (the scrobbling rule);
  songs keep no resume position.
- Playlists belong to one person, keep their order and may repeat a song; albums, artists and
  other playlists add their songs. They are in backups.
- Jellyfin-compatible API: artists, albums and songs as MusicArtist, MusicAlbum and Audio, with
  album and artist fields, `/Artists`, `/Artists/AlbumArtists`, `/MusicGenres`, artist and album
  filters, `/Audio/{id}/universal` and `/Audio/{id}/stream` (as it is when the app's container
  list allows it, else converted), PlaybackInfo for songs, play counts from
  `/Sessions/Playing/Stopped`, playlists (a Playlists view, `/Playlists` and its items, moving and
  removing entries, deleting), and instant mixes (the same artist, the same genre, then the
  library). Transcoding for apps is progressive HTTP, not HLS.
- Tests: tags and folder names (`internal/music`), the scanner with real tagged files
  (`internal/library/music_test.go`), the migration with data, the music conformance test on both
  databases (availability, album lengths, age limits, playlists), the web API end to end with a
  MusicBrainz and Cover Art Archive stand-in (`internal/app/music_test.go`) and the compatible
  API as Finamp and Symfonium call it (`internal/app/jellyfin_music_test.go`). Finamp and
  Symfonium themselves are to be tried on devices, like the other apps.

Implementation notes (Phase 8, second round: books):

- Scope agreed: audiobooks first, then ebooks and comics with a reader in the web app; books in
  apps that know Jellyfin's Book and AudioBook types.
- Model: a book library holds books and audiobooks. A book has one version per file, so the EPUB
  and the PDF of one book are two versions of it; an audiobook has one version whose files are its
  parts, in name order ("CD1/2.mp3" before "CD1/10.mp3" before "CD2/01.mp3"); an .m4b is a whole
  audiobook by itself. Authors and narrators are people (new credit roles), a series is a
  collection with the book's number in it, subjects are genres, the ISBN an external id.
  Migration 00011 moves the kinds a library or item may have into two small tables
  (`library_kinds`, `item_kinds`), so later kinds are rows rather than another table rebuild,
  allows the new credit roles, and adds `user_item_data.locator` for a reader's place.
- Reading what books say (`internal/books`, pure Go, with size limits on archive entries): EPUB 2
  and 3 package documents (title, authors and narrators by role, description, language, date,
  subjects, ISBN, Calibre and EPUB 3 series, cover, spine, table of contents from the nav document
  or the NCX), ComicInfo.xml and page order in CBZ files, PDF document information, audiobook tags
  (album as the book, album artist or artist as the author, composer or narrator tags, series in
  MVNM/MVIN or series tags). Calibre's metadata.opf and Audiobookshelf's desc.txt and reader.txt
  next to a book are read too, and folder names fill gaps (Calibre's "Author/Title (12)/",
  "Author/Series/03 - Title/"). CBR (RAR) files are listed and can be downloaded, not read in the
  browser. There is no online book provider yet (see below).
- Covers: a picture in the book's own folder, else one named after the file, else the EPUB's
  cover, the comic's first page or the picture inside the audio file, taken out when first shown
  and cached.
- Reading: opening a book gives the reader a signed address (12 hours, one file, for a user who
  may still see it). EPUB pages are served from the archive into a sandboxed frame with no
  scripts and a strict content security policy, with the reader's own stylesheet added (dark,
  light or sepia, text size); the place (chapter and how far down) is kept per person. Comics are
  shown page by page; PDFs in the browser's own viewer. Reaching the last page marks a book
  finished.
- Listening: the audiobook player is its own bar (one bar shows at a time; music and books pause
  each other) with chapters, 30-second skips, speed (0.8× to 2×), a sleep timer (minutes or the
  end of the chapter), lock-screen controls, and the place saved on the server every 15 seconds.
  An audiobook counts as finished in its last two minutes (or last twentieth when it is short).
- Jellyfin-compatible API: a "books" library view, Book and AudioBook items with authors and
  chapters, audiobook PlaybackInfo and streams; an audiobook in several files is joined by
  FFmpeg into one converted stream as long as the book (single-file ones play as they are), so
  apps can seek across parts. Books download as they are.
- Not yet: an online book provider (Open Library or Google Books) for descriptions and covers of
  books without them, reading CBR and MOBI/AZW3, OPDS for e-readers, and syncing reading places
  with apps.
- Tests: the readers in `internal/books`, the book scan with real audio parts and archives,
  conformance on both databases (kind tables, credits, series, the reader's place), the web API
  end to end (`internal/app/books_test.go`: covers, people, series, sandboxed pages, comic pages,
  the PDF, progress, audiobook parts and chapters, access) and the compatible API
  (`TestJellyfinBooks`).

Implementation notes (Phase 8, third round: photos and home videos):

- Scope agreed: photo libraries with JPEG, PNG, WebP, GIF, HEIC/HEIF and camera RAW, plus home
  videos; place names from an offline city list (no request leaves the server).
- Model: every folder of a photo library is a photo album (albums nest); albums hold photos and
  home videos. A photo is known by its path and, when moved, recognised by its content as other
  files are (it keeps its favourite mark; an album left empty goes). Migration 00012 adds the
  kinds as rows (photo library; photoalbum, photo, homevideo items) and `photo_info`: when it was
  taken (local time as the camera kept it), size, orientation, format, camera, lens, exposure,
  GPS position and the place's name. A photo's date is its EXIF time, else its file's; a home
  video's is the recording time it carries (creation_time), else its file's.
- Reading photos (`internal/photos`, pure Go, bounds-checked): EXIF in JPEG, PNG (eXIf), WebP,
  HEIC/HEIF/AVIF (the Exif item through iinf/iloc, sizes from ispe), TIFF-based RAW files (CR2,
  NEF, ARW, DNG, ORF, RW2, PEF, SRW …), Fujifilm RAF (its embedded JPEG) and Canon CR3 (CMT boxes).
- Places (`internal/places`): GeoNames' cities over 15,000 people (about 31,800, districts and
  historical places left out; CC BY 4.0, credited in the footer and on the Places page), built by
  `scripts/gen-places` into a 490 KB file embedded in the binary. The nearest city within 40 km
  names the place; within 150 km only its region and country do.
- Pictures (`photos.Renderer`): thumbnails (fit 480 px) and views (fit 2048 px, never larger
  than the photo) made by FFmpeg when first asked for, at most four at a time, cached by the
  file's content, turned upright by the EXIF orientation. Camera RAW files are developed by
  LibRaw's `dcraw_emu` when it is installed, else shown by the preview the camera embedded
  (every camera stores one); HEIC goes through libheif's `heif-dec` when installed, else FFmpeg
  (7.1 reads HEIF). Originals in browser formats are sent as they are; others as the view.
- Web app: a timeline by month, albums, places by country, videos and favourites; a full-screen
  viewer with arrows and keys, an information panel (camera, exposure, place with an
  OpenStreetMap link, album, file and its download), favourites and a slideshow. Home videos play
  in the normal player (they are videos in every way: versions, conversion, casting).
- Jellyfin-compatible API: a "homevideos" view of PhotoAlbum, Photo and Video items; a photo's
  primary image is a picture of it, its tag taken from the file's content.
- Not yet: faces, a map view (it would need map tiles from an outside server), editing, sharing
  albums by link, Live Photos and motion photos as pairs, and pre-making thumbnails after a scan.
- Tests: the EXIF reader and RAW previews, picture making (orientation, no enlarging, RAW, video,
  HEIC), place lookups, the scan with nested albums and moves, conformance on both databases, and
  the web and compatible APIs end to end (`internal/app/photos_test.go`). HEIC and LibRaw tests
  run where `heif-enc` and `dcraw_emu` are installed (Debian: libheif-examples, libraw-bin).

Implementation notes (personal recommendations, 2026-12-03):

- What it does: each person gets "Recommended for you", "Because you watched …" (up to three,
  from recently and well liked titles) and one "Because you like {genre}" row on Home, and "More
  like this" on movie, show, season and episode pages. Only the server's own movies and shows the
  person may see (libraries, age limit); never titles they watched, started or set aside. Each
  pick says why (watched, person, genre, collection, people with a similar taste, popular, new,
  highly rated). "Not interested" on a card or a title page hides it and counts against titles
  like it; it can be undone. An admin switch (`features.recommendations`) turns it all off.
- No outside service, no training, no new dependency: `internal/recommend` computes everything
  in process. Item vectors: sparse TF-IDF over genres, keywords, studios and networks,
  countries, directors, creators, writers, the top of the cast, collections, decade, original
  language, anime and documentary libraries, and movie or show. Features only one title has are
  dropped and IDF is capped, so a rare keyword cannot outweigh the rest.
- Implicit signals only (nobody rates titles): a finished movie counts, a re-watch more, a
  favourite most; a movie stopped in its first 15 % and left for three days counts against, as
  does a show left after an episode or two for a month; shows gain by episodes watched, seeing it
  through, binges (three episodes in a day) and re-watches. Everything fades with a 120-day half
  life down to a floor, so old favourites still count.
- Ranking: retrieve with the taste profile through an inverted index, then re-score the best 300
  with closeness to any single liked title (so a second taste is not drowned), user-based
  collaborative filtering (people whose engagement looks alike; it weighs more the more there is
  to go on), a distaste penalty, and a prior of popularity on the server, community rating and
  freshness that dominates for new and light viewers and fades as they watch. Maximal marginal
  relevance then mixes the rows; a title appears in one Home row only. "More like this" adds
  co-watching (people who liked one liked the other).
- Small servers: tried on the dev library (19 titles imported within days, three people), the
  first version put everything "new" and "popular" above the anime a person had just watched.
  So "new" counts only for titles added after the bulk of the catalogue arrived (the median
  added time), "popular" needs about two viewers (popularity is scaled to at least eight),
  neighbours and co-watching count by how many people agree rather than relative to the
  strongest, and titles with little metadata get shorter vectors (a title tagged only "anime"
  is not a perfect match). A reason is only given when it is true; otherwise the pick says it
  is there for variety ("explore": "Something different").
- Fixed on the way: cards by id (`ListCardsByIDs`, used by the recommendation rows, Jellyfin
  and music) counted a show's direct children, its seasons, so show cards said "0 episodes";
  they now count the show's episodes, as the library grid does.
- Speed: the catalogue index is built in the background at start, rebuilt 5 seconds after library
  or metadata changes stop (or after 5 minutes of changes) and every 6 hours; everyone's watching
  is re-read every 5 minutes; a person's rows are cached until their watching or feedback changes.
  On 30,000 titles: index 0.1 s, Home rows 15 ms, More like this 2 ms (`TestScale`).
- Storage: migration 00016 adds `user_item_feedback` (backed up); bulk reads in
  `RecommendRepo` (catalogue, watching, feedback) for both databases.
- API: `GET /api/v1/recommendations`, `GET /api/v1/items/{id}/similar`,
  `POST /api/v1/items/{id}/not-interested`, and `userData.notInterested` on item pages, for the
  web app and the TV apps alike. The Jellyfin-compatible API answers `/Items/{id}/Similar` (and
  `/Movies/…`, `/Shows/…`) from the same engine.
- Not yet: music, books and photos; explicit thumbs up or down; a "Watch it again" row; showing
  recommendations to Jellyfin apps' Home (they have no such row to fill).
- Tests: a synthetic library (anime, action, romance, science fiction, documentaries, family
  animation and a film series) shows an anime fan gets anime, a new person gets the popular and
  newest titles, abandoned and dismissed titles steer away, the next part of a series follows,
  people with the same taste share, visibility holds and the engagement rules order as they
  should; conformance on both databases; the engine on SQLite; the API end to end
  (`internal/app/recommend_test.go`).

### 4.2 Dependency policy

- Before every build: `govulncheck ./...` and `npm audit`. CI fails on known vulnerabilities.
- New packages and versions: at least 7 days old unless fixing a known vulnerability; check for typosquatting, maintainer changes and install scripts first.
- Lockfiles committed; CI installs with `npm ci` and Go checksum verification on.
- Each new dependency needs a one-line justification in the PR. Prefer the standard library.

## 5. Repository layout

```
Muncher/
  cmd/muncher/              main: serve | migrate | backup | restore | doctor | user reset-password
  internal/
    app/                     wiring and lifecycle; setup mode vs normal mode
    config/                  bootstrap config file, env overrides, path resolution
    setup/                   first-run wizard backend
    domain/                  pure types (Item, Version, File, Stream, User ...); no I/O
    db/
      store.go               dialect-neutral Store interfaces + InTx
      migrations/sqlite/     goose migrations
      migrations/postgres/
      queries/sqlite/        sqlc input
      queries/postgres/
      sqlite/                adapter: writer pool (1 conn) + reader pool, WAL
      postgres/              adapter
      storetest/             conformance suite, run against both adapters
    auth/                    login, tokens, device-code sign-in, API keys, rate limiting
    users/                   accounts, roles, library access, parental limits
    library/                 libraries, scanner, file watcher, filename parser, matcher
    probe/                   ffprobe wrapper -> streams
    metadata/                orchestrator, merge rules, locked fields
      providers/             tmdb, tvdb, omdb, fanart, musicbrainz, opensubtitles
      nfo/                   Kodi-format NFO read and write
      images/                download, resize, blurhash, cache
    playback/
      decision/              pure function: source + device profile + limits -> play plan
      session/               sessions, progress reports, resume
      hls/                   playlists and segments
      transcode/             ffmpeg command builder, hardware detection, process supervisor
      subtitles/             extract, convert to WebVTT, burn-in
      trickplay/             seek preview tiles
      markers/               intro and credits detection
    manager/                 rename, organise, bulk edit, NFO/artwork export, duplicates, missing items
    requests/                discover, request workflow, quotas, issues
      fulfil/                radarr, sonarr, webhook adapters
    stats/                   play history and dashboards
    notify/                  email, webhook, Discord, ntfy ...
    search/                  FTS5 or tsvector behind one interface
    jobs/                    queue, scheduler, workers
    events/                  in-process bus, WebSocket/SSE fan-out
    backup/                  backup, restore, sqlite <-> postgres transfer
    secrets/                 encryption of stored API keys
    api/
      openapi/muncher.yaml
      v1/                    native API handlers
      jfcompat/              Jellyfin-compatible surface (D1)
      middleware/
    webui/                   go:embed of the built frontend
    livetv/ music/ photos/ books/ syncplay/ downloads/ dlna/     later phases
  web/                       frontend source
  profiles/                  device profiles (YAML), embedded
  testdata/                  filename corpus, ffprobe fixtures, NFO samples, tiny media clips
  deploy/                    Dockerfile, compose files, systemd unit, Windows service
  docs/                      this plan, ADRs, API notes
  sqlc.yaml  Makefile
```

Rule: only `internal/db/sqlite` and `internal/db/postgres` contain SQL. A lint check enforces it.

## 6. Data model

### 6.1 Conventions that keep both databases in step

| Concept | SQLite | PostgreSQL |
|---|---|---|
| Primary keys | `TEXT` holding UUIDv7 | `uuid` (UUIDv7 generated in Go) |
| Timestamps | `INTEGER`, Unix milliseconds UTC | `bigint`, Unix milliseconds UTC |
| Durations, positions | `INTEGER` milliseconds | `bigint` milliseconds |
| Booleans | `INTEGER` 0/1 | `boolean` |
| Loose data | `TEXT` holding JSON | `jsonb` |
| Enumerations | `TEXT` + `CHECK` | `text` + `CHECK` |
| Case-insensitive lookup | extra `*_norm` column, lowercased and Unicode-folded in Go | same |
| Full-text search | FTS5 virtual table | `tsvector` + `pg_trgm` |

IDs and normalisation happen in Go, so both backends hold byte-identical data and a backup from one restores into the other.

SQLite specifics: WAL mode, `busy_timeout`, foreign keys on, one write connection with `BEGIN IMMEDIATE`, a separate read pool. Rebuildable data (provider response cache, image cache index) lives in a second file, `cache.db`, so it can be deleted safely and does not bloat backups.

### 6.2 The four-layer media model

```
item (a movie, an episode, a track)
  └─ media_version (theatrical cut, 4K remux, 1080p)
       └─ media_file (one row per file on disk; several if multi-part)
            └─ media_stream (each video, audio and subtitle track)
```

### 6.3 Schema sketch

Portable notation. `id` is always a UUIDv7 primary key; `*_at` are Unix milliseconds; `json` means TEXT/jsonb.

```sql
-- ── System ─────────────────────────────────────────────────────────────
settings          (key PK, value json, updated_at)
jobs              (id, kind, payload json, state, priority, run_at, attempts, max_attempts,
                   last_error, locked_by, locked_at, progress, created_at, finished_at)
scheduled_tasks   (key PK, schedule, enabled, last_run_at, last_status, next_run_at)
activity_log      (id, at, user_id?, severity, kind, message, data json)

-- ── Users and auth ─────────────────────────────────────────────────────
users             (id, username, username_norm UNIQUE, display_name, password_hash,
                   role [owner|admin|user|child], is_disabled, max_content_rating,
                   prefs json, created_at, last_login_at)
user_library_access (user_id, library_id, PK(user_id, library_id))
devices           (id, user_id, name, client, client_version, platform, last_seen_at, last_ip)
auth_tokens       (id, user_id, device_id?, kind [session|api_key|device_code],
                   token_hash UNIQUE, scopes json, created_at, last_used_at, expires_at, revoked_at)

-- ── Libraries and items ────────────────────────────────────────────────
libraries         (id, name, kind [movie|show|music|photo|book|homevideo],
                   settings json, write_mode [readonly|managed], created_at)
library_paths     (id, library_id, path, UNIQUE(library_id, path))
items             (id, library_id, kind [movie|show|season|episode|artist|album|track|
                                         photo|book|video|extra|collection],
                   parent_id?, root_id?,            -- season->show, episode->season; root = show/artist
                   title, sort_title, original_title, title_norm,
                   index_number, parent_index_number, -- episode no., season no.
                   year, premiere_date, end_date, runtime_ms,
                   overview, tagline, content_rating, community_rating, critic_rating, status,
                   extra json,                       -- kind-specific fields
                   locked_fields json,               -- fields the user edited; providers skip them
                   match_state [unmatched|matched|manual], 
                   added_at, updated_at, metadata_refreshed_at, deleted_at?)
item_external_ids (item_id, provider [tmdb|tvdb|imdb|musicbrainz|...], external_id,
                   PK(item_id, provider), INDEX(provider, external_id))

media_versions    (id, item_id, edition, is_default, container, duration_ms, bitrate,
                   width, height, video_codec, hdr_format, created_at)
media_files       (id, version_id, part_index, path UNIQUE, size, mtime, 
                   content_hash,                     -- fast partial hash, detects moves and renames
                   probe json, probed_at, missing_since?)
media_streams     (id, file_id, stream_index, kind [video|audio|subtitle|attachment],
                   codec, profile, level, language, title, is_default, is_forced,
                   is_external, external_path,
                   width, height, frame_rate, pix_fmt, bit_depth,
                   color_transfer, color_primaries, hdr_format, dv_profile,
                   channels, channel_layout, sample_rate, bitrate)
chapters          (id, version_id, idx, start_ms, title, image_id?)
markers           (id, version_id, kind [intro|credits|recap|preview|commercial],
                   start_ms, end_ms, source [detected|manual|chapter], confidence, detail)
segment_analysis  (version_id, signature, partners, result, analysed_at)
trickplay         (version_id, width, interval_ms, tile_cols, tile_rows, tile_count, path,
                   PK(version_id, width))

people            (id, name, name_norm, sort_name, external_ids json, image_id?)
item_people       (item_id, person_id, role [actor|director|writer|producer|composer|guest],
                   character, sort_order, PK(item_id, person_id, role, sort_order))
tags              (id, kind [genre|tag|studio|network|country|mood|style], name, name_norm,
                   UNIQUE(kind, name_norm))
item_tags         (item_id, tag_id, PK(item_id, tag_id))
images            (id, owner_kind [item|person|user|library], owner_id,
                   kind [poster|backdrop|logo|thumb|banner|clearart|disc|profile],
                   path, source_url, provider, language, width, height, blurhash,
                   is_selected, sort_order)
item_translations (item_id, language, title, overview, tagline, PK(item_id, language))
tag_translations  (tag_id, language, name, PK(tag_id, language))
collection_items  (collection_id, item_id, sort_order, PK(collection_id, item_id))
playlists         (id, user_id, name, is_public, created_at, updated_at)
playlist_items    (id, playlist_id, item_id, sort_order)          -- one row per entry

-- ── Per-user state ─────────────────────────────────────────────────────
user_item_data    (user_id, item_id, played, play_count, position_ms, last_played_at,
                   is_favorite, rating, audio_language, subtitle_language, updated_at,
                   PK(user_id, item_id))
play_history      (id, user_id, item_id, version_id, device_id, started_at, stopped_at,
                   watched_ms, end_position_ms, method [direct|remux|transcode],
                   transcode_reasons json, client, ip)

-- ── Manager (tinyMediaManager-like) ────────────────────────────────────
operation_batches (id, kind [rename|organise|nfo_export|artwork_export|bulk_edit|cleanup],
                   created_by, state [planned|running|done|failed|undone],
                   summary json, created_at, finished_at)
file_operations   (id, batch_id, seq, op [move|write|delete_to_trash], src, dst,
                   state [planned|done|failed|undone], error, done_at)

-- ── Requests (Jellyseerr-like) ─────────────────────────────────────────
requests          (id, requested_by, media_type [movie|show], provider, external_id,
                   title, year, poster_url, is_4k,
                   status [pending|approved|declined|processing|partial|available|failed],
                   decided_by?, decided_at?, decline_reason, target_id?, target_options json,
                   item_id?,                         -- linked once the library has it
                   created_at, updated_at)
request_seasons   (request_id, season_number, status, PK(request_id, season_number))
request_comments  (id, request_id, user_id, body, created_at)
fulfil_targets    (id, kind [radarr|sonarr|webhook|manual], name, base_url, secret_enc,
                   is_4k, is_default, options json)
request_fulfilments (id, request_id, target_id, external_ref, state, last_checked_at, last_error)
issues            (id, item_id, reported_by, kind [video|audio|subtitle|metadata|other],
                   body, status [open|resolved], created_at, resolved_at)
issue_comments    (id, issue_id, user_id, body, created_at)

-- ── Notifications ──────────────────────────────────────────────────────
notify_channels   (id, kind [email|webhook|discord|ntfy|...], name, config_enc, enabled)
notify_rules      (id, channel_id, event, filter json)
user_notify_prefs (user_id, event, channel_kind, enabled, PK(user_id, event, channel_kind))

-- ── Later phases (outline only) ────────────────────────────────────────
-- Live TV: tuners, guide_sources, channels, programs, recordings, recording_rules
-- Downloads: download_jobs, download_files
```

### 6.4 How watch state survives everything

- Items are never hard-deleted by a scan. A vanished file sets `missing_since`; an item with no files gets `deleted_at` after a grace period and is hidden.
- When a file reappears (same `content_hash`, or a new file matching the same external ID), the existing item is revived, so `user_item_data` still points at it.
- Backups export watch state keyed by external IDs as well as by item ID, so it can be restored into a rebuilt library.

## 7. First-run wizard and bootstrap

The database choice has to be made before a database exists, so there are two layers of configuration:

- **Bootstrap file** (`config.yaml` in the data directory): listen address, database driver and connection details, data/cache/transcode paths. Nothing else.
- **Everything else** lives in the `settings` table and is edited in the UI.

Startup logic:

1. No bootstrap file and no environment configuration: start in **setup mode**. Only the wizard and its API are served. A one-time setup token is printed to the console and log, and the wizard requires it. This stops a stranger from claiming a freshly exposed server.
2. Bootstrap present: connect, run pending migrations (automatic backup first), start normally.
3. Bootstrap present but no owner account: resume the wizard at the account step.

Wizard steps:

| # | Step | Details |
|---|---|---|
| 1 | Welcome | Language, setup token. |
| 2 | Database | SQLite (default, shows file location) or PostgreSQL (host, port, database, user, password, TLS mode). "Test connection" checks reachability, version (D6), permissions, and that the database is empty or already ours. |
| 3 | Owner account | Username and password with strength check. |
| 4 | Storage and FFmpeg | Data, cache and transcode-temp folders with free-space check. Locates FFmpeg/ffprobe, checks version, runs a short test encode per hardware backend and reports which ones work. |
| 5 | Libraries | Add folders, pick type, read-only or managed. Optional; can be skipped. |
| 6 | Metadata | Preferred language and country, provider keys where needed. |
| 7 | Remote access | Public URL, trusted reverse-proxy addresses. Explains that TLS is expected at the proxy. |
| 8 | Optional modules | Turn on requests and connect Radarr/Sonarr; turn on notifications. |
| 9 | Finish | Writes the bootstrap file atomically, runs migrations, creates the owner, switches to normal mode without a manual restart. |

Headless installs (Docker, automation): every wizard answer can be supplied through `MUNCHER_*` environment variables or a pre-written bootstrap file; the wizard then skips those steps.

Switching backend later: `muncher backup` produces a dialect-neutral archive; `muncher restore --into postgres` loads it. This is why section 6.1 keeps the data identical in both.

## 8. Subsystem designs

### 8.1 Scanner and matcher

- Triggers: scheduled scan, file-system watcher (with polling fallback for network shares), manual scan, webhook from Radarr/Sonarr.
- Pipeline per file: walk → stat (skip if path, size and mtime unchanged) → partial hash → ffprobe (as a job) → parse filename → group into item/version/part → match to provider → fetch metadata and images (jobs).
- All I/O happens outside transactions; results are written in small batches through the single writer.
- Filename parser is table-driven and tested against a corpus of real-world names (movies, multi-episode files, absolute numbering, date-based shows, editions, multi-part, extras folders).
- Safety checks from principle 4 run before any removal.

### 8.2 Metadata

- Each provider implements `Search`, `Fetch`, `Images`. The orchestrator merges results by a per-library priority order.
- User edits set `locked_fields`; refreshes never overwrite them.
- Local NFO files and local artwork are read as a provider with top priority. Writing them is a manager feature and needs a managed library.
- Provider responses are cached in `cache.db` and rate-limited per provider.

### 8.3 Playback

- `decision.Decide(source, profile, constraints) -> Plan` where the plan is direct play, remux, or transcode with exact video/audio/subtitle handling and the list of reasons.
- Device profiles are YAML files describing container, codec, level, HDR and subtitle support. Clients can also send capabilities.
- Delivery: direct play uses HTTP range requests; everything else uses HLS with fMP4 segments, started on demand and seekable by restarting FFmpeg at the requested segment.
- Transcode supervisor: limits concurrent transcodes, throttles when the client buffer is ahead, kills idle sessions, cleans temp files, falls back from hardware to software on failure.
- Hardware backends targeted: Quick Sync, VA-API, NVENC, AMF, VideoToolbox, RKMPP. HDR to SDR tone mapping where the backend supports it.
- Several graphics devices (2026-12-02): every GPU is found by itself (Linux: render nodes in /sys
  with their PCI names, NVIDIA cards through nvidia-smi or /proc; Windows: each display adapter
  through FFmpeg's D3D11 device; macOS: VideoToolbox) and tested at startup for each way to use it
  (NVENC; Quick Sync and VA-API; VA-API on AMD; AMF on Windows AMD): H.264/HEVC/AV1 encoding,
  H.264/HEVC/HEVC 10-bit/AV1 decoding, HDR to SDR on the device, and a 1080p conversion speed test.
  Devices are tried in the admin's order (Server, Playback), else automatically: cards before
  built-in graphics, faster first. Each stream goes to the first device that decodes and encodes
  its source and has room (per-device stream limit), then to devices that only encode (the
  processor decodes), the processor last; a device that fails to start hands the stream to the
  next. CUDA numbers follow PCI order (CUDA_DEVICE_ORDER=PCI_BUS_ID) so they match discovery.
- GPU tone mapping and Dolby Vision (2026-12-03): each GPU is matched to its Vulkan device (PCI
  device id from FFmpeg's Vulkan listing). Where a device does not tone map natively (NVIDIA, AMD,
  Intel on VA-API without tonemap_vaapi), detection runs the real stream command with libplacebo on
  its Vulkan; if that works, HDR becomes SDR on the GPU: NVENC decodes and scales in CUDA, then
  libplacebo, then NVENC from system memory; AMF the same after D3D11 decoding; VA-API maps the frames
  to Vulkan and back without leaving the device. libplacebo applies Dolby Vision's own colour data,
  so profile 5 no longer comes out purple and green. HDR streams prefer devices that tone map
  themselves. Without Vulkan, tone mapping stays on the processor (zscale).
- ARM boards (2026-12-03): Linux V4L2 memory-to-memory codecs (Raspberry Pi and the like) are a
  device of their own (backend v4l2m2m): decoding and H.264 encoding in system memory.
- Blu-ray (2026-12-03): a copied disc (a folder holding BDMV/index.bdmv) or an .iso image is one
  title, read by FFmpeg through the bluray protocol (its main feature) and always converted (never
  played directly or remuxed). The scanner records the folder itself (size and date of its streams;
  its largest stream identifies it when moved); its artwork and NFO are looked for inside it; the
  file manager leaves disc folders as they are. FFmpeg can also read HTTPS and SRT streams and
  teletext subtitles, for Live TV later.
- Styled subtitles (2026-12-03): ASS and SSA tracks are drawn in the browser by libass (jassub,
  WebAssembly) with the fonts the video file carries (Matroska attachments, extracted once and
  cached), so anime signs, positions, animation and karaoke look as made; plain WebVTT stays the
  fallback and goes to Chromecasts. Fonts are never looked up online. jassub's GPL
  requestVideoFrameCallback polyfill is left out of the bundle (every supported browser has the API);
  the page allows WebAssembly ('wasm-unsafe-eval'), not script eval.
- Resume and seek timing (2026-12-03): when video is converted but audio copied, a stream started
  mid-file no longer carries the copied audio from the keyframe before the start (-copypriorss:a 0).
  That audio, up to a keyframe interval early, made players align the whole stream that much off:
  silence at the start and subtitles early by as much.
- Disabled buttons say why (2026-12-03): dialogs list what is still missing above their buttons
  (Needs); single-field forms use the browser's own required-field message.
- Subtitles: text formats converted to WebVTT; image formats (PGS, VobSub) burned in unless the client renders them.
- Analysis jobs: trickplay tiles, chapter images, intro and credits detection (audio fingerprints across a season and show, credits in the picture, docs/segments.md), loudness.

### 8.4 Manager (tinyMediaManager-like)

- Rename and organise with templates per library (for example `{title} ({year})/{title} ({year}) - {edition}.{ext}`).
- Every operation is a batch: **plan → preview diff → apply → undo**. `file_operations` is the journal; applying is resumable after a crash.
- Deletes go to a trash folder inside the library, never straight to permanent deletion.
- Bulk metadata edit, manual match and re-match, artwork picker, NFO and artwork export in Kodi layout.
- Reports: duplicates, missing episodes, missing subtitles, low-quality versions, unmatched files, broken files.
- Subtitle search and download (OpenSubtitles).
- Only available on libraries set to `managed`.

### 8.5 Requests (Jellyseerr-like)

- Discover pages from TMDb (trending, popular, upcoming, search), annotated with "already in library" and "already requested".
- Workflow: request → pending → approved or declined → processing → available. Shows are requested per season.
- Rules: per-user quotas, auto-approve by role, separate 4K permission.
- Fulfilment adapters: Radarr and Sonarr (quality profile, root folder, tags), generic webhook, manual.
- Availability closes the loop internally: when the scanner adds an item whose external ID matches a request, the request becomes available and the requester is notified. No polling of our own library over HTTP, which is the advantage of being one program.
- Issue reporting on items (bad audio, wrong subtitles) with comments.

### 8.6 Auth and security

- Local accounts only at first. OIDC single sign-on is a later addition.
- One opaque token per device, stored as a hash, revocable from the device list.
- Device-code sign-in for TVs: the TV shows a short code, the user approves it from a signed-in phone or browser.
- Roles: owner, admin, user, child. Per-library access and a maximum content rating per user.
- Login rate limiting and lockout; audit entries in `activity_log`.
- Stored third-party secrets are encrypted with a key file in the data directory, kept out of backups unless requested.
- Path handling: every file access is resolved against known library roots; no user-supplied path reaches the file system or FFmpeg unchecked. FFmpeg arguments are built as an argument list, never a shell string.
- Reverse-proxy aware: forwarded headers trusted only from configured proxy addresses.

### 8.7 Jobs, events, backup

- Jobs: priorities, retries with backoff, per-kind concurrency limits (for example two ffprobe, one trickplay), progress reporting, crash recovery by lock timeout.
- Events: every state change publishes an event; the UI subscribes over WebSocket, so libraries and request lists update live.
- Backup: scheduled and before every migration. Contains the dialect-neutral data export, settings and optionally images. Restore is tested in CI.

## 9. Testing and quality gates

| Layer | What | Gate |
|---|---|---|
| Store conformance | Same suite against SQLite and PostgreSQL | Every commit |
| Migrations | Apply from empty, and from each released version with seeded data, on both backends | Every commit |
| Backup round trip | SQLite → archive → PostgreSQL → archive → SQLite, compare | Every commit |
| Filename parser | Corpus of real names with expected results | Every commit |
| Playback decision | Fixture matrix of sources × device profiles with expected plans | Every commit |
| FFmpeg commands | Golden-file tests of generated arguments; real encodes of tiny clips | Golden: every commit. Real: nightly |
| Scanner | Temp directory scenarios: add, move, rename, delete, unreachable root | Every commit |
| API | Contract tests against the OpenAPI file | Every commit |
| End to end | Browser tests: wizard, add library, play, request, rename with undo | Before release |
| Security | `govulncheck`, `npm audit`, `gosec`, lint | Every commit |
| Platforms | Build for Windows, Linux (amd64, arm64), macOS; Docker image | Every commit |

## 10. Phases

Each phase ends with something usable and has exit criteria. A phase does not start until the previous one meets them.

| Phase | Scope | Exit criteria |
|---|---|---|
| 0. Foundations | Repo, CI, config, logging, `Store` with both adapters and conformance suite, migrations, jobs, events, auth, setup mode and wizard, empty web UI shell | Fresh start reaches a signed-in empty dashboard on SQLite and on PostgreSQL; backup round trip passes. **Status 2026-12-01: done.** Both criteria met and covered by automated tests (setup-to-dashboard on both backends; SQLite → PostgreSQL → SQLite backup round trip with identical data). Open: license (D3) |
| 1. Library core | Libraries, scanner, watcher, filename parser, ffprobe, four-layer model, browse UI, direct play in the browser, resume | A movie and a TV library scan correctly; moves and unreachable drives lose nothing; direct play and resume work. **Status 2026-12-01: done.** All three criteria covered by automated tests and checked in the browser (see notes below) |
| 2. Metadata | TMDb, OMDb, fanart, local NFO and artwork reading, people, genres, collections, images, search | Corpus libraries match at an agreed rate; manual match and locked fields work; search works on both backends. **Status 2026-12-01: done** for TMDb, NFO and local artwork; all three criteria covered by automated tests on both backends and checked in the browser against a stand-in TMDb. OMDb and fanart.tv moved to Phase 5, then to Phase 6 (see notes) |
| 3. Playback engine | Decision function, device profiles, HLS transcoding, hardware acceleration, subtitles, trickplay, markers | Fixture matrix passes; software and at least Quick Sync, NVENC and VA-API transcodes verified on real hardware. **Status 2026-12-01: built; fixture matrix, software and NVENC verified. Quick Sync and VA-API still need verification on Intel/AMD hardware** (see notes) |
| 4. Household | Roles, library access, parental limits, device management, device-code sign-in, play history and stats, notifications, scheduled backups | Multi-user household scenario passes end to end. **Status 2026-12-02: done.** The scenario test passes on SQLite and PostgreSQL, the access rules have their own conformance test, and the pages were checked in the browser |
| 5. Manager | Rename and organise with preview and undo, bulk edit, NFO and artwork export, reports, subtitle download | Rename of a test library applies, survives a crash mid-way, and undoes cleanly. **Status 2026-12-02: done.** Covered by a real crash-and-resume test, a scanned-library rename and undo, and an API test on both databases; checked in the browser. OMDb, fanart.tv and provider caching moved on to Phase 6 (see notes) |
| 6. Requests | Discover, workflow, quotas, Radarr/Sonarr/webhook adapters, automatic availability, issues; OMDb and fanart.tv providers, provider response caching (from Phase 5) | Request to available loop verified against real Radarr and Sonarr instances. **Status 2026-12-02: built**; the loop passes end to end against stand-ins and in the browser; the run against real Radarr and Sonarr is still to do (see notes) |
| 7. Client reach | Jellyfin-compatible API (D1), Chromecast, offline downloads, watch together | Agreed list of third-party apps can sign in, browse and play. **Status 2026-12-02: Jellyfin-compatible API built** for Findroid, Swiftfin, Infuse and Jellyfin for Android TV (agreed list); scripted end to end in tests, to be tried on devices with `docs/jellyfin-apps.md`. Downloads, watch together and Chromecast casting built and tested on the server; Chromecast and the apps still to be tried on devices |
| 8. More media | Music (round 1), books (round 2), photos (round 3); then Live TV and DVR, photos, books, DLNA, plugin/extension mechanism | Music: a tagged music library scans into artists, albums and songs; covers and MusicBrainz details are added; the web player plays FLAC, MP3, AAC and converted files with a queue; playlists work; Finamp and Symfonium can browse, play and keep playlists. **Status 2026-12-02: music built**; covered by tests on both databases and checked in the browser; Finamp and Symfonium still to be tried on devices. **Books built 2026-12-02**: EPUB, PDF and comics with a reader, audiobooks with chapters, speed and a sleep timer, books in apps; tests on both databases. **Photos and home videos built 2026-12-02**: timeline, albums, places named offline, HEIC and RAW, a viewer; tests on both databases. **Anime and documentary libraries built 2026-12-02**: mixed movie and show libraries, anime from AniList. Next rounds: Live TV and DVR, DLNA and plugins |

## 11. Risks

| Risk | Mitigation |
|---|---|
| Two SQL dialects drift apart | Conformance suite, shared conventions (6.1), backup round-trip test, SQL confined to two packages |
| SQLite write contention on large libraries | Single writer, short transactions, I/O outside transactions, rebuildable data in `cache.db`; PostgreSQL offered for large installs |
| Scope is four products in one | Phases with exit criteria; each module optional at runtime; later-phase media types deferred |
| Playback edge cases across devices | Pure decision function, fixture corpus that grows with every bug report, transcode reasons recorded in `play_history` |
| Data loss from manager features | Read-only by default, preview, journal, trash, undo, crash-resume tests |
| Jellyfin API keeps changing | Compat layer isolated, pinned to one version, tested against specific client releases |
| Provider terms and limits (TMDb attribution, TVDB licensing, rate limits) | Provider interface, caching, per-provider rate limiting, keys supplied by the user where required |
| FFmpeg build differences per platform | Version and capability check at startup, test encodes in the wizard, documented recommended builds |
| Hardware transcoding cannot be tested in CI | Golden argument tests in CI, real-hardware checklist per release |
| Security exposure when users publish the server | Setup token, hashed tokens, rate limiting, strict path handling, proxy-aware headers, security review before first release |

## 12. Next step

Approve or change the defaults in section 2, then start Phase 0.
