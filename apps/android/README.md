# Muncher for Android

Muncher's own Android apps, written in Kotlin with
Jetpack Compose and Media3. They talk to Muncher's own API (`/api/v1`), not the
Jellyfin-compatible one.

| Module | What it is |
|---|---|
| `core` | API client and models, the device profile sent to the server, default track choice, subtitle look, text formats. No UI; unit-tested on the JVM. |
| `tv` | The Android TV, Google TV and Fire TV (Fire OS) app: Compose for TV, ExoPlayer. App ID `tv.muncher.app`. |
| `phone` | Not started: phones and tablets, sharing `core`. |

## What the TV app does today

- Sign in with a code shown on the TV and approved at `<server>/link` (or by scanning its QR
  code, which opens `/link?code=…`), or with a user name and password.
- Home: the focused title's artwork and details, Continue watching (one row across libraries),
  then what was added to each video library. A left rail lists Home and the person's libraries.
- Library grids with sorting, movie pages, show pages with seasons and episodes.
- Playback: the app sends what this TV can play (decoders, HDR, audio passthrough), the server
  decides; files play as they are when possible, otherwise as HLS the server converts. Subtitles
  are drawn by the app in the person's subtitle look (Account → Subtitles on the web), audio and
  subtitles can be changed during playback, Skip intro and Skip credits come from the server's
  markers, and progress is saved every 10 seconds and on leaving.
- Back returns focus to where it was; leaving Home leaves the app; sign-out asks first.

Not yet: subtitle timing in the app, styled ASS subtitles (libass), trickplay thumbnails,
next-episode countdown, search, profiles with PINs, frame-rate matching, Continue watching on the
Google TV home screen, the Inter font (the system font is used until it is bundled).

## Building

Needs the Android SDK with platform 37.1 and a JDK 17 or newer (Android Studio's own JDK works).
On Windows:

```powershell
$env:JAVA_HOME = "C:\Program Files\Android\Android Studio\jbr"
.\gradlew.bat :core:testDebugUnitTest :tv:assembleDebug
```

`local.properties` (not committed) names the SDK: `sdk.dir=C:/Users/<you>/AppData/Local/Android/Sdk`.
The APK is `tv/build/outputs/apk/debug/tv-debug.apk`; install it with
`adb install -r tv/build/outputs/apk/debug/tv-debug.apk`.

In an emulator the development server on the host is `10.0.2.2:<port>`. Any emulator image works
(the app runs in landscape and takes arrow keys and Enter as the remote); an Android TV image
shows the TV launcher banner too.

## Dependencies

Versions live in `gradle/libs.versions.toml`. Each was the newest stable release at least 7 days
old when chosen, and the Gradle wrapper checks the distribution's SHA-256. Check the libraries for
known vulnerabilities before a release (the OSV database covers Maven packages).
