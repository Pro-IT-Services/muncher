package tv.muncher.core.playback

import tv.muncher.core.api.Trickplay

/**
 * Seeking with a remote: holding left or right moves a target along the progress line, faster
 * the longer the key is held, and letting go jumps there once. A short press moves [base]
 * (10 seconds). The same rules as the Samsung app (apps/tizen/src/player/Player.tsx).
 *
 * [now] gives the time in milliseconds (a clock that tests can set).
 */
class Scrubber(private val now: () -> Long) {
    private var target = 0L
    private var started = 0L
    private var last = 0L
    private var dir = 0

    /** The place being moved to, or null when not seeking. */
    var active: Long? = null
        private set

    /**
     * One key press or repeat. [from] is the playback position when seeking starts, [end] the
     * last place it may go (0 for unknown). Returns the new target, or null when a repeat came
     * too soon after the last step (remotes repeat a held key many times a second).
     */
    fun step(direction: Int, base: Long, repeat: Boolean, from: Long, end: Long): Long? {
        val t = now()
        val limit = if (end > 0) end else Long.MAX_VALUE
        if (active == null || direction != dir) {
            target = ((active ?: from) + direction * base).coerceIn(0, limit)
            started = t
            last = t
            dir = direction
        } else {
            if (repeat && t - last < MIN_STEP_GAP_MS) return null
            target = (target + direction * stepFor(t - started, base)).coerceIn(0, limit)
            last = t
        }
        active = target
        return target
    }

    /** Letting go: the place to jump to, or null when not seeking. */
    fun commit(): Long? {
        val t = active ?: return null
        active = null
        return t
    }

    companion object {
        const val MIN_STEP_GAP_MS = 150L

        /** 10 s steps at first, then 30 s after a second, 1 min after 2.5 s, 2 min after 5 s, 5 min after 8 s. */
        fun stepFor(heldMs: Long, base: Long): Long = when {
            heldMs < 1_000 -> base
            heldMs < 2_500 -> maxOf(base, 30_000)
            heldMs < 5_000 -> 60_000
            heldMs < 8_000 -> 120_000
            else -> 300_000
        }
    }
}

/** Where the seek thumbnail for a place is: which sheet, and the column and row in it. */
data class ThumbSpot(val sheet: Int, val col: Int, val row: Int)

object Thumbnails {
    fun locate(tp: Trickplay, atMs: Long): ThumbSpot {
        val idx = (atMs / maxOf(1L, tp.intervalMs)).toInt().coerceIn(0, maxOf(0, tp.count - 1))
        val per = maxOf(1, tp.cols * tp.rows)
        val inSheet = idx % per
        return ThumbSpot(sheet = idx / per, col = inSheet % maxOf(1, tp.cols), row = inSheet / maxOf(1, tp.cols))
    }
}
