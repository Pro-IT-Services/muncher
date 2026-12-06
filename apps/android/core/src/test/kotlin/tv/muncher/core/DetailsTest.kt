package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import tv.muncher.core.api.Credit
import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.MediaFile
import tv.muncher.core.api.Rating
import tv.muncher.core.api.Stream
import tv.muncher.core.api.UserData
import tv.muncher.core.api.Version
import java.time.ZoneId
import java.time.ZonedDateTime

class DetailsTest {
    private val odysea = ItemDetail(
        id = "m", kind = "movie", title = "Odysea", year = 2026, runtimeMs = 10_606_996, contentRating = "R",
        genres = listOf("Action", "Adventure", "Fantasy", "Drama"),
        genreNames = mapOf("Action" to "Akčný", "Adventure" to "Dobrodružný"),
        communityRating = 8.034,
        studios = listOf("Syncopy", "Universal Pictures", "Third"),
        crew = listOf(Credit(name = "Christopher Nolan", role = "director"), Credit(name = "Christopher Nolan", role = "writer")),
        userData = UserData(positionMs = 1_002_000),
    )

    @Test fun metaUsesTheViewersLanguage() {
        assertEquals(listOf("2026", "Akčný, Dobrodružný, Fantasy", "2 h 56 min", "R"), Details.meta(odysea))
    }

    @Test fun endsAtCountsWhatIsLeft() {
        val zone = ZoneId.of("Europe/Bratislava")
        val now = ZonedDateTime.of(2026, 12, 3, 20, 0, 0, 0, zone).toInstant().toEpochMilli()
        // 2 h 56 min 47 s runtime, 16 min 42 s watched: 2 h 40 min 5 s left.
        assertEquals("ends at 22:40", Details.endsAt(odysea, now, zone))
        assertNull(Details.endsAt(odysea.copy(runtimeMs = null), now, zone))
    }

    @Test fun scoresPreferImdbOverTmdb() {
        assertEquals(listOf(Details.Score("TMDb", "8.0")), Details.scores(odysea))
        val rated = odysea.copy(ratings = listOf(Rating("imdb", 7.94), Rating("rotten_tomatoes", 91.0)))
        assertEquals(listOf(Details.Score("IMDb", "7.9"), Details.Score("Rotten Tomatoes", "91%")), Details.scores(rated))
    }

    @Test fun creditsNameDirectorWriterAndStudios() {
        assertEquals(
            listOf(
                Details.CreditLine("Directed by", "Christopher Nolan"),
                Details.CreditLine("Written by", "Christopher Nolan"),
                Details.CreditLine("Studio", "Syncopy, Universal Pictures"),
            ),
            Details.credits(odysea),
        )
        val show = odysea.copy(kind = "show", crew = listOf(Credit(name = "Yukinobu Tatsu", role = "creator")), networks = listOf("MBS"))
        assertEquals(listOf(Details.CreditLine("Created by", "Yukinobu Tatsu"), Details.CreditLine("Network", "MBS")), Details.credits(show))
    }

    @Test fun badgesDescribePictureAndSound() {
        val v = Version(
            id = "v", width = 3840, height = 2160, hdrFormat = "Dolby Vision, HDR10",
            files = listOf(MediaFile(id = "f", streams = listOf(
                Stream("a1", kind = "audio", codec = "eac3", channels = 6, profile = "Dolby Digital Plus + Dolby Atmos"),
                Stream("a2", kind = "audio", codec = "aac", channels = 2),
                Stream("s1", kind = "subtitle", language = "slk"),
                Stream("s2", kind = "subtitle", language = "slk", forced = true),
                Stream("s3", kind = "subtitle", language = "eng"),
            ))),
        )
        assertEquals(listOf("4K", "Dolby Vision", "5.1 Dolby Atmos", "Subtitles: Slovak, English"), Details.badges(v))
        assertEquals("4K Dolby Vision", Details.versionName(v, 0))
        assertEquals("Slovak  ·  English subtitles", Details.choiceLine(v.files[0].streams.filter { it.kind != "audio" } + Stream("a", kind = "audio", language = "slk"), "", "s3"))
        assertEquals(listOf("1080p", "Stereo AAC"), Details.badges(Version(id = "w", width = 1920, height = 1080,
            files = listOf(MediaFile(id = "f", streams = listOf(Stream("a", kind = "audio", codec = "aac", channels = 2)))))))
    }
}
