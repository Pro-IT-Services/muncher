package tv.muncher.core

import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.Stream
import tv.muncher.core.api.Version
import tv.muncher.core.playback.Tracks
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

/**
 * What a movie's or show's page says about it, worked out once for every app (the Samsung app
 * follows the same rules in apps/tizen/src/details.ts).
 */
object Details {

    /** Genres in the viewer's language when the server has them. */
    fun genres(item: ItemDetail, max: Int = 3): List<String> =
        item.genres.take(max).map { item.genreNames[it] ?: it }

    /**
     * When playback would end if started now: "ends at 22:14" from the time left (or the whole
     * runtime). Null without a runtime.
     */
    fun endsAt(item: ItemDetail, nowMs: Long, zone: ZoneId = ZoneId.systemDefault()): String? {
        val runtime = item.runtimeMs ?: return null
        if (runtime <= 0) return null
        val left = (runtime - (item.userData?.positionMs ?: 0)).coerceAtLeast(0)
        val at = Instant.ofEpochMilli(nowMs + left).atZone(zone)
        return "ends at " + at.format(DateTimeFormatter.ofPattern("H:mm"))
    }

    /** The line under the title: year, genres, runtime, age rating. */
    fun meta(item: ItemDetail): List<String> = listOfNotNull(
        item.year?.toString(),
        genres(item).joinToString(", ").ifEmpty { null },
        item.runtimeMs?.takeIf { it > 0 }?.let { Format.duration(it) },
        item.contentRating.ifEmpty { null },
    )

    /** A score from another site: "IMDb" and "7.9". */
    data class Score(val source: String, val value: String)

    /** Scores from other sites, best known first: IMDb 7.9, Rotten Tomatoes 91%, else TMDb 8.0. */
    fun scores(item: ItemDetail): List<Score> {
        val out = mutableListOf<Score>()
        fun one(v: Double) = "%.1f".format(Locale.ROOT, v)
        val imdb = item.ratings.firstOrNull { it.source == "imdb" }
        imdb?.let { out += Score("IMDb", one(it.value)) }
        item.ratings.firstOrNull { it.source == "rotten_tomatoes" }?.let { out += Score("Rotten Tomatoes", "${it.value.toInt()}%") }
        item.ratings.firstOrNull { it.source == "metacritic" }?.let { out += Score("Metacritic", "${it.value.toInt()}") }
        if (imdb == null) item.communityRating?.takeIf { it > 0 }?.let { out += Score("TMDb", one(it)) }
        return out
    }

    /** One line of the people behind it: "Directed by" and the names. */
    data class CreditLine(val label: String, val names: String)

    /** Directed by, Written by (Created by for shows), and the network (shows) or studio. */
    fun credits(item: ItemDetail): List<CreditLine> {
        fun names(vararg roles: String) = item.crew.filter { c -> roles.any { c.role.equals(it, ignoreCase = true) } }
            .map { it.name }.distinct().take(3)
        val out = mutableListOf<CreditLine>()
        names("director").takeIf { it.isNotEmpty() }?.let { out += CreditLine("Directed by", it.joinToString(", ")) }
        names("writer", "screenplay", "creator").takeIf { it.isNotEmpty() }?.let {
            out += CreditLine(if (item.kind == "show") "Created by" else "Written by", it.joinToString(", "))
        }
        // A show's network first (where it aired), else the studios that made it.
        val nets = if (item.kind == "show") item.networks else emptyList()
        val names = if (nets.isNotEmpty()) nets.take(2) else item.studios.take(2)
        if (names.isNotEmpty()) out += CreditLine(if (nets.isNotEmpty()) "Network" else "Studio", names.joinToString(", "))
        return out
    }

    /** A version's name in the version menu: its label, else "4K Dolby Vision", "1080p". */
    fun versionName(v: Version, index: Int): String =
        v.label.ifEmpty { listOfNotNull(resolution(v.width, v.height), hdr(v.hdrFormat)).joinToString(" ").ifEmpty { "Version ${index + 1}" } }

    /** "Slovak, stereo · Slovak subtitles": what will play, under the buttons. */
    fun choiceLine(streams: List<Stream>, audioId: String, subtitleId: String): String {
        val audios = streams.filter { it.kind == "audio" }
        val a = audios.firstOrNull { it.id == audioId } ?: audios.firstOrNull { it.default } ?: audios.firstOrNull()
        val sub = streams.firstOrNull { it.id == subtitleId }
        return listOfNotNull(a?.let { Tracks.label(it) }, sub?.let { "${Tracks.label(it)} subtitles" } ?: "No subtitles").joinToString("  ·  ")
    }

    /** Picture and sound of a version: "4K", "Dolby Vision", "5.1 Dolby Digital Plus", "Subtitles: Slovak, English". */
    fun badges(version: Version?): List<String> {
        if (version == null) return emptyList()
        val streams = version.files.firstOrNull()?.streams.orEmpty()
        val out = mutableListOf<String>()
        resolution(version.width, version.height)?.let { out += it }
        hdr(version.hdrFormat)?.let { out += it }
        streams.filter { it.kind == "audio" }.maxByOrNull { it.channels }?.let { out += audio(it) }
        val subs = streams.filter { it.kind == "subtitle" }.map { Tracks.languageName(it.language) }.filter { it.isNotEmpty() }.distinct()
        if (subs.isNotEmpty()) out += "Subtitles: " + subs.take(3).joinToString(", ") + if (subs.size > 3) " +${subs.size - 3}" else ""
        return out
    }

    fun resolution(width: Int, height: Int): String? = when {
        width >= 3200 || height >= 1700 -> "4K"
        width >= 1800 || height >= 1000 -> "1080p"
        width >= 1200 || height >= 700 -> "720p"
        width > 0 -> "SD"
        else -> null
    }

    fun hdr(format: String): String? {
        val f = format.lowercase()
        return when {
            f.isEmpty() -> null
            "dolby vision" in f || "dovi" in f -> "Dolby Vision"
            "hdr10+" in f -> "HDR10+"
            "hlg" in f -> "HLG"
            else -> "HDR10"
        }
    }

    fun audio(s: Stream): String {
        val ch = when (s.channels) {
            0 -> null
            1 -> "Mono"
            2 -> "Stereo"
            6 -> "5.1"
            8 -> "7.1"
            else -> "${s.channels} ch"
        }
        val atmos = "atmos" in (s.title + " " + s.profile).lowercase() || "joc" in s.profile.lowercase()
        val codec = when (s.codec.lowercase()) {
            "eac3" -> if (atmos) "Dolby Atmos" else "Dolby Digital Plus"
            "ac3" -> "Dolby Digital"
            "truehd" -> if (atmos) "Dolby Atmos" else "Dolby TrueHD"
            "dts" -> if ("hd ma" in s.profile.lowercase() || "dts-hd" in s.profile.lowercase()) "DTS-HD MA" else "DTS"
            "flac" -> "FLAC"
            "opus" -> "Opus"
            "aac" -> "AAC"
            "mp3" -> "MP3"
            else -> s.codec.uppercase()
        }
        return listOfNotNull(ch, codec).joinToString(" ")
    }
}
