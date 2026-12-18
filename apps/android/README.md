# Muncher for Android

On Google Play: [Muncher](https://play.google.com/store/apps/details?id=tv.muncher.app) (`tv.muncher.app`). It needs a Muncher server 0.5 or
newer.

Muncher's own Android apps, written in Kotlin with
Jetpack Compose and Media3. They talk to Muncher's own API (`/api/v1`), not the
Jellyfin-compatible one.

| Module | What it is |
|---|---|
| `core` | API client and models, the device profile sent to the server, default track choice, subtitle look, text formats. No UI; unit-tested on the JVM. |
| `tv` | The one Muncher app for Android TV, Google TV, Fire TV (Fire OS), phones and tablets: Compose, ExoPlayer. App ID `tv.muncher.app`. It picks its layout from the device (`ui/Adapt.kt`): the remote layout on a TV, touch layouts on phones (upright or on their side) and tablets. The module keeps its old name. |

## What the app does today

Everything below works on TVs, phones and tablets; on a touch screen a tap stands for OK and a
long touch for holding OK.

- Sign in with a code shown on the TV and approved at `<server>/link` (or by scanning its QR
  code, which opens `/link?code=…`), or with a user name and password. Accounts with two-factor
  sign-in are asked for the code from their authenticator app (or a recovery code). An account
  that must turn two-factor sign-in on first is told to do that in the web app, and is not left
  on a Home that can't load.
- Home: the focused title's artwork and details, Continue watching (one row across libraries,
  with Next up on the next episode of a show being watched), Your watchlist (up to 20; titles
  not in the library yet show their poster and "Waiting for the library"), then what was added
  to each video library. A left rail lists Home and the person's libraries.
- Holding OK on a Continue watching card (a long touch on a touch screen) offers Hide from
  Continue Watching; a notice with Undo stays for 8 seconds. Progress is kept.
- Library grids with sorting, movie pages, show pages with seasons and episodes. Movie, show and
  episode pages have thumbs up and down ("I like this", "I don't like this"); movie and show
  pages have Add to watchlist. With "hide spoilers" on (Account on the web), unwatched episodes
  show only their number and a blurred picture. With "show missing episodes" on, a show's
  seasons also list the aired episodes the library lacks, greyed.
- Search across the libraries (titles, episodes and people) and person pages with their films
  and shows.
- Playback: the app sends what this TV can play (decoders, HDR, audio passthrough), the server
  decides; files play as they are when possible, otherwise as HLS the server converts. Subtitles
  are drawn by the app in the person's subtitle look (Account → Subtitles on the web), audio and
  subtitles can be changed during playback, Skip intro and Skip credits come from the server's
  markers, and progress is saved every 10 seconds and on leaving. Moving along the timeline
  shows the server's preview picture of that place, when it has made them for the file. Left
  and right (and a double tap) skip by the person's skip lengths (Account on the web, 10 s
  unless changed); holding them seeks faster as before.
- At the end of an episode (or when Skip credits reaches the end) the show's next episode is
  offered: "Up next" counts down 10 seconds with Play now and Stop. After the number of
  episodes in a row set on the web (3 unless changed) with no key pressed, it asks "Are you
  still watching?" instead. The count is in `core` (`playback/Autoplay.kt`).
- While playing, announcements an admin sends show at the top for 20 seconds (Back or Close
  closes them); the app keeps `/api/v1/events` open for them.
- Quality: Auto (the default) asks for nothing, so the server starts at the person's default
  quality for this connection (home or away), and shows that level; when the stream stalls
  twice within a minute or for 6 seconds, it asks for a lower level sized by the measured speed
  and carries on from the same place. Original, 1080p · 8, 720p · 4, 720p · 2 and 480p · 1 Mbit/s
  are the server's levels (`original`, `1080p`, `720p`, `720p-low`, `480p`); levels above the
  admin's ceiling for this connection are not offered. The choice is remembered on the device.
  The levels, the ceiling and the stall rule are in `core` (`playback/Quality.kt`).
- Back returns focus to where it was; leaving Home leaves the app; sign-out asks first.

Not yet: Auto quality tried on a really slow connection (its rule has tests, and the fixed
levels were tried), subtitle timing in the app, styled ASS subtitles (libass), profiles with
PINs, frame-rate matching, Continue watching on the Google TV home screen, the whole watchlist
(only Home's row; removing from it is on the title's page), requesting titles from Discover,
skip back and forward buttons on screen (the keys and a double tap do it), the Inter font (the
system font is used until it is bundled).

## Building

Needs the Android SDK with platform 37.1 and a JDK 17 or newer (Android Studio's own JDK works).
On Windows:

```powershell
$env:JAVA_HOME = "C:\Program Files\Android\Android Studio\jbr"   # Android Studio's own JDK
.\gradlew.bat :core:testDebugUnitTest :tv:assembleDebug
```

`local.properties` (not committed) names the SDK: `sdk.dir=C:/Users/<you>/AppData/Local/Android/Sdk`.
The APK is `tv/build/outputs/apk/debug/tv-debug.apk`; install it with
`adb install -r tv/build/outputs/apk/debug/tv-debug.apk`.

In an emulator the development server on the host is `10.0.2.2:<port>`. A phone or tablet image
shows the touch layouts; an Android TV image shows the remote layout and the TV launcher banner.

## Dependencies

Versions live in `gradle/libs.versions.toml`. Each was the newest stable release at least 7 days
old when chosen, and the Gradle wrapper checks the distribution's SHA-256. Check the libraries for
known vulnerabilities before a release (the OSV database covers Maven packages).
