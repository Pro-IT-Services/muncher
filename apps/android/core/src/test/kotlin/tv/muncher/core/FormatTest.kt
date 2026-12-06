package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Test
import tv.muncher.core.api.Card

class FormatTest {
    @Test fun durations() {
        assertEquals("45 s", Format.duration(45_000))
        assertEquals("23 min", Format.duration(23 * 60_000L))
        assertEquals("1 h 09 min", Format.duration(69 * 60_000L))
    }

    @Test fun clock() {
        assertEquals("4:05", Format.clock(245_000))
        assertEquals("1:02:13", Format.clock(3_733_000))
    }

    @Test fun cardLines() {
        assertEquals("2024", Format.cardLine(Card("m", "movie", year = 2024)))
        assertEquals("1 h 09 min left", Format.cardLine(Card("m", "movie", year = 2024, runtimeMs = 7_860_000, positionMs = 3_720_000)))
        assertEquals("S1 E7", Format.cardLine(Card("e", "episode", parentIndexNumber = 1, indexNumber = 7)))
    }

    @Test fun progressIsClamped() {
        assertEquals(0.5f, Format.progress(Card("m", "movie", runtimeMs = 100, positionMs = 50)))
        assertEquals(1f, Format.progress(Card("m", "movie", runtimeMs = 100, positionMs = 150)))
        assertEquals(0f, Format.progress(Card("m", "movie")))
    }
}
