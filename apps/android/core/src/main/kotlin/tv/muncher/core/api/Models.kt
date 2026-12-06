package tv.muncher.core.api

import kotlinx.serialization.Serializable

// The parts of Muncher's /api/v1 (internal/api/openapi.yaml) the apps use. Fields the apps do
// not need are left out; unknown fields are ignored when reading, so the server can add more.

@Serializable
data class SystemInfo(
    val name: String = "",
    val version: String = "",
    val mode: String = "",
)

@Serializable
data class DeviceInfo(
    val id: String,
    val name: String,
    val client: String,
    val version: String,
    val platform: String,
)

@Serializable
data class User(
    val id: String,
    val username: String,
    val displayName: String = "",
    val role: String = "user",
    val language: String = "",
    /** The account must turn on two-factor sign-in (in the web app) before it can do anything else. */
    val mustSetUpTwoFactor: Boolean = false,
)

@Serializable
data class SignedIn(
    val token: String = "",
    val user: User? = null,
    val deviceId: String = "",
    val mustSetUpTwoFactor: Boolean = false,
) {
    /** Signed in, but the account may do nothing until two-factor sign-in is turned on. */
    val needsTwoFactorSetup: Boolean get() = mustSetUpTwoFactor || user?.mustSetUpTwoFactor == true
}

@Serializable
data class DeviceCode(
    val deviceCode: String,
    val userCode: String,
    val verificationPath: String = "/link",
    val expiresIn: Int = 600,
    val interval: Int = 5,
)

@Serializable
data class Library(
    val id: String,
    val name: String,
    val kind: String,
)

@Serializable
data class Card(
    val id: String,
    val kind: String,
    val title: String = "",
    val year: Int? = null,
    val indexNumber: Int? = null,
    val parentIndexNumber: Int? = null,
    val runtimeMs: Long? = null,
    val showId: String? = null,
    val showTitle: String? = null,
    val played: Boolean = false,
    val positionMs: Long = 0,
    val episodeCount: Int? = null,
    val unplayedCount: Int? = null,
    val posterId: String? = null,
    val backdropId: String? = null,
    /** Home: the next episode of a show being watched, not started yet. */
    val nextUp: Boolean = false,
    /** An unwatched episode whose title was held back ("Episode N", no still): show its picture blurred. */
    val spoiler: Boolean = false,
)

@Serializable
data class Home(
    val continueWatching: List<Card> = emptyList(),
    val recentlyAdded: List<Card> = emptyList(),
)

@Serializable
data class ItemPage(
    val total: Int = 0,
    val items: List<Card> = emptyList(),
)

/** Titles, episodes and people that match a search (people only when searching everywhere). */
@Serializable
data class SearchResult(
    val items: List<Card> = emptyList(),
    val people: List<PersonHit> = emptyList(),
)

@Serializable
data class PersonHit(
    val id: String,
    val name: String = "",
    val imageId: String? = null,
    /** How many titles here they are credited in. */
    val credits: Int = 0,
)

/** A person and the titles here they appear in. */
@Serializable
data class Person(
    val id: String,
    val name: String = "",
    val birthday: String? = null,
    val biography: String? = null,
    val imageId: String? = null,
    val items: List<Card> = emptyList(),
)

@Serializable
data class UserData(
    val played: Boolean = false,
    val playCount: Int = 0,
    val positionMs: Long = 0,
    val favorite: Boolean = false,
    /** Thumbs: 1 up, -1 down, 0 none (movies, shows and episodes). */
    val rating: Int = 0,
    /** On the person's watchlist (movies and shows). */
    val watchlist: Boolean = false,
    /** Hidden from Continue watching (an episode's or season's show). */
    val hiddenFromContinue: Boolean = false,
)

/** The show an episode or season belongs to. */
@Serializable
data class ItemRef(
    val id: String = "",
    val title: String = "",
)

@Serializable
data class Credit(
    val personId: String = "",
    val name: String = "",
    val role: String = "",
    val character: String = "",
    val imageId: String? = null,
)

@Serializable
data class Stream(
    val id: String,
    val index: Int = 0,
    val kind: String,
    val codec: String = "",
    val profile: String = "",
    val language: String = "",
    val title: String = "",
    val default: Boolean = false,
    val forced: Boolean = false,
    val external: Boolean = false,
    val width: Int = 0,
    val height: Int = 0,
    val hdrFormat: String = "",
    val channels: Int = 0,
    val channelLayout: String = "",
)

@Serializable
data class MediaFile(
    val id: String,
    val part: Int = 1,
    val container: String = "",
    val durationMs: Long = 0,
    val missing: Boolean = false,
    val streams: List<Stream> = emptyList(),
)

@Serializable
data class Version(
    val id: String,
    val label: String = "",
    val container: String = "",
    val durationMs: Long = 0,
    val width: Int = 0,
    val height: Int = 0,
    val videoCodec: String = "",
    val audioCodec: String = "",
    val hdrFormat: String = "",
    val files: List<MediaFile> = emptyList(),
)

@Serializable
data class Rating(
    /** imdb (0-10), rotten_tomatoes or metacritic (0-100) */
    val source: String = "",
    val value: Double = 0.0,
)

@Serializable
data class ItemDetail(
    val id: String,
    val kind: String,
    val libraryId: String = "",
    val title: String = "",
    val originalTitle: String = "",
    val premiereDate: String = "",
    val communityRating: Double? = null,
    val ratings: List<Rating> = emptyList(),
    val studios: List<String> = emptyList(),
    val networks: List<String> = emptyList(),
    /** Genres in the viewer's language, by their stored name. */
    val genreNames: Map<String, String> = emptyMap(),
    val year: Int? = null,
    val indexNumber: Int? = null,
    val parentIndexNumber: Int? = null,
    val runtimeMs: Long? = null,
    val overview: String = "",
    val tagline: String = "",
    val contentRating: String = "",
    val posterId: String? = null,
    val backdropId: String? = null,
    val logoId: String? = null,
    val stillId: String? = null,
    val genres: List<String> = emptyList(),
    val cast: List<Credit> = emptyList(),
    val crew: List<Credit> = emptyList(),
    val userData: UserData? = null,
    val children: List<Card> = emptyList(),
    val nextUp: Card? = null,
    val versions: List<Version> = emptyList(),
    /** An episode's or season's show. */
    val show: ItemRef? = null,
    /** An unwatched episode shown without spoilers (title, story and still held back). */
    val spoiler: Boolean = false,
)

/** What a client plays. Codec names are ffprobe's (h264, hevc, av1, aac, ac3 …). */
@Serializable
data class DeviceProfile(
    val name: String,
    val containers: List<String>,
    val video: Map<String, VideoCaps>,
    val audio: Map<String, AudioCaps>,
    val hlsVideo: List<String>,
    val hlsAudio: List<String>,
    val audioTrackSwitch: Boolean = true,
    val textSubtitles: Boolean = true,
    val imageSubtitles: Boolean = false,
)

@Serializable
data class VideoCaps(
    val profiles: List<String>? = null,
    val maxLevel: Int? = null,
    val maxBitDepth: Int? = null,
    val hdr: List<String>? = null,
    val maxWidth: Int? = null,
    val maxHeight: Int? = null,
)

@Serializable
data class AudioCaps(val maxChannels: Int? = null)

@Serializable
data class PlaybackRequest(
    val versionId: String? = null,
    val audioStreamId: String? = null,
    val subtitleStreamId: String? = null,
    val startMs: Long = 0,
    val profile: DeviceProfile? = null,
    val profileName: String? = null,
    /**
     * A quality level (original, 1080p, 720p, 720p-low, 480p); null starts at the person's
     * default for this connection. The server holds the admin's ceiling either way.
     */
    val quality: String? = null,
    /** Older servers' limits; Muncher's own apps send [quality] instead. */
    val maxBitrate: Long? = null,
    val maxWidth: Int? = null,
)

@Serializable
data class PlaybackSubtitle(
    val id: String = "",
    /** vtt: load [url] as WebVTT; embedded: the track is inside the file; burn: drawn into the video. */
    val mode: String = "",
    val url: String? = null,
    val assUrl: String? = null,
    val fontsUrl: String? = null,
)

@Serializable
data class Marker(
    val kind: String,
    val startMs: Long,
    val endMs: Long,
)

@Serializable
data class Trickplay(
    val width: Int = 0,
    val height: Int = 0,
    val intervalMs: Long = 0,
    val cols: Int = 0,
    val rows: Int = 0,
    val count: Int = 0,
    val url: String = "",
)

@Serializable
data class PlaybackStart(
    val playId: String = "",
    val sessionId: String? = null,
    /** direct, remux or transcode */
    val method: String = "",
    val reasons: List<String> = emptyList(),
    val url: String,
    val hls: Boolean = false,
    val durationMs: Long = 0,
    val versionId: String = "",
    val fileId: String = "",
    val subtitle: PlaybackSubtitle? = null,
    val markers: List<Marker> = emptyList(),
    val trickplay: Trickplay? = null,
    /** The quality level the stream started at, after the ceiling; empty from older servers. */
    val quality: String = "",
)

@Serializable
data class SubtitleStyle(
    /** Percent of the normal size, 50 to 200. */
    val size: Int = 100,
    /** Gap under the lowest line, percent of the picture's height, 0 to 40. */
    val position: Int = 8,
    /** white, yellow, cyan or green */
    val color: String = "white",
    /** Opacity of a dark box behind the text, 0 for none. */
    val background: Int = 0,
    /** Dark edge and shadow around the letters. */
    val outline: Boolean = true,
    /** sans, serif or mono */
    val font: String = "sans",
)

@Serializable
data class Prefs(
    val audioLanguage: String = "",
    val subtitleLanguage: String = "",
    val subtitleMode: String = "",
    val subtitleStyle: SubtitleStyle? = null,
    val serverSubtitleStyle: SubtitleStyle? = null,
    /** Unwatched episodes come with only their number and a blurred picture. */
    val hideSpoilers: Boolean = false,
    /** Show and season pages list aired episodes the library lacks. */
    val showMissingEpisodes: Boolean = false,
    /** Episodes in a row without input before "Are you still watching?"; 0 never asks. */
    val stillWatchingAfter: Int = 3,
    /** Lengths of the player's skip back and skip forward, in seconds (5 to 60). */
    val skipBackSeconds: Int = 10,
    val skipForwardSeconds: Int = 10,
    /** Quality level ids; "" is original (defaults) or none (ceilings). */
    val defaultQualityHome: String = "",
    val defaultQualityAway: String = "",
    val maxQualityHome: String = "",
    val maxQualityAway: String = "",
    /** This connection counts as the home network. */
    val homeNetwork: Boolean = false,
) {
    /** The look to draw subtitles in: the person's own, else the server's, else the default. */
    val effectiveSubtitleStyle: SubtitleStyle
        get() = subtitleStyle ?: serverSubtitleStyle ?: SubtitleStyle()
}

@Serializable
data class ProgressRequest(val positionMs: Long, val durationMs: Long? = null)

@Serializable
data class StopRequest(val playId: String, val sessionId: String? = null, val positionMs: Long)

@Serializable
internal data class ErrorBody(val error: ErrorDetail? = null)

@Serializable
internal data class ErrorDetail(val code: String = "", val message: String = "")

/** An entry of the person's watchlist: a library title ([card]) or one still waiting for the library. */
@Serializable
data class WatchlistEntry(
    val id: String,
    val kind: String = "",
    val title: String = "",
    val itemId: String? = null,
    val card: Card? = null,
    val tmdbId: Int? = null,
    val year: Int? = null,
    /** An absolute address (TMDb); load it without the sign-in header. */
    val posterUrl: String? = null,
    val addedAt: String = "",
    /** It was waiting for the library and has come. */
    val arrived: Boolean = false,
)

@Serializable
data class Watchlist(val items: List<WatchlistEntry> = emptyList())

/** Aired episodes of a show or season that the library lacks. */
@Serializable
data class MissingEpisodes(
    /** False unless the person switched showMissingEpisodes on. */
    val enabled: Boolean = false,
    /** TMDb could not be asked. */
    val unavailable: Boolean = false,
    val seasons: List<MissingSeason> = emptyList(),
)

@Serializable
data class MissingSeason(val season: Int = 0, val episodes: List<MissingEpisode> = emptyList())

@Serializable
data class MissingEpisode(val number: Int = 0, val title: String? = null, val airDate: String? = null)

/** A message an admin sent, shown over the player. */
@Serializable
data class Announcement(val id: String = "", val title: String = "", val body: String? = null)
