package tv.muncher.tv

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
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
import tv.muncher.tv.ui.ItemScreen
import tv.muncher.tv.ui.LibraryScreen
import tv.muncher.tv.ui.M
import tv.muncher.tv.ui.MuncherTheme
import tv.muncher.tv.ui.PlayerScreen
import tv.muncher.tv.ui.Shell
import tv.muncher.tv.ui.SignInScreen

@Serializable object SignInRoute
@Serializable object HomeRoute
@Serializable data class LibraryRoute(val id: String, val name: String)
@Serializable data class ItemRoute(val id: String)
@Serializable data class PlayRoute(val itemId: String, val startMs: Long = 0)

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            MuncherTheme {
                Box(Modifier.fillMaxSize().background(M.Ground)) { App() }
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

    NavHost(nav, startDestination = first) {
        composable<SignInRoute> {
            SignInScreen(onSignedIn = { nav.navigate(HomeRoute) { popUpTo(0) } })
        }
        composable<HomeRoute> {
            Shell(nav, current = "home", onSignOut = ::signOut) {
                HomeScreen(onOpen = { nav.openCard(it) }, onPlay = { id, at -> nav.navigate(PlayRoute(id, at)) })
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
            ItemScreen(r.id, onOpen = { nav.navigate(ItemRoute(it)) }, onPlay = { id, at -> nav.navigate(PlayRoute(id, at)) })
        }
        composable<PlayRoute> { entry ->
            val r = entry.toRoute<PlayRoute>()
            PlayerScreen(r.itemId, r.startMs, onExit = { nav.popBackStack() }, onPlayNext = { id ->
                nav.navigate(PlayRoute(id)) { popUpTo<PlayRoute> { inclusive = true } }
            })
        }
    }
}

/** Episodes and movies in Continue watching start playing; shows open their page. */
private fun NavHostController.openCard(id: String) = navigate(ItemRoute(id))
