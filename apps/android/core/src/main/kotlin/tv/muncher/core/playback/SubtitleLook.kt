package tv.muncher.core.playback

import tv.muncher.core.api.SubtitleStyle

/**
 * A person's subtitle look (Account → Subtitles on the web, or the server's) turned into what a
 * player's subtitle view needs. Colours are ARGB. Sizes are fractions of the video's height, the
 * way Media3's SubtitleView and AVKit measure them.
 */
data class SubtitleLook(
    val textColor: Long,
    val backgroundColor: Long,
    /** Text height as a fraction of the video height. */
    val textSizeFraction: Float,
    /** Gap under the lowest line as a fraction of the video height. */
    val bottomFraction: Float,
    val outline: Boolean,
    /** sans, serif or mono */
    val font: String,
) {
    companion object {
        /** The web player's normal size: 5 % of the picture's height at 100 %. */
        const val NORMAL_SIZE = 0.05f

        fun from(style: SubtitleStyle): SubtitleLook {
            val text = when (style.color) {
                "yellow" -> 0xFFFFE14DL
                "cyan" -> 0xFF5EE7FFL
                "green" -> 0xFF7DFF8AL
                else -> 0xFFFFFFFFL
            }
            val alpha = (style.background.coerceIn(0, 100) * 255 / 100).toLong()
            return SubtitleLook(
                textColor = text,
                backgroundColor = (alpha shl 24),
                textSizeFraction = NORMAL_SIZE * style.size.coerceIn(50, 200) / 100f,
                bottomFraction = style.position.coerceIn(0, 40) / 100f,
                outline = style.outline,
                font = style.font.takeIf { it in setOf("sans", "serif", "mono") } ?: "sans",
            )
        }
    }
}
