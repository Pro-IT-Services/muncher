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
)

@Serializable
data class SignedIn(
    val token: String = "",
    val user: User? = null,
    val deviceId: String = "",
)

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

@Serializable
data class UserData(
    val played: Boolean = false,
    val playCount: Int = 0,
    val positionMs: Long = 0,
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
data class ItemDetail(
    val id: String,
    val kind: String,
    val libraryId: String = "",
    val title: String = "",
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
