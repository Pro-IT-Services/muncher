# Muncher for Apple TV, iPhone and iPad

Muncher's own app for Apple devices. One app,
`tv.muncher.app`, built for both tvOS and iOS/iPadOS from the same SwiftUI code. It talks to
Muncher's API (`/api/v1`) and never shows the server's web pages. Swift 6, iOS and tvOS 18 or
later.

- `MuncherKit/`: a Swift package with no outside dependencies. It holds the API client and
  models, the summary cache, track defaults and labels, the WebVTT reader, the subtitle look,
  the device profile for the server's playback decision (`AppleProfile`), the quality levels
  and the stall rule, the up-next rule, the event stream reader, and the texts under cards. It
  has its own tests (`swift test`).
- `App/`: the SwiftUI app. `Screens/` are the pages, `Views/Components.swift` holds the shared
  pieces (cards, rows, pills, the navigation stack), and `Player/` holds the player.
- `App/Assets.xcassets`: the icons, made from Muncher's brand by `tools/make_icons.py` (see
  below); don't edit the pictures by hand.
- `project.yml`: the Xcode project, made with [XcodeGen](https://github.com/yonaskolb/XcodeGen).
  The `.xcodeproj` is generated and not kept in git.

## What it does today

- Sign in with a code (shown with a QR code for `<server>/link`), or with a password. The token
  is kept in the Keychain, the server address in the app's settings. An account with
  two-factor sign-in is asked for a code from its authenticator app or a recovery code after
  the password (the name and password stay filled in). An account that must turn two-factor
  sign-in on first is not signed in: the sign-in screen says to turn it on in the web app.
  The same happens if any call later answers `2fa_setup_required`.
- Home: a large picture of the chosen title (on Apple TV, the focused card), Continue
  watching, Your watchlist, then what was added to each video library. Libraries are in the
  sidebar on Apple TV and iPad, and in a Libraries tab on iPhone.
  - Continue watching includes Next Up (a show's next episode, not started yet), marked
    "Next up". A long press on a card (holding Select on the Siri Remote) offers "Hide from
    Continue Watching"; a note then offers Undo for 8 seconds. An episode hides its show.
  - Your watchlist: up to 20 titles. Titles added from Discover that are not in the library
    yet show their poster and "Waiting for the library", and do nothing when chosen.
- Library grids with sorting and their own search, search across every library (titles,
  episodes, people), movie pages, show pages with seasons and episodes, and person pages.
  - Movie, show and episode pages have thumbs up and down ("I like this", "I don't like
    this"; pressing the lit one again takes it back). Movie and show pages have "Add to
    watchlist" / "On your watchlist".
  - With "Hide spoilers" on (in the web app), unwatched episodes come with only their number;
    their picture (or the show's) is drawn blurred.
  - With "Show missing episodes" on, show and season pages list the aired episodes the library
    lacks, greyed, under their season; a whole missing season gets its own heading.
- Playback: the app sends what the device decodes and its screen shows (`Player/DeviceCaps.swift`:
  VideoToolbox for HEVC and AV1, the HDR modes, the screen size), and the server decides
  between the file as it is and its HLS. AVPlayer plays it, with the token as the
  `Authorization` header and as the session cookie. Subtitles the server sends as WebVTT are
  drawn by the app in the person's subtitle look, sized by the picture; subtitles inside a file
  that plays as it is are chosen in AVPlayer. Progress is saved every 10 seconds and when the
  player closes, and the server's stream is ended then. Skip intro, recap and credits follow
  the server's markers; skipping credits that run to the end finishes the episode.
  - Quality: the levels are the server's (`original`, `1080p`, `720p`, `720p-low`, `480p`,
    labelled Original, 1080p · 8, 720p · 4, 720p · 2 and 480p · 1 Mbit/s) and are sent as
    `quality`. Auto (the default) sends none, so the server starts at the person's default for
    home or away; Auto's label shows the level it started at. When the stream stalls twice
    within a minute or for 6 seconds, Auto asks for a lower level sized by the measured speed
    and carries on from the same place. Levels above the admin's ceiling for this connection
    are not offered. The choice is remembered on the device (ids saved by older builds are
    read as the new ones). The levels and the stall rule are in `MuncherKit`
    (`Playback/Quality.swift`).
  - Up next: when an episode ends, the show's next episode is offered with a 10-second
    countdown ("Play now", "Stop"); when it runs out the next one plays. After
    `stillWatchingAfter` episodes in a row (the person's preference, 3 by default) with no
    key press or touch, the player pauses and asks "Are you still watching?" instead. The
    count is kept by the app, not the player; starting anything any other way resets it.
  - Skip back and forward use the person's lengths (`skipBackSeconds`,
    `skipForwardSeconds`).
  - Announcements: while the player is open it keeps the server's event stream
    (`/api/v1/events`, read with `URLSession.bytes`) open, starting again 5 seconds after it
    drops, and shows an admin's announcement at the top for 20 seconds.
  - Seek previews: on Apple TV the system player shows the server's preview pictures while
    scrubbing, from the I-frame stream the server lists for Apple's players (HLS only: a file
    that plays as it is gets none). On iPhone and iPad the picture and its time show above the
    timeline while it is dragged, cut from the server's preview sheets.
  - Apple TV: the system player (Siri Remote scrubbing, the info panel, the TV switching to
    the video's frame rate and range), with Muncher's Audio, Subtitles and Quality menus
    in its transport bar and Skip intro as a contextual button. The remote's click left and
    right skip by the person's lengths: the player's delegate turns its 10-second skips into
    them (`timeToSeekAfterUserNavigatedFrom`); scrubbing is left as it is. A gesture
    recognizer that never takes a press sees every press and touch on the remote, for the
    still-watching count. An announcement is closed with the "Close message" contextual
    button; the up-next panel takes the focus while it shows (Back means Stop).
  - iPhone and iPad: Muncher's own controls (close, audio and subtitles, quality, AirPlay, back and
    forward by the person's lengths, with the number in the icon, the timeline). They hide
    after 4 seconds of playing; the phone turns sideways while something plays. The
    announcement has its own close button.
- On Apple TV, up from the top of Home, a library, a title, a person or Account reaches the
  sidebar, as do left from the first column and Back. tvOS itself reaches it only with left or Back; `SidebarDoorway` in
  `Views/Components.swift` adds up.
- `muncher://item/ID`, `muncher://person/ID` and `muncher://play/ID?t=MS` links open a page or
  play.

Not yet: Auto quality tried on a really slow connection (its rule has tests, and the fixed
levels were tried), tried on a real Apple TV, iPhone or iPad (only the simulators so far), picture in
picture, subtitle timing, styled ASS
subtitles, downloads, profiles, Top Shelf content (it shows the wordmark for now), the
person's segment choices (`segmentSkip`: skipping by itself), the full watchlist page and
taking titles off it from Home, Discover (requests), music and books. Skip intro on Apple TV
has been built but not yet tried on a title with markers. The new watching features (up
next and the still-watching question, hiding from Continue Watching, thumbs, the watchlist,
spoilers, missing episodes, announcements, two-factor sign-in, the server's quality levels)
build for both platforms and their rules have tests, but have not yet been tried against a
server on a simulator or device; on Apple TV the skip lengths depend on the system player
asking its delegate for every skip, which is still to be checked on a real remote. A file that plays as it
is and has subtitles inside it also gets the system's own subtitles button next to
Muncher's; the server's HLS says `CLOSED-CAPTIONS=NONE`, so converted streams don't.

## Building

On a Mac with Xcode 26 and XcodeGen:

```sh
cd apps/apple
xcodegen
open Muncher.xcodeproj        # or:
xcodebuild -project Muncher.xcodeproj -scheme Muncher \
  -destination "platform=tvOS Simulator,name=Apple TV 4K (3rd generation)" build
xcodebuild -project Muncher.xcodeproj -scheme Muncher \
  -destination "platform=iOS Simulator,name=iPhone 17 Pro" build
cd MuncherKit && swift test
```

The icons come from `assets/brand`. After the brand changes, run
`python apps/apple/tools/make_icons.py` (Pillow, resvg_py and fontTools, as for
`assets/brand/build.py`). It writes the iPhone and iPad icon (1024 px), Apple TV's layered icon
(a dark back layer and the M in front, at 400×240 and the App Store's 1280×768) and the Top
Shelf pictures (1920×720 and 2320×720).

Signing for a real device needs a team set in Xcode (Signing & Capabilities); the project
leaves it empty.

### Settings for test runs

Debug builds read these launch settings (Xcode's scheme editor, or `SIMCTL_CHILD_…` with
`xcrun simctl launch`); release builds ignore them:

| Setting | What it does |
|---|---|
| `MUNCHER_SERVER` | Fills in the server and goes straight to the sign-in code |
| `MUNCHER_TAB` | Opens a tab: `search`, `account`, `libraries` or `library:N` |
| `MUNCHER_QUERY` | Starts the search page with this text |
| `MUNCHER_OPEN` | Opens a link at start, such as `muncher://play/ID?t=60000` |

## How it talks to the server

- Requests carry `Authorization: Bearer <token>`. AVPlayer gets the same header through the
  asset options, plus the token as the `muncher_session` cookie, which the server accepts for
  reading streams, so the playlist's segment requests are signed in too.
- Plain `http://` servers on the home network work: the app allows arbitrary loads and asks for
  local network access.
