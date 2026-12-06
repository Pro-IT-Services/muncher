package tv.muncher.core

import tv.muncher.core.api.Card

/** Short texts shown under cards and in the player, the same wording as the web app. */
object Format {

    /** "1 h 09 min", "23 min", "45 s". */
    fun duration(ms: Long): String {
        val totalMin = ms / 60_000
        return when {
            ms < 60_000 -> "${ms / 1000} s"
            totalMin < 60 -> "$totalMin min"
            else -> "${totalMin / 60} h %02d min".format(totalMin % 60)
        }
    }

    /** "1:02:13" or "4:05" for a position in the player. */
    fun clock(ms: Long): String {
        val s = (ms / 1000).coerceAtLeast(0)
        val h = s / 3600
        val m = (s % 3600) / 60
        val sec = s % 60
        return if (h > 0) "%d:%02d:%02d".format(h, m, sec) else "%d:%02d".format(m, sec)
    }

    /** "S2 E4", or null for anything that is not an episode. */
    fun episodeCode(card: Card): String? {
        if (card.kind != "episode") return null
        val s = card.parentIndexNumber ?: return card.indexNumber?.let { "E$it" }
        val e = card.indexNumber ?: return "S$s"
        return "S$s E$e"
    }

    /** What is left to watch, or null when the card was not started. */
    fun timeLeft(card: Card): String? {
        val runtime = card.runtimeMs ?: return null
        if (card.positionMs <= 0 || runtime <= 0) return null
        return "${duration((runtime - card.positionMs).coerceAtLeast(0))} left"
    }

    /** The line under a card: "S2 E4, 23 min left", "1 h 09 min left", "2024". */
    fun cardLine(card: Card): String {
        val parts = listOfNotNull(episodeCode(card), timeLeft(card))
        if (parts.isNotEmpty()) return parts.joinToString(", ")
        return card.year?.toString() ?: ""
    }

    /** How far through, 0 to 1. */
    fun progress(card: Card): Float {
        val runtime = card.runtimeMs ?: return 0f
        if (runtime <= 0) return 0f
        return (card.positionMs.toFloat() / runtime).coerceIn(0f, 1f)
    }
}
