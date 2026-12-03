package tv.muncher.core.api

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException

/** A failed call: the HTTP status and Muncher's error code (for example `authorization_pending`). */
class ApiException(val status: Int, val code: String, message: String) : IOException(message)

/**
 * Muncher's own API (`/api/v1`). One client per server and signed-in person; [token] is null
 * before signing in. Every call runs on the IO dispatcher.
 */
class MuncherClient(
    val server: HttpUrl,
    val token: String?,
    private val http: OkHttpClient,
) {
    /** Absolute address for a path the server returned, such as a stream or playlist URL. */
    fun resolve(path: String): String = server.resolve(path)?.toString() ?: path

    fun imageUrl(id: String?): String? = id?.let { resolve("/api/v1/images/$it") }

    /** The Authorization header value for players and image loaders. */
    val authorization: String? get() = token?.let { "Bearer $it" }

    suspend fun systemInfo(): SystemInfo = get("/api/v1/system/info", SystemInfo.serializer())

    suspend fun startDeviceSignIn(device: DeviceInfo): DeviceCode =
        post("/api/v1/auth/device/start", DeviceStartBody(device), DeviceStartBody.serializer(), DeviceCode.serializer())

    /** Null while the code is not yet approved; throws [ApiException] when it was declined or ran out. */
    suspend fun pollDeviceSignIn(deviceCode: String): SignedIn? = try {
        post("/api/v1/auth/device/poll", DevicePollBody(deviceCode), DevicePollBody.serializer(), SignedIn.serializer())
    } catch (e: ApiException) {
        if (e.code == "authorization_pending" || e.code == "slow_down") null else throw e
    }

    suspend fun signIn(username: String, password: String, device: DeviceInfo): SignedIn =
        post("/api/v1/auth/login", LoginBody(username, password, false, device), LoginBody.serializer(), SignedIn.serializer())

    suspend fun signOut() = send("POST", "/api/v1/auth/logout", null)

    suspend fun me(): User = get("/api/v1/auth/me", User.serializer())

    suspend fun prefs(): Prefs = get("/api/v1/me/prefs", Prefs.serializer())

    suspend fun libraries(): List<Library> = get("/api/v1/libraries", ListSerializer(Library.serializer()))

    suspend fun home(): Home = get("/api/v1/home", Home.serializer())

    suspend fun libraryItems(libraryId: String, sort: String = "title", offset: Int = 0, limit: Int = 100): ItemPage =
        get("/api/v1/libraries/$libraryId/items?sort=$sort&offset=$offset&limit=$limit", ItemPage.serializer())

    suspend fun item(id: String): ItemDetail = get("/api/v1/items/$id", ItemDetail.serializer())

    suspend fun children(id: String): List<Card> = get("/api/v1/items/$id/children", ListSerializer(Card.serializer()))

    suspend fun startPlayback(itemId: String, request: PlaybackRequest): PlaybackStart =
        post("/api/v1/items/$itemId/playback", request, PlaybackRequest.serializer(), PlaybackStart.serializer())

    suspend fun reportProgress(itemId: String, positionMs: Long, durationMs: Long?): UserData =
        post("/api/v1/items/$itemId/progress", ProgressRequest(positionMs, durationMs), ProgressRequest.serializer(), UserData.serializer())

    suspend fun stopPlayback(playId: String, sessionId: String?, positionMs: Long) {
        send("POST", "/api/v1/playback/stop", json.encodeToString(StopRequest.serializer(), StopRequest(playId, sessionId, positionMs)))
    }

    private suspend fun <T> get(path: String, out: KSerializer<T>): T =
        json.decodeFromString(out, send("GET", path, null))

    private suspend fun <B, T> post(path: String, body: B, inSer: KSerializer<B>, out: KSerializer<T>): T =
        json.decodeFromString(out, send("POST", path, json.encodeToString(inSer, body)))

    private suspend fun send(method: String, path: String, body: String?): String = withContext(Dispatchers.IO) {
        val url = server.resolve(path) ?: throw IOException("Bad address: $path")
        val request = Request.Builder().url(url)
            .header("Accept", "application/json")
            .apply { authorization?.let { header("Authorization", it) } }
            .method(method, body?.toRequestBody(jsonType) ?: if (method == "POST") ByteArray(0).toRequestBody(jsonType) else null)
            .build()
        http.newCall(request).execute().use { response ->
            val text = response.body.string()
            if (!response.isSuccessful) {
                val err = runCatching { json.decodeFromString(ErrorBody.serializer(), text).error }.getOrNull()
                throw ApiException(response.code, err?.code ?: "http_${response.code}", err?.message?.ifEmpty { null } ?: "HTTP ${response.code}")
            }
            text.ifEmpty { "{}" }
        }
    }

    companion object {
        val json = Json { ignoreUnknownKeys = true; explicitNulls = false; encodeDefaults = true }
        private val jsonType = "application/json".toMediaType()

        /**
         * Turns what someone typed into a server address: adds http:// when no scheme is given
         * and drops a trailing path. Null when it can't be an address.
         */
        fun parseServer(typed: String): HttpUrl? {
            val t = typed.trim()
            if (t.isEmpty()) return null
            val withScheme = if (t.contains("://")) t else "http://$t"
            val url = withScheme.toHttpUrlOrNull() ?: return null
            if (url.host.isEmpty()) return null
            return url.newBuilder().encodedPath("/").query(null).fragment(null).build()
        }
    }
}

@kotlinx.serialization.Serializable
private data class DeviceStartBody(val device: DeviceInfo)

@kotlinx.serialization.Serializable
private data class DevicePollBody(val deviceCode: String)

@kotlinx.serialization.Serializable
private data class LoginBody(val username: String, val password: String, val useCookie: Boolean, val device: DeviceInfo)
