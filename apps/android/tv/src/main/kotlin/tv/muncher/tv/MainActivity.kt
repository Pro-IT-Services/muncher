package tv.muncher.tv

import android.graphics.Color as AndroidColor
import android.os.Bundle
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalConfiguration
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.navigation.NavHostController
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import androidx.navigation.toRoute
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import tv.muncher.tv.ui.HomeScreen
import tv.muncher.tv.ui.Adapt
import tv.muncher.tv.ui.ItemScreen
import tv.muncher.tv.ui.LocalAdapt
import tv.muncher.tv.ui.isTelevision
import tv.muncher.tv.ui.LibraryScreen
import tv.muncher.tv.ui.M
import tv.muncher.tv.ui.MuncherTheme
import tv.muncher.tv.ui.PersonScreen
import tv.muncher.tv.ui.PlayerScreen
import tv.muncher.tv.ui.SearchScreen
import tv.muncher.tv.ui.Shell
import tv.muncher.tv.ui.SignInScreen

@Serializable object SignInRoute
@Serializable object HomeRoute
@Serializable object SearchRoute
@Serializable data class LibraryRoute(val id: String, val name: String)
@Serializable data class ItemRoute(val id: String)
@Serializable data class PersonRoute(val id: String)
/** What to play; version and tracks as chosen on the title's page (null: the person's defaults). */
@Serializable data class PlayRoute(
    val itemId: String,
    val startMs: Long = 0,
    val versionId: String? = null,
    val audioId: String? = null,
    val subtitleId: String? = null,
)

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // Phones and tablets draw behind the system bars (dark, with light icons); a TV has none.
        enableEdgeToEdge(SystemBarStyle.dark(AndroidColor.TRANSPARENT), SystemBarStyle.dark(AndroidColor.TRANSPARENT))
        // Debug builds can show the TV layout on a phone emulator: am start … --ez tv true
        val debuggable = applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE != 0
        val tv = isTelevision() || (debuggable && intent.getBooleanExtra("tv", false))
        setContent {
            val conf = LocalConfiguration.current
            CompositionLocalProvider(LocalAdapt provides Adapt(tv, conf.screenWidthDp, conf.screenHeightDp)) {
                MuncherTheme {
                    // Touch screens keep clear of the bars, the camera cut-out and the keyboard.
                    val safe = if (tv) Modifier else Modifier.windowInsetsPadding(WindowInsets.safeDrawing)
                    Box(Modifier.fillMaxSize().background(M.Ground).then(safe)) { App() }
                }
            }
        }
    }
}

@Composable
private fun App() {
    val graph = LocalContext.current.graph
    // Until the saved sign-in is read, show nothing (it takes a few milliseconds).
    val start by produceState<Any?>(null) { value = if (graph.loadSession() != null) HomeRoute else SignInRoute }
    val first = start ?: return
    val nav = rememberNavController()
    val scope = rememberCoroutineScope()

    fun signOut() {
        scope.launch {
            runCatching { graph.api.signOut() }
            graph.clearSession()
            nav.navigate(SignInRoute) { popUpTo(0) }
        }
    }

    // The account must turn on two-factor sign-in first: nothing else works, so instead of a
    // broken Home, sign out here and say why on the sign-in screen.
    val twoFactor by graph.twoFactorSetupNeeded.collectAsState()
    LaunchedEffect(twoFactor) {
        if (twoFactor && graph.session != null) {
            runCatching { graph.api.signOut() }
            graph.clearSession()
            nav.navigate(SignInRoute) { popUpTo(0) }
        }
    }

    NavHost(nav, startDestination = first) {
        composable<SignInRoute> {
            SignInScreen(onSignedIn = { nav.navigate(HomeRoute) { popUpTo(0) } })
        }
        composable<HomeRoute> {
            Shell(nav, current = "home", onSignOut = ::signOut) {
                HomeScreen(onOpen = { nav.openCard(it) }, onPlay = { id, at -> nav.navigate(PlayRoute(id, at)) })
            }
        }
        composable<SearchRoute> {
            Shell(nav, current = "search", onSignOut = ::signOut) {
                SearchScreen(onOpen = { nav.navigate(ItemRoute(it)) }, onPerson = { nav.navigate(PersonRoute(it)) })
            }
        }
        composable<LibraryRoute> { entry ->
            val r = entry.toRoute<LibraryRoute>()
            Shell(nav, current = r.id, onSignOut = ::signOut) {
                LibraryScreen(r.id, r.name, onOpen = { nav.navigate(ItemRoute(it)) })
            }
        }
        composable<ItemRoute> { entry ->
            val r = entry.toRoute<ItemRoute>()
            ItemScreen(r.id, onOpen = { nav.navigate(ItemRoute(it)) }, onPlay = { nav.navigate(it) }, onPerson = { nav.navigate(PersonRoute(it)) })
        }
        composable<PersonRoute> { entry ->
            PersonScreen(entry.toRoute<PersonRoute>().id, onOpen = { nav.navigate(ItemRoute(it)) })
        }
        composable<PlayRoute> { entry ->
            val r = entry.toRoute<PlayRoute>()
            PlayerScreen(r, onExit = { nav.popBackStack() }, onPlayNext = { id, at ->
                nav.navigate(PlayRoute(id, at)) { popUpTo<PlayRoute> { inclusive = true } }
            })
        }
    }
}

/** Episodes and movies in Continue watching start playing; shows open their page. */
private fun NavHostController.openCard(id: String) = navigate(ItemRoute(id))
