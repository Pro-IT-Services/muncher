package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import tv.muncher.core.api.Card
import tv.muncher.core.playback.Autoplay

class AutoplayTest {
    @Test fun asksAfterTheSetNumberOfEpisodesInARow() {
        val a = Autoplay()
        a.entered("e1")
        assertFalse(a.shouldAsk(3)) // 1 in a row
        a.counted("e2"); a.entered("e2")
        assertFalse(a.shouldAsk(3)) // 2
        a.counted("e3"); a.entered("e3")
        assertTrue(a.shouldAsk(3)) // the third would start by itself: ask
        assertFalse(a.shouldAsk(0)) // 0 never asks
        assertTrue(a.shouldAsk(1))
    }

    @Test fun inputOrAnotherWayInStartsAgain() {
        val a = Autoplay()
        a.counted("e2"); a.entered("e2")
        a.counted("e3"); a.entered("e3")
        a.input()
        assertEquals(0, a.run)
        a.counted("e4")
        a.entered("m1") // opened from Home, not by the countdown
        assertEquals(0, a.run)
        a.counted("e5"); a.entered("e5")
        assertEquals(1, a.run)
        a.entered("e5") // the same episode again, from its page
        assertEquals(0, a.run)
    }

    @Test fun upNextLabel() {
        assertEquals("S1:E2 · The Hunt", Autoplay.label(Card("e", "episode", "The Hunt", parentIndexNumber = 1, indexNumber = 2)))
        assertEquals("E7 · Episode 7", Autoplay.label(Card("e", "episode", "Episode 7", indexNumber = 7)))
    }
}
