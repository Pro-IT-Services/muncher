package tv.muncher.tv

import android.app.Application
import android.content.Context
import android.os.Build
import android.provider.Settings
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import coil3.ImageLoader
import coil3.PlatformContext
import coil3.SingletonImageLoader
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import kotlinx.coroutines.flow.first
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import tv.muncher.core.api.DeviceInfo
import tv.muncher.core.api.MuncherClient
import java.util.UUID
import java.util.concurrent.TimeUnit

class MuncherApp : Application(), SingletonImageLoader.Factory {
    lateinit var graph: AppGraph
        private set

    override fun onCreate() {
        super.onCreate()
        graph = AppGraph(this)
    }

    override fun newImageLoader(context: PlatformContext): ImageLoader =
        ImageLoader.Builder(context)
            .components { add(OkHttpNetworkFetcherFactory(callFactory = { graph.imageHttp })) }
            .build()
}

/** Signed in to one server as one person. */
data class Session(val server: HttpUrl, val token: String, val displayName: String)

private val Context.store by preferencesDataStore("muncher")
private val KEY_SERVER = stringPreferencesKey("server")
private val KEY_TOKEN = stringPreferencesKey("token")
private val KEY_NAME = stringPreferencesKey("displayName")
private val KEY_DEVICE = stringPreferencesKey("deviceId")

/** What the screens share: the HTTP client, the session and this device's name. */
class AppGraph(private val app: Application) {

    val http: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .build()

    @Volatile
    var session: Session? = null
        private set

    /** Images carry the sign-in only when they come from the signed-in server. */
    val imageHttp: OkHttpClient = http.newBuilder().addInterceptor { chain ->
        val s = session
        val req = chain.request()
        if (s != null && req.url.host == s.server.host && req.url.port == s.server.port) {
            chain.proceed(req.newBuilder().header("Authorization", "Bearer ${s.token}").build())
        } else {
            chain.proceed(req)
        }
    }.build()

    fun client(server: HttpUrl, token: String? = null) = MuncherClient(server, token, http)

    /** The signed-in client; only screens after sign-in use it. */
    val api: MuncherClient
        get() = session?.let { client(it.server, it.token) } ?: error("not signed in")

    suspend fun loadSession(): Session? {
        val p = app.store.data.first()
        val server = p[KEY_SERVER]?.toHttpUrlOrNull()
        val token = p[KEY_TOKEN]
        session = if (server != null && !token.isNullOrEmpty()) Session(server, token, p[KEY_NAME] ?: "") else null
        return session
    }

    suspend fun saveSession(s: Session) {
        app.store.edit {
            it[KEY_SERVER] = s.server.toString()
            it[KEY_TOKEN] = s.token
            it[KEY_NAME] = s.displayName
        }
        session = s
    }

    suspend fun clearSession() {
        app.store.edit {
            it.remove(KEY_TOKEN)
            it.remove(KEY_NAME)
        }
        session = null
    }

    /** The server last used, to offer it again after signing out. */
    suspend fun lastServer(): String = app.store.data.first()[KEY_SERVER] ?: ""

    suspend fun deviceInfo(): DeviceInfo {
        var id = app.store.data.first()[KEY_DEVICE]
        if (id == null) {
            id = UUID.randomUUID().toString()
            app.store.edit { it[KEY_DEVICE] = id }
        }
        val name = Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME)
            ?.takeIf { it.isNotBlank() } ?: "${Build.MANUFACTURER} ${Build.MODEL}".trim()
        val version = runCatching { app.packageManager.getPackageInfo(app.packageName, 0).versionName }.getOrNull() ?: ""
        return DeviceInfo(id = id, name = name, client = "Muncher for Android TV", version = version, platform = "android-tv")
    }
}

val Context.graph: AppGraph get() = (applicationContext as MuncherApp).graph
