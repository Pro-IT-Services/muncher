package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.PlaybackRequest
import tv.muncher.core.api.Prefs
import tv.muncher.core.playback.Quality
import tv.muncher.core.playback.StallWatch

class QualityTest {
    @Test fun autoStepsDownByTheMeasuredSpeed() {
        assertEquals("1080p", Quality.lower(null, null)?.id)
        assertEquals("1080p", Quality.lower(Quality.AUTO, 30_000_000)?.id)
        assertEquals("1080p", Quality.lower(Quality.ORIGINAL, null)?.id)
        assertEquals("720p-low", Quality.lower(null, 4_000_000)?.id)
        assertEquals("720p", Quality.lower(Quality.named("1080p"), 20_000_000)?.id)
        assertEquals("480p", Quality.lower(null, 500_000)?.id)
        assertNull(Quality.lower(Quality.named("480p"), null))
    }

    @Test fun oldSavedIdsMapToTheServersLevels() {
        assertEquals("1080p", Quality.named("1080p8").id)
        assertEquals("720p", Quality.named("720p4").id)
        assertEquals("720p-low", Quality.named("720p2").id)
        assertEquals("480p", Quality.named("480p1").id)
        assertEquals("720p · 2 Mbit/s", Quality.named("720p-low").label)
        assertEquals(Quality.ORIGINAL, Quality.named("original"))
        assertEquals(Quality.AUTO, Quality.named("nonsense"))
        assertEquals(Quality.AUTO, Quality.named(null))
    }

    @Test fun levelsTheServerNames() {
        assertEquals(Quality.ORIGINAL, Quality.level(""))
        assertEquals("720p", Quality.level("720p")?.id)
        assertNull(Quality.level(null))
        assertNull(Quality.level("auto"))
    }

    @Test fun levelsAboveTheCeilingAreNotOffered() {
        assertEquals(Quality.ALL, Quality.offered(""))
        assertEquals(listOf("auto", "720p", "720p-low", "480p"), Quality.offered("720p").map { it.id })
        assertEquals(Quality.ALL, Quality.offered("original"))
        assertEquals(Quality.ALL, Quality.offered("unknown"))
        // Home's ceiling at home, away's elsewhere.
        val prefs = Prefs(maxQualityHome = "1080p", maxQualityAway = "480p", homeNetwork = true)
        assertEquals("1080p", Quality.ceiling(prefs))
        assertEquals("480p", Quality.ceiling(prefs.copy(homeNetwork = false)))
        assertEquals("", Quality.ceiling(null))
        assertEquals("720p", Quality.within(Quality.ORIGINAL, "720p").id)
        assertEquals("480p", Quality.within(Quality.named("480p"), "720p").id)
        assertEquals(Quality.AUTO, Quality.within(Quality.AUTO, "480p"))
    }

    @Test fun autoStartsAtTheDefaultUnderTheCeiling() {
        assertEquals(Quality.ORIGINAL, Quality.startLevel(Prefs(homeNetwork = true)))
        assertEquals("720p", Quality.startLevel(Prefs(defaultQualityAway = "720p"))?.id)
        assertEquals("480p", Quality.startLevel(Prefs(defaultQualityAway = "720p", maxQualityAway = "480p"))?.id)
        assertEquals("1080p", Quality.startLevel(Prefs(homeNetwork = true, defaultQualityAway = "480p", maxQualityHome = "1080p"))?.id)
        assertNull(Quality.startLevel(null))
    }

    @Test fun requestSendsTheLevelNotLimits() {
        val auto = MuncherClient.json.encodeToString(PlaybackRequest.serializer(), PlaybackRequest(startMs = 0, quality = Quality.AUTO.requestId))
        assertFalse(auto, auto.contains("quality") || auto.contains("maxBitrate") || auto.contains("maxWidth"))
        val fixed = MuncherClient.json.encodeToString(PlaybackRequest.serializer(), PlaybackRequest(quality = Quality.named("720p2").requestId))
        assertTrue(fixed, fixed.contains("\"quality\":\"720p-low\"") && !fixed.contains("maxBitrate"))
    }

    @Test fun missingPrefsDecodeToTheDefaults() {
        val p = MuncherClient.json.decodeFromString(Prefs.serializer(), """{"audioLanguage":"en"}""")
        assertEquals(3, p.stillWatchingAfter)
        assertEquals(10, p.skipBackSeconds)
        assertEquals(10, p.skipForwardSeconds)
        assertEquals("", p.maxQualityHome)
        assertFalse(p.hideSpoilers || p.showMissingEpisodes)
    }

    /** Feeds the watch: "s" a start or seek, "r" a reset, "wait" or "play" a check. Returns when it said to lower. */
    private fun lowersAt(vararg steps: Pair<String, Long>): List<Long> {
        val w = StallWatch()
        val out = mutableListOf<Long>()
        for ((what, t) in steps) when (what) {
            "s" -> w.started(t * 1000)
            "r" -> w.reset(t * 1000)
            else -> if (w.update(what == "wait", t * 1000)) out += t
        }
        return out
    }

    @Test fun stallsAfterTheStartCount() {
        assertEquals(listOf(40L), lowersAt("s" to 0, "wait" to 1, "play" to 6, "wait" to 10, "play" to 11, "wait" to 40))
    }

    @Test fun oneLongStallCounts() {
        assertEquals(listOf(16L), lowersAt("s" to 0, "wait" to 10, "wait" to 15, "wait" to 16))
    }

    @Test fun stallsFarApartAndSeeksDont() {
        assertEquals(emptyList<Long>(), lowersAt(
            "s" to 0, "wait" to 10, "play" to 11,
            "wait" to 80, "play" to 81,
            "s" to 100, "wait" to 102, "play" to 104,
            "r" to 120, "wait" to 130,
        ))
    }
}
