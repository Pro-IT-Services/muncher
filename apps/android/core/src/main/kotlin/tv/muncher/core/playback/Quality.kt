package tv.muncher.core.playback

import tv.muncher.core.api.Prefs

/**
 * How good a picture the person wants. The fixed levels are the server's (the web player's),
 * sent by their id as `quality`. Auto sends none, so the server starts at the person's default
 * for this connection, says which level that was ([tv.muncher.core.api.PlaybackStart.quality]),
 * and Auto steps down from there by itself when the stream can't keep up ([StallWatch]).
 */
data class Quality(
    /** The server's level id, kept in the device's settings. */
    val id: String,
    val label: String,
    /** Bits per second, for stepping down by the measured speed; 0 for no limit. */
    val maxBitrate: Long,
) {
    /** What the playback request sends: the level, or null for Auto. */
    val requestId: String? get() = id.takeIf { this != AUTO }

    companion object {
        val AUTO = Quality("auto", "Auto", 0)
        val ORIGINAL = Quality("original", "Original", 0)

        /** The levels Auto steps down through, best first. */
        val LADDER = listOf(
            Quality("1080p", "1080p · 8 Mbit/s", 9_000_000),
            Quality("720p", "720p · 4 Mbit/s", 4_500_000),
            Quality("720p-low", "720p · 2 Mbit/s", 2_200_000),
            Quality("480p", "480p · 1 Mbit/s", 1_100_000),
        )

        /** The server's levels, best first. */
        val LEVELS = listOf(ORIGINAL) + LADDER

        /** Everything the player can offer, in order. */
        val ALL = listOf(AUTO) + LEVELS

        /** Ids saved by earlier versions of the app. */
        private val OLD_IDS = mapOf("1080p8" to "1080p", "720p4" to "720p", "720p2" to "720p-low", "480p1" to "480p")

        /** A saved choice: Auto, a level, or an old id mapped to its level; Auto when unknown. */
        fun named(id: String?): Quality {
            val current = OLD_IDS[id] ?: id
            return ALL.firstOrNull { it.id == current } ?: AUTO
        }

        /** A level the server named ("" is original); null when it named none or one unknown here. */
        fun level(id: String?): Quality? = when {
            id == null -> null
            id.isEmpty() -> ORIGINAL
            else -> LEVELS.firstOrNull { it.id == id }
        }

        /** The ceiling for this connection: home's when the server says it is the home network. */
        fun ceiling(prefs: Prefs?): String = when {
            prefs == null -> ""
            prefs.homeNetwork -> prefs.maxQualityHome
            else -> prefs.maxQualityAway
        }

        /** The levels allowed under [ceiling] ("" or unknown: no ceiling), best first. */
        fun allowed(ceiling: String?): List<Quality> {
            val top = LEVELS.indexOfFirst { it.id == ceiling }
            return if (top <= 0) LEVELS else LEVELS.drop(top)
        }

        /** What the player offers: Auto, then the levels under the ceiling. */
        fun offered(ceiling: String?): List<Quality> = listOf(AUTO) + allowed(ceiling)

        /** [q] if the ceiling allows it, else the best level it allows. Auto stays Auto. */
        fun within(q: Quality, ceiling: String?): Quality {
            if (q == AUTO) return q
            val ok = allowed(ceiling)
            return if (q in ok) q else ok.first()
        }

        /**
         * The level the server starts Auto at: the person's default for this connection ("" is
         * original), not above the ceiling. Null without preferences.
         */
        fun startLevel(prefs: Prefs?): Quality? {
            prefs ?: return null
            val default = level(if (prefs.homeNetwork) prefs.defaultQualityHome else prefs.defaultQualityAway) ?: ORIGINAL
            return within(default, ceiling(prefs))
        }

        /**
         * The level below [current] (null: no limit yet) for a stream that keeps stalling: the
         * best one that fits in 80% of the measured speed, else the next one down. Null when
         * there is nothing lower.
         */
        fun lower(current: Quality?, measuredBps: Long?): Quality? {
            val below = LADDER.filter { current == null || current.maxBitrate == 0L || it.maxBitrate < current.maxBitrate }
            val next = below.firstOrNull() ?: return null
            if (measuredBps == null || measuredBps <= 0) return next
            return below.firstOrNull { it.maxBitrate <= measuredBps * 0.8 } ?: below.last()
        }
    }
}

/**
 * Watches a stream for stalls, for Auto quality: two stalls within a minute, or one that lasts
 * 6 seconds, mean the connection can't keep up. Waiting just after a start or a seek doesn't
 * count. Times are milliseconds on any steady clock.
 */
class StallWatch {
    private var quietUntil = 0L
    private val stalls = ArrayDeque<Long>()
    private var stallingSince: Long? = null

    /** A new stream started, or the person moved in it. */
    fun started(now: Long) {
        quietUntil = now + GRACE
        stallingSince = null
    }

    /** The new stream after a quality change: forget the old stalls too. */
    fun reset(now: Long) {
        stalls.clear()
        started(now)
    }

    /** Call on every check with whether the player is waiting for data. True when the quality should go down. */
    fun update(waiting: Boolean, now: Long): Boolean {
        if (!waiting) { stallingSince = null; return false }
        if (now < quietUntil) return false
        val since = stallingSince
        if (since == null) {
            stallingSince = now
            stalls.removeAll { now - it >= WINDOW }
            stalls.addLast(now)
            return stalls.size >= 2
        }
        return now - since >= LONG
    }

    companion object {
        const val WINDOW = 60_000L
        const val LONG = 6_000L
        const val GRACE = 5_000L
    }
}
