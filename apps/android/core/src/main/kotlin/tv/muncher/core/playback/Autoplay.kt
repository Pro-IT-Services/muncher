package tv.muncher.core.playback

import tv.muncher.core.api.Card

/**
 * Episodes that started by themselves in a row, for "Are you still watching?". It lives as long
 * as the app, not one player screen: each episode opens a new one. Any key press or touch in the
 * player starts the count again, and so does playing anything any other way than the countdown.
 */
class Autoplay {
    /** Episodes the countdown started in a row with no input since. */
    var run = 0
        private set
    private var target = ""

    /** A player opened for [itemId]: unless the countdown started it, the count starts again. */
    fun entered(itemId: String) {
        if (target != itemId) run = 0
        target = ""
    }

    /** Someone pressed a key or touched the screen. */
    fun input() {
        run = 0
    }

    /** The countdown ran out and starts [itemId] by itself. */
    fun counted(itemId: String) {
        run++
        target = itemId
    }

    /** Whether to ask "Are you still watching?" instead of counting down ([after] 0: never). */
    fun shouldAsk(after: Int): Boolean = after > 0 && run + 1 >= after

    companion object {
        /** Seconds the Up next panel counts down. */
        const val COUNTDOWN = 10

        /** "S1:E2 · Title" for the Up next panel. */
        fun label(card: Card): String {
            val s = card.parentIndexNumber
            val e = card.indexNumber
            val code = when {
                s != null && e != null -> "S$s:E$e"
                e != null -> "E$e"
                else -> null
            }
            return listOfNotNull(code, card.title.ifEmpty { null }).joinToString(" · ")
        }
    }
}
