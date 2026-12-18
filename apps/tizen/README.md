# Muncher for Samsung TVs

Muncher's own app for Samsung smart TVs (Tizen).
It is a Tizen Web Application: React and TypeScript built into one script that ships inside
the `.wgt` package, so every screen is part of the app and only Muncher's API (`/api/v1`) is
called. It never shows the server's web pages. Video plays through Samsung's own player
(AVPlay).

Runs on Samsung TVs from 2019 (Tizen 5.0, Chromium 63) onward. The build lowers the syntax to
Chrome 63, `src/polyfills.ts` adds the few newer built-ins, and no newer CSS (flex `gap`,
`aspect-ratio`, `inset`) is used.

## What it does today

- Sign in with a code shown on the TV and approved at `<server>/link`, or with a password. An
  account with two-factor sign-in gets a field for the code from its authenticator app (or a
  recovery code) after the password; an account that must turn two-factor sign-in on first is
  sent back to the sign-in screen with what to do, instead of a Home that can't load.
- An address typed without `http://` or `https://` is tried with HTTPS first when it is on the
  internet, and with HTTP on the home network (`src/address.ts`). A server on the internet that
  only answers over plain HTTP gets a warning before signing in.
- Privacy: the first sign-in step says what is sent and where, before anything is. The privacy
  policy opens from there and from the left rail; its text is `site/privacy.html`, built into
  the app (`src/screens/Privacy.tsx`), so it needs no network.
- Home: Continue watching (with Next up: the next episode of a show being watched, marked as
  such), then Your watchlist (up to 20; titles still waiting for the library show their poster
  and "Waiting for the library" and don't open), then what was added to each video library.
  Holding OK on a Continue watching card offers Hide from Continue Watching (an episode hides
  its show; the progress is kept), with Undo on the row's heading for 8 seconds.
- The left rail, library grids with sorting and their own search box, movie pages, show pages
  with seasons and episodes, search across every library (titles, episodes, people), and
  person pages. Title pages have Watched and Favourite, the watchlist (movies and shows), and
  thumbs up and down (movies, shows and episodes; pressing the one that is on takes it back).
- With spoilers hidden (the person's setting on the web), unwatched episodes come from the
  server as "Episode N" without their still; the app blurs whatever picture it shows for them
  and leaves out their story. With missing episodes on, show and season pages list the aired
  episodes the library lacks, greyed, under each season (seasons the library has none of get a
  tab of their own).
- Playback: the app sends what the TV plays (`deviceProfile()` in `src/platform.ts`) and the
  server decides; files play as they are or as HLS the server converts. If the TV turns a file
  down after all, the app asks the server once to convert it. Subtitles are drawn by the app in
  the person's subtitle look: WebVTT from the server, or text from a track inside the file.
  Audio and subtitles can be changed during playback, Skip intro and credits follow the
  server's markers, progress is saved every 10 seconds and on leaving. Moving along the
  timeline shows the server's preview picture of that place, when it has made them. The skip
  buttons and a short press of Left, Right, rewind or fast forward jump by the person's skip
  lengths (10 seconds unless they chose others); holding them scrubs as before.
- Up next: when an episode ends (or its credits are skipped to the end) it is saved as watched,
  and the show's next episode is offered with a 10-second countdown, Play now and Stop. After
  the number of episodes in a row the person chose (3 unless they chose otherwise; 0 never
  asks) it pauses and asks "Are you still watching?" instead. Any key in the player starts the
  count again (`src/player/autoplay.ts`).
- Announcements: while the player is open it keeps the server's event stream open
  (`src/events.ts`, read with `fetch`, since an EventSource can't send the token) and shows an
  admin's announcement at the top for 20 seconds; Back or Close closes it.
- Quality: the server's levels: Original, 1080p · 8, 720p · 4, 720p · 2 and 480p · 1 Mbit/s,
  sent as `quality`. Auto (the default) sends none, so the server starts at the person's
  default for home or away; the player shows the level it started at and, when the stream
  stalls twice within a minute or for 6 seconds, asks for a lower level sized by the measured
  speed and carries on from the same place. Levels above the admin's ceiling for this
  connection are not offered. The choice is remembered on the device (ids saved by earlier
  versions are moved across). The levels and the stall rule are in `src/player/quality.ts`;
  AVPlay reports buffering and its measured bandwidth.
- The remote: arrows move focus (`src/nav.ts`: rows, the rail, panels that keep focus), OK
  opens (held for 0.6 seconds on an element that offers more, it does that instead), Back goes
  back (closing an open dialog or sign-in step first) and leaves the app from the first screen, media keys play, pause, skip.

Not yet: Auto quality tried on a really slow connection (its rule has tests, and the fixed
levels were tried), a QR code on the sign-in screen, subtitle timing, styled ASS subtitles,
profiles, the full watchlist and taking titles off it from Home, the person's settings
(spoilers, missing episodes, skip lengths, still watching, default quality: set on the web),
segments skipped by themselves, a Samsung TV in developer mode or the TV emulator (only a
desktop browser so far).

## How it talks to the server

- The app runs from its package, so its requests come from another origin, `file://`. The
  server answers only app origins (`file://`, plus any listed in `MUNCHER_APP_ORIGINS`), never
  ordinary websites, without credentials, and accepts their writes only with a bearer token
  (and device-code or password sign-in), see `internal/api/httpx.go`. A browser session
  (cookie) is never usable from another origin. When trying the app from a development server
  in a desktop browser, list that origin (for example `MUNCHER_APP_ORIGINS=http://localhost:5173`).
- AVPlay cannot send an `Authorization` header, so it sends the token as the session cookie
  (`setStreamingProperty("COOKIE", …)`), which the server accepts for reading streams.

## Developing in a browser

The same app runs in a desktop browser at 1920 × 1080 (scaled to the window), with the arrow
keys, Enter and Escape as the remote, and the browser's video element plus hls.js instead of
AVPlay. From the WSL distro:

```bash
npm ci
MUNCHER_URL=http://localhost:8585 MUNCHER_POLL=1 npx vite --host 0.0.0.0 --port 5174
```

Open <http://localhost:5174>; Vite passes `/api` to the Muncher server at `MUNCHER_URL`.
`MUNCHER_POLL=1` makes Vite see edits to files on the Windows side.

## Building the package

```bash
npm ci
npm test               # the quality, up next and event stream rules (Node 23.6+ test runner, no packages)
npm run build          # typecheck, then dist/: index.html, app.js, config.xml, icon.png
```

hls.js is left out of this build (the TV plays HLS with AVPlay), which keeps `app.js` near
320 KB. Packaging and installing need Tizen Studio with the TV Extension and a Samsung
certificate profile (author and distributor certificates, made in Tizen Studio's Certificate
Manager with a Samsung account):

```bash
tizen package -t wgt -s <certificate profile> -- dist
sdb connect <TV address>          # the TV in developer mode, with this computer's address set
tizen install -n Muncher.wgt -t <TV name>
```

### Staying quick to sign in on test installs

The app keeps its sign-in in the app's own storage, which the TV deletes when the app is
uninstalled. The VS Code Tizen extension uninstalls before every full install, so each deploy
starts signed out. To save typing, a test build can carry a server address that the sign-in
screen fills in: put it in `apps/tizen/.env.local` (not committed), and every build made here
picks it up:

```bash
VITE_MUNCHER_SERVER=10.0.2.2:8587   # the Tizen emulator reaches this computer at 10.0.2.2
```

Leave it out (or empty) for builds that go to other people. A store update installs over the
old version and keeps the sign-in.

`public/config.xml` holds the package id (`MunchrTV01`), the privileges (internet, remote keys,
product info, AVPlay) and `<access origin="*">`, since servers are at any address.

## Dependencies

The same versions, from the same lockfile entries, as the web app (`web/package-lock.json`):
React 19.3.1, hls.js 1.7.4 (development only), Vite 8.3.8, TypeScript 7.0.2. Nothing else.
`npm audit` before each release.
