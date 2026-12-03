package tv.muncher.core.playback

import tv.muncher.core.api.Prefs
import tv.muncher.core.api.Stream

/** The audio and subtitle tracks to start with; empty strings leave the choice to the file. */
data class TrackChoice(val audioId: String, val subtitleId: String)

object Tracks {

    private fun sameLanguage(a: String?, b: String?) =
        !a.isNullOrEmpty() && !b.isNullOrEmpty() && (a == b || a.take(2) == b.take(2))

    /**
     * The same rule as the web player: audio in the preferred language (else the file's
     * default); subtitles off, forced only, or always, preferring the subtitle language.
     */
    fun defaults(streams: List<Stream>, prefs: Prefs?): TrackChoice {
        val audios = streams.filter { it.kind == "audio" }
        val subs = streams.filter { it.kind == "subtitle" }
        val audio = prefs?.audioLanguage?.takeIf { it.isNotEmpty() }
            ?.let { lang -> audios.firstOrNull { sameLanguage(it.language, lang) }?.id } ?: ""
        val mode = prefs?.subtitleMode?.ifEmpty { null } ?: "forced"
        var subtitle = ""
        if (mode == "always") {
            val pick = subs.filter { !it.forced }
            val lang = prefs?.subtitleLanguage
            subtitle = (if (!lang.isNullOrEmpty()) pick.firstOrNull { sameLanguage(it.language, lang) } else pick.firstOrNull())?.id ?: ""
        }
        if (subtitle.isEmpty() && mode != "off") {
            val forced = subs.filter { it.forced }
            val audioLang = audios.firstOrNull { it.id == audio }?.language
                ?: (audios.firstOrNull { it.default } ?: audios.firstOrNull())?.language
            subtitle = (forced.firstOrNull { sameLanguage(it.language, audioLang) } ?: forced.firstOrNull())?.id ?: ""
        }
        return TrackChoice(audio, subtitle)
    }

    /** "Slovak", "English, forced", "English, commentary": a track's name in menus. */
    fun label(stream: Stream): String {
        val lang = languageName(stream.language)
        // Titles often repeat the language ("Slovak (Forced)"); keep only what they add.
        val title = stream.title.trim().let { t ->
            if (lang.isNotEmpty() && t.startsWith(lang, ignoreCase = true)) t.substring(lang.length) else t
        }.trim(' ', '(', ')', '-', ',').let { t -> if (t.equals("forced", ignoreCase = true) && stream.forced) "" else t }
        val extra = listOfNotNull(
            title.takeIf { it.isNotBlank() },
            "forced".takeIf { stream.forced },
            channels(stream).takeIf { stream.kind == "audio" },
        )
        return (listOf(lang.ifEmpty { if (stream.kind == "audio") "Audio" else "Subtitles" }) + extra).joinToString(", ")
    }

    private fun channels(s: Stream): String? = when (s.channels) {
        0 -> null
        1 -> "mono"
        2 -> "stereo"
        6 -> "5.1"
        8 -> "7.1"
        else -> "${s.channels} channels"
    }

    /** An ISO 639 code as an English name, or the code itself when unknown. */
    fun languageName(code: String): String {
        if (code.isEmpty() || code == "und") return ""
        val c = code.lowercase()
        val two = if (c.length == 2) c else bibliographic[c] ?: terminology[c]
        val name = two?.let { java.util.Locale.forLanguageTag(it).getDisplayLanguage(java.util.Locale.ENGLISH) }
        return if (name.isNullOrEmpty() || name.equals(two, ignoreCase = true)) code.uppercase() else name
    }

    /** ISO 639-2/T three-letter codes (slk, ces, deu) to two-letter ones. */
    private val terminology: Map<String, String> by lazy {
        java.util.Locale.getISOLanguages().associateBy { runCatching { java.util.Locale.forLanguageTag(it).isO3Language }.getOrDefault("") }
    }

    /** ISO 639-2/B codes video files often carry instead (slo, cze, ger). */
    private val bibliographic = mapOf(
        "alb" to "sq", "arm" to "hy", "baq" to "eu", "bur" to "my", "chi" to "zh", "cze" to "cs",
        "dut" to "nl", "fre" to "fr", "geo" to "ka", "ger" to "de", "gre" to "el", "ice" to "is",
        "mac" to "mk", "mao" to "mi", "may" to "ms", "per" to "fa", "rum" to "ro", "slo" to "sk",
        "tib" to "bo", "wel" to "cy",
    )
}
