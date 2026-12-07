package tv.muncher.tv.ui

import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp
import androidx.tv.material3.MaterialTheme
import androidx.tv.material3.Typography
import androidx.tv.material3.darkColorScheme

/**
 * Muncher's colours and type for TV, from the design canvas's foundations board. Sizes there are
 * pixels on a 1920 × 1080 screen; Android TV lays out 960 × 540 dp, so they are halved here.
 */
object M {
    val Ground = Color(0xFF0E0F11)
    val Surface = Color(0xFF17191C)
    val Raised = Color(0xFF202328)
    val Line = Color(0xFF2E3238)
    val Paper = Color(0xFFEEF0F3)
    val PaperSoft = Color(0xFFD0D5DB)
    val Quiet = Color(0xFF9AA1AB)
    val Accent = Color(0xFF6E7BFF)
    val Ink = Color(0xFF0A0C26)
    val Ok = Color(0xFF6FCF8F)
    val Error = Color(0xFFFF7A6B)
    /** Unfocused buttons: paper at 12 %. */
    val Wash = Color(0x1FEEF0F3)
}

object Type {
    val title = TextStyle(fontSize = 50.sp, lineHeight = 48.sp, fontWeight = FontWeight.ExtraBold, letterSpacing = (-1.5).sp, color = M.Paper)
    val pageHeading = TextStyle(fontSize = 30.sp, fontWeight = FontWeight.ExtraBold, letterSpacing = (-0.8).sp, color = M.Paper)
    val rowHeading = TextStyle(fontSize = 16.sp, fontWeight = FontWeight.Bold, color = M.Paper)
    val body = TextStyle(fontSize = 15.sp, lineHeight = 21.sp, color = M.PaperSoft)
    val meta = TextStyle(fontSize = 14.sp, color = M.PaperSoft)
    val cardTitle = TextStyle(fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = M.PaperSoft)
    val caption = TextStyle(fontSize = 12.sp, color = M.Quiet)
    val button = TextStyle(fontSize = 14.sp, fontWeight = FontWeight.Bold)
}

@Composable
fun MuncherTheme(content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = darkColorScheme(
            primary = M.Accent,
            onPrimary = M.Ink,
            background = M.Ground,
            onBackground = M.Paper,
            surface = M.Surface,
            onSurface = M.Paper,
            surfaceVariant = M.Raised,
            onSurfaceVariant = M.Quiet,
            border = M.Line,
            error = M.Error,
        ),
        typography = Typography(bodyMedium = Type.body),
        content = content,
    )
}
