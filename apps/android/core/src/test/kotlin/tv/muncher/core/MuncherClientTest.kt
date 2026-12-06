package tv.muncher.core

import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import tv.muncher.core.api.ApiException
import tv.muncher.core.api.DeviceInfo
import tv.muncher.core.api.DeviceProfile
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.PlaybackRequest
import tv.muncher.core.api.announcement

class MuncherClientTest {
    private lateinit var server: MockWebServer
    private val device = DeviceInfo("dev-1", "Living room TV", "Muncher for Android TV", "0.1.0", "android-tv")

    @Before fun start() { server = MockWebServer(); server.start() }
    @After fun stop() { server.shutdown() }

    private fun client(token: String? = null) =
        MuncherClient(server.url("/"), token, OkHttpClient())

    private fun json(code: Int, body: String) =
        MockResponse().setResponseCode(code).setHeader("Content-Type", "application/json").setBody(body)

    @Test fun deviceSignInWaitsThenReturnsTheToken() = runTest {
        server.enqueue(json(200, """{"deviceCode":"secret","userCode":"BDFG-HJKL","verificationPath":"/link","expiresIn":600,"interval":5}"""))
        server.enqueue(json(400, """{"error":{"code":"authorization_pending","message":"not yet"}}"""))
        server.enqueue(json(200, """{"token":"tok","user":{"id":"u1","username":"jana","displayName":"Jana","role":"user"},"deviceId":"d1"}"""))

        val c = client()
        val code = c.startDeviceSignIn(device)
        assertEquals("BDFG-HJKL", code.userCode)
        val start = server.takeRequest()
        assertEquals("/api/v1/auth/device/start", start.path)
        assertTrue(start.body.readUtf8().contains("\"platform\":\"android-tv\""))

        assertNull(c.pollDeviceSignIn(code.deviceCode))
        val signed = c.pollDeviceSignIn(code.deviceCode)!!
        assertEquals("tok", signed.token)
        assertEquals("Jana", signed.user?.displayName)
    }

    @Test fun watchedAndFavouriteAreSaved() = runTest {
        server.enqueue(MockResponse().setResponseCode(204))
        server.enqueue(json(200, """{"favorite":true}"""))
        server.enqueue(json(404, """{"error":{"code":"not_found","message":"No such item"}}"""))
        val c = client("tok")
        c.setPlayed("m1", true)
        val played = server.takeRequest()
        assertEquals("/api/v1/items/m1/played", played.path)
        assertEquals("""{"played":true}""", played.body.readUtf8())
        assertTrue(c.setFavorite("m1", true))
        assertEquals("""{"favorite":true}""", server.takeRequest().body.readUtf8())
        try {
            c.setFavorite("gone", true)
            fail("expected an error")
        } catch (e: ApiException) {
            assertEquals("not_found", e.code)
        }
    }

    @Test fun declinedCodeIsAnError() = runTest {
        server.enqueue(json(400, """{"error":{"code":"access_denied","message":"Declined"}}"""))
        try {
            client().pollDeviceSignIn("x")
            fail("expected an error")
        } catch (e: ApiException) {
            assertEquals("access_denied", e.code)
            assertEquals("Declined", e.message)
        }
    }

    @Test fun signedInCallsSendTheToken() = runTest {
        server.enqueue(json(200, """{"continueWatching":[{"id":"e4","kind":"episode","title":"The Auction","showTitle":"Copper Season","parentIndexNumber":2,"indexNumber":4,"runtimeMs":3480000,"positionMs":2100000,"someNewField":1}],"recentlyAdded":[]}"""))
        val home = client("tok").home()
        assertEquals("Bearer tok", server.takeRequest().getHeader("Authorization"))
        assertEquals("S2 E4, 23 min left", Format.cardLine(home.continueWatching.single()))
    }

    @Test fun playbackSendsTheProfileAndResolvesTheUrl() = runTest {
        server.enqueue(json(200, """{"playId":"p1","method":"transcode","url":"/api/v1/playback/s1/master.m3u8","hls":true,"subtitle":{"id":"st","mode":"vtt","url":"/api/v1/streams/st/subtitle.vtt"},"markers":[{"kind":"intro","startMs":58000,"endMs":112000}]}"""))
        val c = client("tok")
        val profile = DeviceProfile("Test", listOf("mkv"), emptyMap(), emptyMap(), listOf("h264"), listOf("aac"))
        val start = c.startPlayback("m1", PlaybackRequest(subtitleStreamId = "st", startMs = 0, profile = profile))
        val body = server.takeRequest().body.readUtf8()
        assertTrue(body, body.contains("\"hlsVideo\":[\"h264\"]"))
        assertTrue(body, body.contains("\"subtitleStreamId\":\"st\""))
        assertEquals(server.url("/api/v1/playback/s1/master.m3u8").toString(), c.resolve(start.url))
        assertEquals("intro", start.markers.single().kind)
    }

    @Test fun typedAddressesBecomeServerAddresses() {
        assertEquals("http://192.168.1.20:8080/", MuncherClient.parseServer(" 192.168.1.20:8080 ").toString())
        assertEquals("https://muncher.example.org/", MuncherClient.parseServer("https://muncher.example.org/web/home").toString())
        assertNull(MuncherClient.parseServer(""))
        assertNull(MuncherClient.parseServer("http://"))
    }

    @Test fun libraryCanBeReadFromTheOtherEnd() = runTest {
        server.enqueue(json(200, """{"total":0,"items":[]}"""))
        server.enqueue(json(200, """{"total":0,"items":[]}"""))
        val c = client("tok")
        c.libraryItems("lib", sort = "year", offset = 100, limit = 50)
        assertEquals("/api/v1/libraries/lib/items?sort=year&offset=100&limit=50", server.takeRequest().path)
        c.libraryItems("lib", sort = "year", reverse = true)
        assertEquals("/api/v1/libraries/lib/items?sort=year&offset=0&limit=100&reverse=true", server.takeRequest().path)
    }

    @Test fun summariesComeInOneCall() = runTest {
        server.enqueue(json(200, """[{"id":"b","kind":"movie","title":"Heat","tagline":"A Los Angeles crime saga","year":1995,
            "ratings":[{"source":"imdb","value":8.3}],"logoId":"logo1","genres":["Crime"],"genreNames":{"Crime":"Krimi"}}]"""))
        val got = client("tok").summaries(listOf("a", "b"))
        assertEquals("/api/v1/items/summaries?ids=a,b", server.takeRequest().path)
        assertEquals(1, got.size)
        assertEquals("A Los Angeles crime saga", got[0].tagline)
        assertEquals(listOf("Krimi"), Details.genres(got[0]))
        assertEquals("IMDb", Details.scores(got[0]).first().source)
        assertEquals(emptyList<Any>(), client("tok").summaries(emptyList()))
    }

    @Test fun searchEverywhereAndInOneLibrary() = runTest {
        server.enqueue(json(200, """{"items":[{"id":"m1","kind":"movie","title":"Blade Runner","year":1982}],
            "people":[{"id":"p1","name":"Harrison Ford","credits":3}]}"""))
        val all = client("tok").search("blade runner")
        assertEquals("/api/v1/search?q=blade%20runner&limit=60", server.takeRequest().path)
        assertEquals("Blade Runner", all.items.single().title)
        assertEquals(3, all.people.single().credits)

        server.enqueue(json(200, """{"items":[],"people":[]}"""))
        val inLib = client("tok").search("été", libraryId = "lib1", limit = 100)
        assertEquals("/api/v1/search?q=%C3%A9t%C3%A9&limit=100&library=lib1", server.takeRequest().path)
        assertEquals(0, inLib.items.size)
    }

    @Test fun personWithTitles() = runTest {
        server.enqueue(json(200, """{"id":"p1","name":"Charlize Theron","birthday":"1975-08-07",
            "items":[{"id":"m1","kind":"movie","title":"Odysea"}]}"""))
        val p = client("tok").person("p1")
        assertEquals("/api/v1/people/p1", server.takeRequest().path)
        assertEquals("Charlize Theron", p.name)
        assertEquals("m1", p.items.single().id)
    }

    @Test fun twoFactorCodeIsSentAndItsErrorsRead() = runTest {
        server.enqueue(json(401, """{"error":{"code":"totp_required","message":"code needed"}}"""))
        server.enqueue(json(200, """{"token":"tok","user":{"id":"u1","username":"jana","displayName":"Jana","role":"user"}}"""))
        val c = client()
        try {
            c.signIn("jana", "secret-pass", device)
            fail("expected an error")
        } catch (e: ApiException) {
            assertEquals(401, e.status)
            assertEquals("totp_required", e.code)
        }
        assertTrue(!server.takeRequest().body.readUtf8().contains("\"code\""))
        val signed = c.signIn("jana", "secret-pass", device, " 123456 ")
        assertTrue(server.takeRequest().body.readUtf8().contains("\"code\":\"123456\""))
        assertEquals(false, signed.needsTwoFactorSetup)
    }

    @Test fun mustSetUpTwoFactorIsRead() {
        val signed = MuncherClient.json.decodeFromString(tv.muncher.core.api.SignedIn.serializer(),
            """{"token":"t","user":{"id":"u","username":"a","mustSetUpTwoFactor":true}}""")
        assertTrue(signed.needsTwoFactorSetup)
    }

    @Test fun watchingCallsUseTheirRoutes() = runTest {
        server.enqueue(json(200, """{"hidden":true,"itemId":"s1"}"""))
        server.enqueue(json(200, """{"rating":-1}"""))
        server.enqueue(json(200, """{"watchlist":true}"""))
        server.enqueue(json(200, """{"items":[{"id":"w1","kind":"movie","title":"Heat","card":{"id":"m1","kind":"movie","title":"Heat"},"addedAt":"2026-01-01T00:00:00Z"},
            {"id":"w2","kind":"show","title":"Severance","tmdbId":95396,"year":2022,"posterUrl":"https://image.tmdb.org/t/p/w342/x.jpg","addedAt":"2026-01-02T00:00:00Z"}]}"""))
        server.enqueue(json(200, """{"enabled":true,"seasons":[{"season":2,"episodes":[{"number":3,"title":"Who Is Alive?","airDate":"2025-01-31"},{"number":4}]}]}"""))
        val c = client("tok")
        c.setContinueHidden("s1", true)
        server.takeRequest().let {
            assertEquals("PUT", it.method)
            assertEquals("/api/v1/items/s1/continue-hidden", it.path)
            assertEquals("""{"hidden":true}""", it.body.readUtf8())
        }
        assertEquals(-1, c.setRating("m1", -1))
        server.takeRequest().let {
            assertEquals("/api/v1/items/m1/rating", it.path)
            assertEquals("""{"rating":-1}""", it.body.readUtf8())
        }
        assertTrue(c.setWatchlist("m1", true))
        assertEquals("""{"watchlist":true}""", server.takeRequest().body.readUtf8())
        val list = c.watchlist()
        assertEquals("/api/v1/watchlist", server.takeRequest().path)
        assertEquals("m1", list[0].card?.id)
        assertEquals(null, list[1].card)
        assertEquals("https://image.tmdb.org/t/p/w342/x.jpg", list[1].posterUrl)
        val missing = c.missingEpisodes("show1")
        assertEquals("/api/v1/items/show1/missing-episodes", server.takeRequest().path)
        assertEquals(listOf(3, 4), missing.seasons.single().episodes.map { it.number })
        assertEquals(false, missing.unavailable)
    }

    @Test fun newCardAndItemFieldsAreRead() = runTest {
        server.enqueue(json(200, """{"continueWatching":[{"id":"e5","kind":"episode","title":"Episode 5","showId":"s1","nextUp":true,"spoiler":true}]}"""))
        server.enqueue(json(200, """{"id":"e5","kind":"episode","title":"Episode 5","show":{"id":"s1","title":"Severance"},"spoiler":true,
            "userData":{"played":false,"rating":1,"watchlist":false,"hiddenFromContinue":true}}"""))
        val c = client("tok")
        val card = c.home().continueWatching.single()
        assertTrue(card.nextUp && card.spoiler)
        val item = c.item("e5")
        assertEquals("s1", item.show?.id)
        assertEquals(1, item.userData?.rating)
        assertTrue(item.userData?.hiddenFromContinue == true)
        assertTrue(item.spoiler)
    }

    @Test fun eventsAreReadAsTheyCome() = runTest {
        server.enqueue(MockResponse().setHeader("Content-Type", "text/event-stream")
            .setBody(": hi\n\nevent: hello\ndata: {}\n\nevent: announcement\ndata: {\"id\":\"n1\",\"title\":\"Maintenance\",\"body\":\"Tonight\"}\n\n"))
        val events = client("tok").events().toList()
        val req = server.takeRequest()
        assertEquals("/api/v1/events", req.path)
        assertEquals("Bearer tok", req.getHeader("Authorization"))
        assertEquals(listOf("hello", "announcement"), events.map { it.event })
        assertEquals("Maintenance", events[1].announcement()?.title)
    }

    @Test fun eventsFailWithTheServersError() = runTest {
        server.enqueue(json(403, """{"error":{"code":"2fa_setup_required","message":"turn it on"}}"""))
        try {
            client("tok").events().toList()
            fail("expected an error")
        } catch (e: ApiException) {
            assertEquals("2fa_setup_required", e.code)
        }
    }
}
