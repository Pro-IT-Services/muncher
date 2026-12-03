# Intros, credits and other skippable parts (media segments)

Muncher finds the parts of a video viewers may want to skip: intros, recaps, end credits and
previews of the next episode. It stores them per version, shows skip buttons in its player and
hands them to Jellyfin apps as MediaSegments. This page compares how other servers do it,
lists the flaws Muncher avoids and describes how its detection works.

Code: `internal/playback/markers` (detection), `internal/playback/segments.go` (the
background job and its gate), `internal/api/segments.go` (API and Jellyfin endpoints),
`web/src/pages/Player.tsx` (buttons and editor).

## How others do it

| | Jellyfin (Intro Skipper plugin) | Emby | Plex |
|---|---|---|---|
| Intros | Chromaprint of the first 25% (at most 10 min) of two episodes at a time; a match is a run with at most 6 differing bits per item and gaps up to 3.5 s; 15–120 s long | Chromaprint across a season, first 10 min only | Audio fingerprints across a season (Plex Pass) |
| Credits | Black frames at the end (optional, slow), or Chromaprint of the end | None | Machine-learning model on the picture (Plex Pass), movies too |
| Chapters | Chapter names, optional | Chapter names | No |
| Confidence | None: a match is a match | None | None shown |
| Re-runs | Whole libraries again after changes or plugin updates, unless a cache is kept by hand | After scans | After scans |
| Load | Runs at BelowNormal priority, with a fixed thread count; carries on during playback | Runs on its schedule regardless of viewers | Butler window (by default 2–5 am), heavy CPU use reported |
| Clients | MediaSegments API (10.10+): clients show a button or skip | Own apps | Own apps |

Flaws seen in reports and in their code:

1. **Pairs, not seasons.** Intro Skipper compares an episode with one partner. A cold open
   that repeats, or a sponsor jingle, gives a confident wrong intro; one odd episode (a
   double-length finale, a different opening) has no match at all.
2. **Short seasons and specials get nothing.** A season of one or two episodes has no partner;
   the rest of the show is never tried.
3. **Late intros are missed.** Emby looks at 10 minutes only; long cold opens put the intro
   beyond the window.
4. **Credits on a black background only.** Black-frame credits detection fails on credits over
   a picture, and finds dark scenes that are not credits. Emby has no credits at all.
5. **Post-credits scenes are skipped.** Plex and Intro Skipper end credits at the end of the
   file, so "Skip credits" jumps over the scene after them.
6. **Movies get no credits** except on Plex.
7. **No confidence.** A doubtful match is skipped automatically the same way as a sure one.
8. **Edges are a second or two off**, because a fingerprint item is 0.12 s and the match is
   taken as is; the skip lands mid-shot or cuts the first line.
9. **Full re-runs.** Changing a setting or updating the plugin decodes the whole library again.
10. **They compete with viewers.** Analysis runs while people watch, or only in a fixed night
    window that small servers sleep through.

## How Muncher does it

Evidence, in this order (each kind is taken from the first that has it):

1. **Manual times** set by an admin are never replaced.
2. **Chapter names** ("Opening", "OP2", "End Credits", "Recap", "Preview"; anchored, so
   "Introduction to physics" is not taken). Confidence 1.
3. **Audio fingerprints across the season.** Chromaprint (through FFmpeg's `chromaprint`
   muxer, raw output) of the head (25% of the file, 5–15 minutes, at most half) and the tail
   (25%, 3–10 minutes, at most 40%). Each episode is compared with up to 8 nearest episodes by
   order. A match is found by voting for time shifts with an inverted index, then taking dense
   runs (cores of at least 8 good items with at most 6 differing bits, 60% dense), joined
   across gaps up to 2 s, at least 50% dense overall and 15 s long; intros at most 150 s.
   Silence and steady tones are not counted (fixes noise-to-noise matches).
   Candidates from all partners are clustered: candidates that overlap by 60% support each
   other, and the largest cluster wins with the median edges of its members. That handles a
   repeated cold open (fewer partners agree on it than on the theme) and an odd episode (its
   partners still agree among themselves). Confidence comes from how many partners agree:
   0.6, 0.8 or 0.9 for 1, 2 or 3+ supporters, scaled by the share of partners that agree.
4. **The rest of the show.** Episodes left without a result are compared with the nearest
   episodes of the show's other seasons (confidence × 0.9). Fixes short seasons and specials.
5. **Credits in the picture.** Keyframes of the tail (episodes 3–8 minutes, movies 6–15
   minutes) are scaled to 160×90 grey and classified: credits are mostly dark with a little lit
   area that has many edges (text), so dark scenes without text are not taken. A run of 20 s
   (episodes) or 45 s (movies) counts; a 4 fps scan then sets its edges. A scene after the
   credits ends them, so skipping lands on it. Movies get credits this way, and so do episodes
   whose credits music changes. Confidence 0.7 to 0.75, so these are skipped automatically
   only after the viewer chooses that and the server is sure.
6. **Black frames and silence** within 2.5 s of each detected edge move it to the cut
   (`blackdetect` and `silencedetect`); a snapped edge adds 0.05 to the confidence.

Credits that end within 10 s of the end run to the end. In the player, an episode's credits that
run to the end show "Next episode"; credits followed by a scene show "Skip credits".

### Incremental and cached

- Each version records a signature (algorithm, file, size, modification time) and what was
  found. Only new and changed files are analysed again; so is a title that lacked a result while
  its season has since gained episodes to compare with.
- Fingerprints are cached per file (`<cache>/segments/prints/<file>.bin`), so adding an episode
  decodes only that one, not the whole season.
- "Analyse everything again" (admin) forces a fresh run; times set by hand stay.

### Running while nobody watches

- The job "Find intros and credits" runs every 6 hours, after scans and when an admin asks
  (a library, a show, a season or a title; a title runs at once).
- Every media request (streams, HLS playlists and segments, progress reports, Jellyfin
  playback reports) marks activity; nobody has watched for 3 minutes and no conversion runs
  means the server is idle.
- Idle: all processor cores (by default half the cores, at most 8, files at once, each with
  all threads), and the graphics card for decoding if chosen. FFmpeg runs at low priority
  (nice 15, BELOW_NORMAL on Windows) in any case.
- Someone presses play: with "Pause" (the default) running FFmpeg processes are stopped at once
  and their file is analysed again when viewing has stopped; with "Go on slowly" one file at a
  time with one thread carries on.
- Optional hours ("only from 01:00 until 07:00"); outside them the job waits.
- Status for admins: idle, analysing, paused (someone is watching), waiting for its hours, and
  how many titles are analysed.

### Storage and API

`markers` gained `confidence` (0–1) and `detail` ("season", "show", "credits frames", "chapter",
"set by <user>"), and `segment_analysis` records the signature and result per version.

- `GET /api/v1/items/{id}/segments`: segments of the title's main version.
- `PUT|DELETE /api/v1/admin/versions/{id}/segments/{kind}`: set or remove one by hand.
- `POST /api/v1/admin/segments/analyse` with `libraryId` or `itemId` and `force`.
- `GET /api/v1/admin/segments/status`.
- Settings: `segments` in the playback settings; viewers' choices in `segmentSkip` of their
  preferences (`auto`, `ask`, `off` per kind).

Jellyfin apps: `GET /MediaSegments/{itemId}` (types Intro, Outro, Recap, Preview; ticks), and
`HasSegments` on media sources. The Intro Skipper plugin's endpoints
(`/Episode/{id}/IntroTimestamps`, `/v1`, `/IntroSkipperSegments`) are served too, for apps that
still ask for them.

### Player

- A button while playback is inside a segment: Skip intro, Skip recap, Skip credits, Skip
  preview, or Next episode for credits that run to the end of an episode.
- Each viewer chooses per kind (Account → Intros and credits): skip by itself, show a button
  (default) or nothing. Skipping by itself happens only for segments with confidence of at
  least 0.75, when playback runs into the segment (not after seeking into it or resuming
  there), and once.
- Admins correct times in the player (menu → Intros and credits…): pause at an edge and take
  it; or analyse the title again.

## Measured

`go test ./internal/playback/markers` makes synthetic seasons with FFmpeg (cold open, a theme
between black frames, a body of noise, credits drawn on black, and either black or a scene
after them; plus a season of one episode). Intros come out exact to the frame after
snapping, credits within about 1.5 s, the single-episode season gets its intro from the rest
of the show, and a synthetic movie gets its credits from the picture.
