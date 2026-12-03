package tv.muncher.core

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
}
