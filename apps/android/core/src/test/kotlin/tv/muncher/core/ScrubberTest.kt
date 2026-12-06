package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import tv.muncher.core.api.Trickplay
import tv.muncher.core.playback.Scrubber
import tv.muncher.core.playback.ThumbSpot
import tv.muncher.core.playback.Thumbnails

class ScrubberTest {
    private var clock = 0L
    private val s = Scrubber { clock }

    @Test fun aShortPressMovesTenSeconds() {
        assertEquals(70_000L, s.step(1, 10_000, repeat = false, from = 60_000, end = 0))
        assertEquals(70_000L, s.commit())
        assertNull(s.commit())
        assertEquals(50_000L, s.step(-1, 10_000, repeat = false, from = 60_000, end = 0))
    }

    @Test fun holdingSpeedsUpAndThinsRepeats() {
        s.step(1, 10_000, repeat = false, from = 0, end = 0) // 10 s
        clock = 100
        assertNull("a repeat 100 ms later is skipped", s.step(1, 10_000, repeat = true, from = 0, end = 0))
        clock = 200
        assertEquals(20_000L, s.step(1, 10_000, repeat = true, from = 0, end = 0))
        clock = 1_500
        assertEquals(50_000L, s.step(1, 10_000, repeat = true, from = 0, end = 0)) // +30 s
        clock = 3_000
        assertEquals(110_000L, s.step(1, 10_000, repeat = true, from = 0, end = 0)) // +1 min
        clock = 9_000
        assertEquals(410_000L, s.step(1, 10_000, repeat = true, from = 0, end = 0)) // +5 min
    }

    @Test fun staysInsideTheVideoAndTurnsAround() {
        assertEquals(0L, s.step(-1, 10_000, repeat = false, from = 3_000, end = 100_000))
        assertEquals(10_000L, s.step(1, 10_000, repeat = false, from = 3_000, end = 100_000)) // turning keeps the target
        assertEquals(100_000L, Scrubber { 0 }.step(1, 30_000, repeat = false, from = 90_000, end = 100_000))
    }

    @Test fun stepsGrowWithTime() {
        assertEquals(10_000L, Scrubber.stepFor(500, 10_000))
        assertEquals(30_000L, Scrubber.stepFor(1_200, 10_000))
        assertEquals(60_000L, Scrubber.stepFor(3_000, 10_000))
        assertEquals(120_000L, Scrubber.stepFor(6_000, 10_000))
        assertEquals(300_000L, Scrubber.stepFor(20_000, 10_000))
    }

    @Test fun thumbnailsAreFoundInTheirSheet() {
        val tp = Trickplay(width = 320, height = 180, intervalMs = 10_000, cols = 10, rows = 10, count = 1061, url = "/t/{n}.jpg")
        assertEquals(ThumbSpot(0, 0, 0), Thumbnails.locate(tp, 0))
        assertEquals(ThumbSpot(0, 3, 1), Thumbnails.locate(tp, 135_000)) // picture 13
        assertEquals(ThumbSpot(1, 0, 0), Thumbnails.locate(tp, 1_000_000)) // picture 100: the next sheet
        assertEquals(ThumbSpot(10, 0, 6), Thumbnails.locate(tp, 99_999_000)) // past the end: the last picture
    }
}
