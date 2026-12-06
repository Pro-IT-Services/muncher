package tv.muncher.tv.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.unit.dp

/** The line icons from the design canvas (24 × 24, 2 px strokes), drawn in the current colour. */
object Icons {
    private fun stroke(name: String, vararg paths: String) = ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).apply {
        paths.forEach {
            addPath(
                pathData = PathParser().parsePathString(it).toNodes(),
                stroke = SolidColor(Color.White),
                strokeLineWidth = 2f,
                strokeLineCap = StrokeCap.Round,
                strokeLineJoin = StrokeJoin.Round,
            )
        }
    }.build()

    private fun fill(name: String, vararg paths: String) = ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).apply {
        paths.forEach { addPath(pathData = PathParser().parsePathString(it).toNodes(), fill = SolidColor(Color.White)) }
    }.build()

    val Search = stroke("search", "M11 4a7 7 0 1 0 0 14a7 7 0 1 0 0-14z", "M20 20l-4-4")
    val Home = stroke("home", "M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z")
    val Movies = stroke("movies", "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z", "M7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4")
    val Shows = stroke("shows", "M5 6h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2z", "M8 3l4 3 4-3")
    val Star = stroke("star", "M12 3l2.6 5.6L20 9.5l-4 4 1 5.8-5-2.8-5 2.8 1-5.8-4-4 5.4-.9z")
    val Settings = stroke("settings", "M12 9a3 3 0 1 0 0 6a3 3 0 1 0 0-6z", "M12 2v3M12 19v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M2 12h3M19 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1")
    val Check = stroke("check", "M5 12l5 5 9-10")
    val Close = stroke("close", "M6 6l12 12M18 6L6 18")
    val Subtitles = stroke("subtitles", "M5 5h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z", "M7 13h4M13 13h4M7 16h10")
    val Audio = stroke("audio", "M4 10v4M8 7v10M12 4v16M16 8v8M20 10v4")
    val Quality = stroke("quality", "M21 4h-7M10 4H3M21 12h-9M8 12H3M21 20h-5M12 20H3M14 2v4M8 10v4M16 18v4")
    private const val HEART = "M12 20s-7.5-4.6-7.5-10.2A4.3 4.3 0 0 1 12 7a4.3 4.3 0 0 1 7.5 2.8C19.5 15.4 12 20 12 20z"
    val Heart = stroke("heart", HEART)
    val HeartFilled = fill("heartFilled", HEART)
    val Tracks = stroke("tracks", "M4 5h16a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H9l-5 4V6a1 1 0 0 1 1-1z", "M8 10h3M13 10h3M8 13h8")
    val Play = fill("play", "M7 4l13 8-13 8z")
    val Pause = fill("pause", "M6 5h4v14H6zM14 5h4v14h-4z")
    val Skip = fill("skip", "M5 5l8 7-8 7zM13 5l8 7-8 7z")
    private const val THUMB_UP = "M7 11l4-8c1.7 0 3 1.3 3 3v3h5a2 2 0 0 1 2 2.3l-1.2 7A2 2 0 0 1 17.8 20H7z"
    private const val CUFF_UP = "M3 11h4v9H3z"
    private const val THUMB_DOWN = "M7 13l4 8c1.7 0 3-1.3 3-3v-3h5a2 2 0 0 0 2-2.3l-1.2-7A2 2 0 0 0 17.8 4H7z"
    private const val CUFF_DOWN = "M3 4h4v9H3z"
    val ThumbUp = stroke("thumbUp", THUMB_UP, CUFF_UP)
    val ThumbUpFilled = fill("thumbUpFilled", THUMB_UP, CUFF_UP)
    val ThumbDown = stroke("thumbDown", THUMB_DOWN, CUFF_DOWN)
    val ThumbDownFilled = fill("thumbDownFilled", THUMB_DOWN, CUFF_DOWN)
    private const val BOOKMARK = "M6 3h12a1 1 0 0 1 1 1v17l-7-4.5L5 21V4a1 1 0 0 1 1-1z"
    val Bookmark = stroke("bookmark", BOOKMARK)
    val BookmarkFilled = fill("bookmarkFilled", BOOKMARK)
}
