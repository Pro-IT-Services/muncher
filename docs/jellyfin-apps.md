# Trying apps made for Jellyfin

Phase 7's exit criterion is that these apps sign in, browse and play through Muncher's
Jellyfin-compatible API (decision D1). The agreed list (2026-12-02):

| Platform | App |
|---|---|
| Android phones and tablets | Findroid |
| iPhone, iPad, Apple TV | Swiftfin, Infuse |
| Android TV, Fire TV | Jellyfin for Android TV |

Muncher's own web interface stays the web client. The official Jellyfin app for Android phones,
and the webOS and Tizen TV apps, show Jellyfin's own web interface from the server, which Muncher
does not have (and could not ship without taking on its licence, see D3), so they are not on
the list. They still connect: the Jellyfin port sends their /web/ to Muncher's web interface, which
they then show inside the app (Muncher's pages and player, signed in with a Muncher account).

## Before you start

1. Server → Apps for Jellyfin: tick "Let apps for Jellyfin connect", keep port 8096 (or pick
   another), Save. The panel shows the address to type into the apps.
2. The device must reach that port: same network, or through your firewall or reverse proxy.
3. Have some movies and a show with a few episodes in libraries, with at least one file the
   device cannot play as it is (for example HEVC 10-bit on an old device, or a file with PGS
   subtitles turned on), to see conversion work.

## For each app

| Step | What should happen |
|---|---|
| Add server with the address from the panel | The app accepts it (it sees "Jellyfin Server" 10.10). Android TV may also find it by itself. |
| Sign in with a Muncher user name and password | Home appears. Wrong password: the app says so. |
| Android TV only: Quick Connect | The TV shows a code; enter it on Muncher's web page Account → Link a TV (or in another signed-in app's Quick Connect). The TV signs in. |
| Libraries | Movies and shows appear with posters, years and descriptions. |
| Continue watching / Next up / Latest | Titles you started on the web show with their position; new titles show. |
| Open a show | Seasons, then episodes in order, with stills or the show's artwork. |
| Play a file the device plays | Starts at once (Muncher's Server → Playback sessions shows no conversion). Seeking works. |
| Play a file it cannot play | Starts after a few seconds as a converted stream (a session with a conversion appears in Muncher). |
| Subtitles | A text subtitle (SRT, ASS, or one inside the file) can be turned on and shows. |
| Stop half-way, then look on the web | The title is in Continue watching at about the same position. |
| Watch to the end | The title is marked watched in the app and on the web. |
| Mark watched / unwatched, favourite | Changes show on the web too. |
| A user with an age limit or fewer libraries | Sees only what they see on the web. |
| Sign out in the app | The device disappears from the user's devices on the web. |

Notes for the report: the app and its version, the device, which step went wrong, and the time,
so the server log (`jellyfin request` lines at debug level) can be matched.

## Music apps (Phase 8)

Finamp and Symfonium (Android) were agreed for music. Have a music library with some tagged
albums, at least one FLAC album, and one file a phone cannot play as it is (for example WMA or
ALAC on Android) to see conversion.

| Step | What should happen |
|---|---|
| Add the server and sign in | As above. Finamp asks which music library to use: pick Muncher's. |
| Albums, artists, songs, genres | Lists fill with covers; an artist opens on their albums, an album on its songs in track and disc order. |
| Guests and compilations | A song with a guest names both artists; a compilation is under Various Artists. |
| Play an album | Plays as it is (Muncher's play history shows "direct"); seeking works; the next song follows. |
| A file the phone cannot play | Plays converted (MP3); seeking restarts the conversion at the new place. |
| Lower quality (Finamp: transcoding on; Symfonium: a bitrate limit) | Songs play converted at about that bitrate. |
| Listen to most of a song | Its play count goes up in the app and on the web. |
| Favourite a song or album | Shows as a favourite on the web too. |
| Playlists | Make one, add an album and a song, move a song, remove one, delete the playlist; the web shows the same. |
| Instant mix (from a song, album or artist) | A list of songs starting with the chosen one. |
| Download for offline (Finamp, Symfonium cache) | Works when the user may download. |

## Known gaps

Not answered (the apps carry on without them): live updates over WebSocket, remote control
between apps, SyncPlay, trailers and extras, live TV, lyrics, and editing metadata from an app.
Converted audio is sent as one HTTP stream, not HLS.
Images are served at their stored size. Downloading for offline viewing works when the user may
download (Server → Downloads): try it in Findroid or Swiftfin.

## Chromecast from the web player

Server → Casting: switch it on, and set the address if the Chromecast cannot reach the address
you open Muncher with. Open Muncher over https:// (or on the server itself as localhost) in
Chrome, start a title, and use the cast button next to the settings. The title should play on the
Chromecast with subtitles if they were on, the web page shows controls, stopping the cast
carries on in the browser where it stopped, and the title's progress is saved.
