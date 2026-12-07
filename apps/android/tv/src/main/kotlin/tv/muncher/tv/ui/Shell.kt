package tv.muncher.tv.ui

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Alignment
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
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
import tv.muncher.tv.SearchRoute
import tv.muncher.tv.graph

/** Library kinds the TV app shows in this release. */
private val videoKinds = setOf("movie", "show", "anime", "documentary")

/**
 * The left rail: Home, Search and the person's video libraries in the server's order, Sign out at the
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
                Text("Sign out of Muncher on this ${if (LocalAdapt.current.tv) "TV" else "device"}?", style = Type.pageHeading.copy(fontSize = 22.sp))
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
    val adapt = LocalAdapt.current
    if (adapt.touch) {
        val entries = listOf(
            NavEntry("home", "Home", Icons.Home) { nav.navigate(HomeRoute) { popUpTo(HomeRoute) { inclusive = true } } },
            NavEntry("search", "Search", Icons.Search) { nav.navigate(SearchRoute) { popUpTo(HomeRoute) } },
        ) +
            libraries.map { lib -> NavEntry(lib.id, lib.name, iconFor(lib.kind)) { nav.navigate(LibraryRoute(lib.id, lib.name)) { popUpTo(HomeRoute) } } }
        val signOut = NavEntry("signout", "Sign out", Icons.Settings) { confirmSignOut = true }
        if (adapt.compact) {
            Column(Modifier.fillMaxSize()) {
                Box(Modifier.weight(1f)) { content() }
                BottomBar(entries + signOut, current)
            }
        } else {
            Row(Modifier.fillMaxSize()) {
                SideRail(entries, signOut, current)
                Box(Modifier.weight(1f)) { content() }
            }
        }
        return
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
                    NavigationDrawerItem(
                        modifier = if (current == "search") Modifier.focusRequester(currentEntry) else Modifier,
                        selected = current == "search",
                        onClick = { if (current != "search") nav.navigate(SearchRoute) { popUpTo(HomeRoute) } },
                        leadingContent = { Icon(Icons.Search, null, Modifier.size(18.dp)) },
                        colors = railColors(),
                    ) { Text("Search") }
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
    focusedContainerColor = M.Accent,
    focusedContentColor = M.Ink,
    selectedContainerColor = M.Accent.copy(alpha = 0.14f),
    selectedContentColor = M.Accent,
    focusedSelectedContainerColor = M.Accent,
    focusedSelectedContentColor = M.Ink,
)

/** A place the touch layout's bar or rail goes to. */
private class NavEntry(val key: String, val label: String, val icon: ImageVector, val open: () -> Unit)

/** Phones held upright: Home, the libraries and Sign out along the bottom; it scrolls when they don't fit. */
@Composable
private fun BottomBar(entries: List<NavEntry>, current: String) {
    BoxWithConstraints(Modifier.fillMaxWidth().background(M.Surface)) {
        val fit = maxWidth / entries.size >= 64.dp
        Row(
            Modifier.fillMaxWidth().height(64.dp).then(if (fit) Modifier else Modifier.horizontalScroll(rememberScrollState())),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            entries.forEach { e ->
                NavButton(e, e.key == current, if (fit) Modifier.weight(1f) else Modifier.width(76.dp))
            }
        }
    }
}

/** Wider screens (phones on their side, tablets): a rail down the left, Sign out at the bottom. */
@Composable
private fun SideRail(entries: List<NavEntry>, signOut: NavEntry, current: String) {
    Column(
        Modifier.fillMaxHeight().width(84.dp).background(M.Surface).padding(vertical = 12.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            entries.forEach { NavButton(it, it.key == current, Modifier.width(76.dp)) }
        }
        NavButton(signOut, false, Modifier.width(76.dp))
    }
}

@Composable
private fun NavButton(e: NavEntry, selected: Boolean, modifier: Modifier) {
    Focusable(onClick = { if (!selected) e.open() }, modifier = modifier) { focused ->
        Column(
            Modifier.fillMaxWidth().padding(vertical = 6.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(3.dp),
        ) {
            val tint = if (focused) M.Ink else if (selected) M.Accent else M.Quiet
            Box(
                Modifier.clip(RoundedCornerShape(14.dp))
                    .background(if (focused) M.Accent else if (selected) M.Accent.copy(alpha = 0.16f) else Color.Transparent)
                    .padding(horizontal = 16.dp, vertical = 4.dp),
            ) { Icon(e.icon, contentDescription = null, tint = tint, modifier = Modifier.size(20.dp)) }
            Text(
                e.label,
                style = Type.caption.copy(fontSize = 11.sp, color = if (selected) M.Accent else M.PaperSoft, textAlign = TextAlign.Center),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

