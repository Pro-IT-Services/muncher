package tv.muncher.tv.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Modifier
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.foundation.focusGroup
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.navigation.NavHostController
import androidx.tv.material3.DrawerValue
import androidx.tv.material3.Icon
import androidx.tv.material3.ModalNavigationDrawer
import androidx.tv.material3.NavigationDrawerItem
import androidx.tv.material3.NavigationDrawerItemDefaults
import androidx.tv.material3.Text
import tv.muncher.core.api.Library
import tv.muncher.tv.HomeRoute
import tv.muncher.tv.LibraryRoute
import tv.muncher.tv.graph

/** Library kinds the TV app shows in this release. */
private val videoKinds = setOf("movie", "show", "anime", "documentary")

/**
 * The left rail: Home and the person's video libraries in the server's order, Sign out at the
 * bottom. It opens when focus moves onto it and dims the screen behind it.
 */
@Composable
fun Shell(nav: NavHostController, current: String, onSignOut: () -> Unit, content: @Composable () -> Unit) {
    val graph = LocalContext.current.graph
    var confirmSignOut by remember { mutableStateOf(false) }
    val currentEntry = remember { FocusRequester() }
    if (confirmSignOut) {
        // One stray press on a remote must not sign the TV out.
        Dialog(onDismissRequest = { confirmSignOut = false }) {
            val keep = remember { FocusRequester() }
            LaunchedEffect(Unit) { runCatching { keep.requestFocus() } }
            Column(
                Modifier.width(420.dp).background(M.Surface, RoundedCornerShape(16.dp)).padding(28.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                Text("Sign out of Muncher on this TV?", style = Type.pageHeading.copy(fontSize = 22.sp))
                Text("You will need a new code or your password to sign in again.", style = Type.body)
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    MButton("Stay signed in", { confirmSignOut = false }, Modifier.focusRequester(keep))
                    MButton("Sign out", { confirmSignOut = false; onSignOut() })
                }
            }
        }
    }
    val libraries by produceState(emptyList<Library>()) {
        value = runCatching { graph.api.libraries() }.getOrDefault(emptyList()).filter { it.kind in videoKinds }
    }
    ModalNavigationDrawer(
        scrimBrush = Brush.horizontalGradient(0f to M.Ground, 0.3f to M.Ground.copy(alpha = 0.96f), 0.55f to M.Ground.copy(alpha = 0.8f), 1f to M.Ground.copy(alpha = 0.55f)),
        drawerContent = { value ->
            val open = value == DrawerValue.Open
            Column(
                // Moving into the rail lands on the page you are on, not the nearest entry.
                Modifier.fillMaxHeight().padding(horizontal = 12.dp, vertical = 28.dp)
                    .focusProperties { onEnter = { runCatching { currentEntry.requestFocus() } } }
                    .focusGroup(),
                verticalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(if (open) graph.session?.displayName.orEmpty() else "", style = Type.cardTitle, modifier = Modifier.padding(start = 12.dp))
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    NavigationDrawerItem(
                        modifier = if (current == "home") Modifier.focusRequester(currentEntry) else Modifier,
                        selected = current == "home",
                        onClick = { if (current != "home") nav.navigate(HomeRoute) { popUpTo(HomeRoute) { inclusive = true } } },
                        leadingContent = { Icon(Icons.Home, null, Modifier.size(18.dp)) },
                        colors = railColors(),
                    ) { Text("Home") }
                    libraries.forEach { lib ->
                        NavigationDrawerItem(
                            modifier = if (current == lib.id) Modifier.focusRequester(currentEntry) else Modifier,
                            selected = current == lib.id,
                            onClick = { if (current != lib.id) nav.navigate(LibraryRoute(lib.id, lib.name)) { popUpTo(HomeRoute) } },
                            leadingContent = { Icon(iconFor(lib.kind), null, Modifier.size(18.dp)) },
                            colors = railColors(),
                        ) { Text(lib.name) }
                    }
                }
                NavigationDrawerItem(
                    selected = false,
                    onClick = { confirmSignOut = true },
                    leadingContent = { Icon(Icons.Settings, null, Modifier.size(18.dp)) },
                    colors = railColors(),
                ) { Text("Sign out") }
            }
        },
    ) {
        Box(Modifier.padding(start = 64.dp)) { content() }
    }
}

private fun iconFor(kind: String) = when (kind) {
    "movie" -> Icons.Movies
    "show" -> Icons.Shows
    else -> Icons.Star
}

@Composable
private fun railColors() = NavigationDrawerItemDefaults.colors(
    containerColor = Color.Transparent,
    contentColor = M.Quiet,
    inactiveContentColor = M.Quiet,
    focusedContainerColor = M.Amber,
    focusedContentColor = M.Ink,
    selectedContainerColor = M.Amber.copy(alpha = 0.14f),
    selectedContentColor = M.Amber,
    focusedSelectedContainerColor = M.Amber,
    focusedSelectedContentColor = M.Ink,
)
