package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Test
import tv.muncher.core.api.Prefs
import tv.muncher.core.api.Stream
import tv.muncher.core.playback.TrackChoice
import tv.muncher.core.playback.Tracks

class TracksTest {
    private val streams = listOf(
        Stream("v", kind = "video"),
        Stream("a-en", kind = "audio", language = "eng", default = true, channels = 6),
        Stream("a-sk", kind = "audio", language = "slk", channels = 2),
        Stream("s-en-forced", kind = "subtitle", language = "eng", forced = true),
        Stream("s-en", kind = "subtitle", language = "eng"),
        Stream("s-sk", kind = "subtitle", language = "slk"),
    )

    @Test fun forcedOnlyByDefault() {
        assertEquals(TrackChoice("", "s-en-forced"), Tracks.defaults(streams, null))
    }

    @Test fun alwaysPrefersTheSubtitleLanguage() {
        val prefs = Prefs(subtitleMode = "always", subtitleLanguage = "slk")
        assertEquals(TrackChoice("", "s-sk"), Tracks.defaults(streams, prefs))
    }

    @Test fun audioLanguageAndOff() {
        val prefs = Prefs(audioLanguage = "slk", subtitleMode = "off")
        assertEquals(TrackChoice("a-sk", ""), Tracks.defaults(streams, prefs))
    }

    @Test fun labels() {
        assertEquals("English, 5.1", Tracks.label(streams[1]))
        assertEquals("English, forced", Tracks.label(streams[3]))
        assertEquals("Slovak", Tracks.label(streams[5]))
        assertEquals("Czech", Tracks.languageName("cze"))
        assertEquals("German", Tracks.languageName("de"))
        assertEquals("XYZ", Tracks.languageName("xyz"))
        assertEquals("Slovak, forced", Tracks.label(Stream("x", kind = "subtitle", language = "slo", title = "Slovak (Forced)", forced = true)))
        assertEquals("English, SDH", Tracks.label(Stream("y", kind = "subtitle", language = "eng", title = "English SDH")))
        assertEquals("English, Commentary, stereo", Tracks.label(Stream("z", kind = "audio", language = "eng", title = "Commentary", channels = 2)))
    }
}
