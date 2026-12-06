package tv.muncher.core.api

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.launch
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
import java.util.concurrent.TimeUnit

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

    /**
     * Signs in with a password, and [code] (authenticator or recovery code) for an account with
     * two-factor sign-in. Such an account without a code fails with 401 `totp_required`; a wrong
     * code gives `totp_invalid`, a code that can't be read `totp_unreadable`.
     */
    suspend fun signIn(username: String, password: String, device: DeviceInfo, code: String? = null): SignedIn =
        post("/api/v1/auth/login", LoginBody(username, password, false, device, code?.trim()?.ifEmpty { null }), LoginBody.serializer(), SignedIn.serializer())

    suspend fun signOut() = send("POST", "/api/v1/auth/logout", null)

    suspend fun me(): User = get("/api/v1/auth/me", User.serializer())

    suspend fun prefs(): Prefs = get("/api/v1/me/prefs", Prefs.serializer())

    suspend fun libraries(): List<Library> = get("/api/v1/libraries", ListSerializer(Library.serializer()))

    suspend fun home(): Home = get("/api/v1/home", Home.serializer())

    /**
     * A page of a library's titles. Each sort starts with the newest, highest rated or A; with
     * [reverse] the same list is read from the other end (oldest, lowest, Z first).
     */
    suspend fun libraryItems(libraryId: String, sort: String = "title", offset: Int = 0, limit: Int = 100, reverse: Boolean = false): ItemPage =
        get("/api/v1/libraries/$libraryId/items?sort=$sort&offset=$offset&limit=$limit" + if (reverse) "&reverse=true" else "", ItemPage.serializer())

    /**
     * The header details (logo, tagline, story, genres, scores) of up to [MAX_SUMMARIES] titles in
     * one call, in the order asked; titles the server doesn't have or won't show are left out.
     * Only those fields of each [ItemDetail] are filled.
     */
    suspend fun summaries(ids: List<String>): List<ItemDetail> {
        require(ids.size <= MAX_SUMMARIES) { "at most $MAX_SUMMARIES ids" }
        if (ids.isEmpty()) return emptyList()
        val q = ids.joinToString(",") { java.net.URLEncoder.encode(it, "UTF-8") }
        return get("/api/v1/items/summaries?ids=$q", ListSerializer(ItemDetail.serializer()))
    }

    /**
     * Titles, episodes and people whose names or stories match [query], best first. With a
     * [libraryId], only that library's own titles (no episodes, no people).
     */
    suspend fun search(query: String, libraryId: String? = null, limit: Int = 60): SearchResult {
        val q = java.net.URLEncoder.encode(query, "UTF-8").replace("+", "%20")
        val lib = libraryId?.let { "&library=" + java.net.URLEncoder.encode(it, "UTF-8") } ?: ""
        return get("/api/v1/search?q=$q&limit=$limit$lib", SearchResult.serializer())
    }

    suspend fun person(id: String): Person = get("/api/v1/people/$id", Person.serializer())

    suspend fun item(id: String): ItemDetail = get("/api/v1/items/$id", ItemDetail.serializer())

    /** Watched or not; shows and seasons mark every episode. */
    suspend fun setPlayed(id: String, played: Boolean) {
        send("POST", "/api/v1/items/$id/played", """{"played":$played}""")
    }

    /** Adds to or removes from favourites; returns what the server saved. */
    suspend fun setFavorite(id: String, favorite: Boolean): Boolean {
        val text = send("POST", "/api/v1/items/$id/favorite", """{"favorite":$favorite}""")
        val saved = runCatching { json.decodeFromString(UserData.serializer(), text).favorite }.getOrNull()
        return saved ?: favorite
    }

    /** Hides a title from Continue watching (and Next Up) or shows it again; for an episode send its show. */
    suspend fun setContinueHidden(id: String, hidden: Boolean) {
        send("PUT", "/api/v1/items/$id/continue-hidden", """{"hidden":$hidden}""")
    }

    /** Thumbs up (1), down (-1) or none (0) for a movie, show or episode; returns what the server saved. */
    suspend fun setRating(id: String, rating: Int): Int {
        require(rating in -1..1) { "rating is -1, 0 or 1" }
        val text = send("PUT", "/api/v1/items/$id/rating", """{"rating":$rating}""")
        return runCatching { json.decodeFromString(RatingBody.serializer(), text).rating }.getOrNull() ?: rating
    }

    /** Puts a movie or show on the watchlist or takes it off; returns what the server saved. */
    suspend fun setWatchlist(id: String, on: Boolean): Boolean {
        val text = send("PUT", "/api/v1/items/$id/watchlist", """{"watchlist":$on}""")
        return runCatching { json.decodeFromString(WatchlistBody.serializer(), text).watchlist }.getOrNull() ?: on
    }

    /** The person's watchlist, newest first. */
    suspend fun watchlist(): List<WatchlistEntry> = get("/api/v1/watchlist", Watchlist.serializer()).items

    /** Aired episodes of a show or season the library lacks (empty unless the person asked for them). */
    suspend fun missingEpisodes(id: String): MissingEpisodes = get("/api/v1/items/$id/missing-episodes", MissingEpisodes.serializer())

    /**
     * The server's live events (`/api/v1/events`, Server-Sent Events) until the stream ends or
     * the collector stops; stopping closes the connection.
     */
    fun events(): Flow<SseEvent> = callbackFlow {
        val url = server.resolve("/api/v1/events") ?: throw IOException("Bad address")
        val request = Request.Builder().url(url)
            .header("Accept", "text/event-stream")
            .apply { authorization?.let { header("Authorization", it) } }
            .build()
        // The server sends a comment every 25 s; a minute of silence means the line is gone.
        val call = http.newBuilder().readTimeout(60, TimeUnit.SECONDS).build().newCall(request)
        launch(Dispatchers.IO) {
            try {
                call.execute().use { response ->
                    if (!response.isSuccessful) {
                        val text = response.body.string()
                        val err = runCatching { json.decodeFromString(ErrorBody.serializer(), text).error }.getOrNull()
                        throw ApiException(response.code, err?.code ?: "http_${response.code}", err?.message?.ifEmpty { null } ?: "HTTP ${response.code}")
                    }
                    val source = response.body.source()
                    val parser = SseParser()
                    while (true) {
                        val line = source.readUtf8Line() ?: break
                        parser.line(line)?.let { send(it) }
                    }
                }
                close()
            } catch (e: Throwable) {
                close(e)
            }
        }
        awaitClose { call.cancel() }
    }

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
            .method(method, body?.toRequestBody(jsonType) ?: if (method == "POST" || method == "PUT") ByteArray(0).toRequestBody(jsonType) else null)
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
        /** How many titles one [summaries] call may name. */
        const val MAX_SUMMARIES = 100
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
private data class LoginBody(val username: String, val password: String, val useCookie: Boolean, val device: DeviceInfo, val code: String? = null)

@kotlinx.serialization.Serializable
private data class RatingBody(val rating: Int = 0)

@kotlinx.serialization.Serializable
private data class WatchlistBody(val watchlist: Boolean = false)
