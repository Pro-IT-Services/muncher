package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Test
import tv.muncher.core.api.Prefs
import tv.muncher.core.api.SubtitleStyle
import tv.muncher.core.playback.SubtitleLook

class SubtitleLookTest {
    @Test fun ownLookWinsOverTheServers() {
        val prefs = Prefs(subtitleStyle = SubtitleStyle(color = "yellow"), serverSubtitleStyle = SubtitleStyle(color = "cyan"))
        assertEquals(0xFFFFE14DL, SubtitleLook.from(prefs.effectiveSubtitleStyle).textColor)
        assertEquals(0xFF5EE7FFL, SubtitleLook.from(Prefs(serverSubtitleStyle = SubtitleStyle(color = "cyan")).effectiveSubtitleStyle).textColor)
    }

    @Test fun sizePositionAndBackground() {
        val look = SubtitleLook.from(SubtitleStyle(size = 150, position = 12, background = 50, outline = false, font = "serif"))
        assertEquals(0.075f, look.textSizeFraction, 0.0001f)
        assertEquals(0.12f, look.bottomFraction, 0.0001f)
        assertEquals(127L shl 24, look.backgroundColor)
        assertEquals("serif", look.font)
    }

    @Test fun outOfRangeValuesAreClamped() {
        val look = SubtitleLook.from(SubtitleStyle(size = 500, position = -3, background = 300, font = "comic"))
        assertEquals(0.1f, look.textSizeFraction, 0.0001f)
        assertEquals(0f, look.bottomFraction, 0.0001f)
        assertEquals(255L shl 24, look.backgroundColor)
        assertEquals("sans", look.font)
    }
}
