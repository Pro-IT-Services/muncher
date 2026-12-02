# Developing Muncher

## Environment

Development happens in a dedicated WSL distro called `muncher` (Debian 13), separate from the
other `Debian` distro. The repository stays on the Windows side and is reached from WSL at
`/mnt/c/Users/Marko/Documents/deve/MovieSrv`.

| Tool | Version | Installed from |
|---|---|---|
| Go | 1.27.4 | go.dev tarball, SHA-256 checked, in `/usr/local/go` |
| Node.js | 26.13.1 LTS | nodejs.org tarball, SHA-256 checked, in `/usr/local/node` |
| sqlc | 1.31.1 | `go install` |
| govulncheck | 1.10.0 | `go install` |
| PostgreSQL | 17 | Debian package, runs under systemd |
| FFmpeg | 7.1 | Debian package (NVENC/NVDEC work; see below) |

Open a shell in it:

```powershell
wsl -d muncher --cd /mnt/c/Users/Marko/Documents/deve/MovieSrv
```

The Linux user is `marko` with no password set. Run `sudo passwd marko` from a root shell
(`wsl -d muncher -u root`) if you want `sudo`.

### GPU

The RTX 3090 is visible through WSL's GPU passthrough. Verified on 2026-12-01:

- `h264_nvenc` and `hevc_nvenc` encode.
- CUDA decode → `scale_cuda` → NVENC works end to end.
- `av1_nvenc` fails: the 3090 (Ampere) decodes AV1 but has no AV1 encoder. Hardware
  detection must report this per GPU, not per FFmpeg build.
- OpenCL tone mapping is not available in WSL (no OpenCL ICD). NVENC transcodes scale on the
  GPU and tone map on the CPU with zscale.
- The CPU (i5-14600KF) has no integrated GPU, so Quick Sync cannot be tested on this PC, and
  VA-API through WSL's D3D12 driver does not initialise. Both are covered by command-line
  tests only until they run on an Intel or AMD machine.

Hardware tests run whenever the hardware is there and skip otherwise. To make a missing backend
a failure (on a machine that should have it):

```
MUNCHER_EXPECT_HW=nvenc make test          # here
MUNCHER_EXPECT_HW=qsv,vaapi make test      # on an Intel machine
```

## Everyday commands

| Command | What it does |
|---|---|
| `make check` | Everything CI runs: generated code up to date, vet, tests on SQLite **and** PostgreSQL, `govulncheck`, `npm audit` |
| `make build` | Build the web interface and `bin/muncher` |
| `make run` | Build, then run with data in `./.data` |
| `make dev-api` + `make dev-web` | API server plus the Vite dev server with hot reload on port 5173 |
| `make generate` | Regenerate Go code after editing SQL in `internal/db/queries` or migrations |
| `make cross` | Linux amd64/arm64, Windows, macOS binaries |

Golden files: after a deliberate change to playback decisions or FFmpeg arguments, regenerate and
review the diff:

```
go test ./internal/playback/decision -run Matrix -update
go test ./internal/playback/transcode -run ArgsGolden -update
```

PostgreSQL tests use `MUNCHER_TEST_PG_DSN` (the Makefile sets it to the local socket). Each test
creates and drops its own database. The `marko` database role may create databases but is not a
superuser.

## Running the server

```
./bin/muncher --data-dir /home/marko/muncher-dev-data
```

On a fresh data directory the server starts in setup mode and prints a setup token. Open
<http://localhost:8585>, enter the token, pick the database and create the owner. The local test
account for the dev data directory is in `.dev/test-account.txt` (gitignored).

To try device-code sign-in without a TV, start a code from a terminal and approve it at
<http://localhost:8585/link>:

```
curl -s -X POST localhost:8585/api/v1/auth/device/start -H 'Content-Type: application/json' \
  -d '{"device":{"id":"test-tv","name":"Test TV","client":"curl"}}'
curl -s -X POST localhost:8585/api/v1/auth/device/poll -H 'Content-Type: application/json' \
  -d '{"deviceCode":"<deviceCode from the first answer>"}'
```

Headless setup: set `MUNCHER_DB_DRIVER` (`sqlite` or `postgres`) and the `MUNCHER_DB_*`
variables; the wizard then only asks for the owner account.

Logs go to stdout and `<data dir>/logs/muncher.log` (rotated at 10 MiB, 5 kept).

FFmpeg and ffprobe are found on `PATH`, or set `MUNCHER_FFMPEG` and `MUNCHER_FFPROBE`. Without
FFmpeg only files the browser plays as they are work. Transcode chunks go to
`<cache>/transcode` and are deleted when sessions end; thumbnails, keyframe indexes, converted
subtitles and fingerprint bookkeeping live under `<cache>` and can be deleted at any time.

### Metadata without a TMDb key

`cmd/fake-tmdb` is a small stand-in for the TMDb API with a fixed catalogue that matches the test
media, and generated artwork. It is for development only and is not part of releases.

```
go build -o bin/fake-tmdb ./cmd/fake-tmdb && ./bin/fake-tmdb &
MUNCHER_TMDB_URL=http://127.0.0.1:8999/3 MUNCHER_TMDB_IMAGE_URL=http://127.0.0.1:8999/img \
  ./bin/muncher --data-dir /home/marko/muncher-dev-data
```

Then enter any key under Server → Metadata. With a real key (free at themoviedb.org → Settings →
API), leave both URL variables unset. `MUNCHER_TMDB_KEY` sets the key from the environment instead.

The same program stands in for OMDb and fanart.tv (`MUNCHER_OMDB_URL=http://127.0.0.1:8999/omdb`,
`MUNCHER_FANART_URL=http://127.0.0.1:8999/fanart/v3`, then any key under Server → Metadata), and
for a Radarr and a Sonarr to try requests with: add them under Server → Requests with the
addresses `http://127.0.0.1:8999/radarr` and `http://127.0.0.1:8999/sonarr` and the API key `dev`.
They keep what they are sent in memory and never download anything. Provider answers are cached
in `<cache>/cache.db`; delete it whenever you like.

### Trying the manager safely

The manager only changes files in libraries set to managed (Server → Libraries → Manage files).
Try it on a throwaway folder, not on `~/muncher-test-media/Movies`, which other tests and notes
expect as it is: for example `~/muncher-test-media/messy` with a few folders named like
`heat.1995.1080p/heat.1995.1080p.mkv`. Replaced files end up in `<library folder>/.muncher-trash`;
staged writes and subtitle downloads wait in `<data dir>/manager/<batch>` until applied.

Subtitle downloads need an OpenSubtitles.com account and API consumer key, entered under Server →
Subtitle downloads. `MUNCHER_OPENSUBTITLES_URL` points the client at a stand-in server (tests use
one); leave it unset otherwise.

### Trying apps made for Jellyfin

`MUNCHER_JELLYFIN_LISTEN=:8096 ./bin/muncher …` starts the Jellyfin-compatible API without
touching the setting (Server → Apps for Jellyfin does the same from the web). From WSL, apps on
a phone need the port forwarded from Windows (`netsh interface portproxy`) or WSL's mirrored
networking. `docs/jellyfin-apps.md` is the checklist for each app. Requests are logged as
`jellyfin request` at debug level.

## Test media

`scripts/make-test-media.sh` builds a ~100 MB library of short generated clips with realistic names
(scene names, split files, two versions of one film, an HDR HEVC file, Slovak subtitles, two shows
with seasons):

```
scripts/make-test-media.sh                 # into ~/muncher-test-media (deleted and recreated)
```

Add `~/muncher-test-media/Movies` as a Movies library and `~/muncher-test-media/TV` as a TV library.
Keep test media on the Linux file system: inotify sees changes there, and scanning is faster than
on `/mnt/c`.

Tests that need real media (`internal/probe`, `internal/library`, `internal/app`) generate tiny clips
with FFmpeg through `internal/testmedia`. They skip without FFmpeg locally and fail in CI.

## Backups and moving between databases

```
./bin/muncher backup  --data-dir /home/marko/muncher-dev-data            # into <data dir>/backups
./bin/muncher restore --data-dir /path/to/new-data --from backup.zip     # target must be empty
```

`restore` uses the target data directory's `config.yaml` or `MUNCHER_DB_*` variables; with neither it
creates a SQLite database and writes `config.yaml`. To move from SQLite to PostgreSQL: stop the server,
`backup`, then `restore` with `MUNCHER_DB_DRIVER=postgres` and the `MUNCHER_DB_PG_*` variables pointing
at an empty database, and start the server with the same variables (or put them in `config.yaml`).
Verified with the real binary on 2026-12-01: the dev data moved to PostgreSQL 17 and the owner signed in.

Backups contain password hashes and session token hashes. Files are owner-only (0600), and only the
owner role may download them from the web interface.

## Dependency rules

- New Go modules: check the version is at least 7 days old on proxy.golang.org, then
  `go get module@version`. Run `govulncheck ./...` and `go mod verify` afterwards.
- New npm packages: `npm install --before=<date 7 days ago> <pkg>` inside `web/`.
  `web/.npmrc` disables install scripts and saves exact versions.
- GitHub Actions are pinned to commit hashes in `.github/workflows/ci.yml`.
- `hls.js` (web player for HLS outside Safari) is loaded only when a stream needs it. It was
  checked before adding: long-standing maintainers, no dependencies, registry provenance
  attestations, no install scripts.

## Layout notes

- SQL lives only in `internal/db/queries` (shared by both dialects), `internal/db/migrations/*`,
  and the generated `internal/db/*/gen` packages.
- `internal/db/storetest` is the conformance suite. Every new repository method needs a test
  there; it runs against both backends.
- A new table or column needs an entry in `db.BackupTables` (or `db.NotBackedUp`); the conformance
  suite fails until it has one.
- A new API route needs an entry in `internal/api/openapi.yaml`; `TestSpecMatchesRoutes` fails until
  it has one.
- Background work: register a job kind with `jobs.Runner.Register`, recurring work with
  `jobs.Scheduler.Register` (see `internal/app/tasks.go`). Publish state changes on the event bus so
  the web interface updates live.
- The web build is copied into `internal/webui/dist` by `make web` and embedded in the binary.
