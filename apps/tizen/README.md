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

- Sign in with a code shown on the TV and approved at `<server>/link`, or with a password.
- Home (Continue watching, then what was added to each video library), the left rail, library
  grids with sorting, movie pages, show pages with seasons and episodes.
- Playback: the app sends what the TV plays (`deviceProfile()` in `src/platform.ts`) and the
  server decides; files play as they are or as HLS the server converts. If the TV turns a file
  down after all, the app asks the server once to convert it. Subtitles are drawn by the app in
  the person's subtitle look: WebVTT from the server, or text from a track inside the file.
  Audio and subtitles can be changed during playback, Skip intro and credits follow the
  server's markers, progress is saved every 10 seconds and on leaving.
- The remote: arrows move focus (`src/nav.ts`: rows, the rail, panels that keep focus), OK
  opens, Back goes back and leaves the app from the first screen, media keys play, pause, skip.

Not yet: a QR code on the sign-in screen, subtitle timing, styled ASS subtitles, trickplay,
next episode, search, profiles, a Samsung TV in developer mode or the TV emulator (only a
desktop browser so far).

## How it talks to the server

- The app runs from its package, so its requests come from another origin. The server answers
  such requests without credentials and accepts their writes only with a bearer token (and
  device-code or password sign-in), see `internal/api/httpx.go`. A browser session (cookie) is
  never usable from another origin.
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
npm run build          # typecheck, then dist/: index.html, app.js, config.xml, icon.png
```

hls.js is left out of this build (the TV plays HLS with AVPlay), which keeps `app.js` near
275 KB. Packaging and installing need Tizen Studio with the TV Extension and a Samsung
certificate profile (author and distributor certificates, made in Tizen Studio's Certificate
Manager with a Samsung account):

```bash
tizen package -t wgt -s <certificate profile> -- dist
sdb connect <TV address>          # the TV in developer mode, with this computer's address set
tizen install -n Muncher.wgt -t <TV name>
```

`public/config.xml` holds the package id (`MunchrTV01`), the privileges (internet, remote keys,
product info, AVPlay) and `<access origin="*">`, since servers are at any address.

## Dependencies

The same versions, from the same lockfile entries, as the web app (`web/package-lock.json`):
React 19.3.1, hls.js 1.7.4 (development only), Vite 8.3.8, TypeScript 7.0.2. Nothing else.
`npm audit` before each release.
