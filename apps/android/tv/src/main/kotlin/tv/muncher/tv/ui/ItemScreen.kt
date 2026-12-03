package tv.muncher.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import tv.muncher.core.Format
import tv.muncher.core.api.Card
import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.MuncherClient
import tv.muncher.tv.graph

/** A movie's or episode's page, or a show's seasons and episodes. */
@Composable
fun ItemScreen(id: String, onOpen: (String) -> Unit, onPlay: (String, Long) -> Unit) {
    val api = LocalContext.current.graph.api
    var item by remember(id) { mutableStateOf<ItemDetail?>(null) }
    var error by remember(id) { mutableStateOf("") }
    LaunchedEffect(id) {
        runCatching { api.item(id) }.onSuccess { item = it }.onFailure { error = "Can't load this title: ${it.message}" }
    }
    val it = item
    Box(Modifier.fillMaxSize().background(M.Ground)) {
        when {
            error.isNotEmpty() -> Text(error, style = Type.body.copy(color = M.Error), modifier = Modifier.padding(68.dp))
            it == null -> Unit
            it.kind == "show" || it.kind == "season" -> ShowPage(it, api, onPlay)
            else -> PlayablePage(it, api, onPlay)
        }
    }
}

@Composable
private fun Backdrop(url: String?) {
    Box(Modifier.fillMaxSize()) {
        Artwork(url, Modifier.fillMaxSize(), corner = 0.dp)
        Box(Modifier.fillMaxSize().background(heroScrim))
        Box(Modifier.fillMaxSize().background(bottomScrim))
    }
}

@Composable
private fun PlayablePage(item: ItemDetail, api: MuncherClient, onPlay: (String, Long) -> Unit) {
    Backdrop(api.imageUrl(item.backdropId ?: item.stillId))
    val first = remember { FocusRequester() }
    LaunchedEffect(item.id) { runCatching { first.requestFocus() } }
    val position = item.userData?.positionMs ?: 0
    val version = item.versions.firstOrNull()
    Column(Modifier.padding(start = 68.dp, top = 60.dp).width(540.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(item.title, style = Type.title.copy(fontSize = 54.sp), maxLines = 3, overflow = TextOverflow.Ellipsis)
        Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
            listOfNotNull(
                item.year?.toString(),
                item.genres.take(2).joinToString(", ").ifEmpty { null },
                item.runtimeMs?.let { Format.duration(it) },
                item.contentRating.ifEmpty { null },
            ).forEach { Text(it, style = Type.meta) }
        }
        if (version != null) {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                if (version.width >= 3200) Badge("4K") else if (version.width >= 1800) Badge("HD")
                version.hdrFormat.takeIf { it.isNotEmpty() }?.let { Badge(it) }
                version.audioCodec.takeIf { it.isNotEmpty() }?.let { Badge(it.uppercase()) }
            }
        }
        if (item.overview.isNotEmpty()) Text(item.overview, style = Type.body.copy(fontSize = 15.sp), maxLines = 5, overflow = TextOverflow.Ellipsis)
        Spacer(Modifier.height(4.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            if (position > 0) {
                MButton("Resume from ${Format.clock(position)}", { onPlay(item.id, position) }, Modifier.focusRequester(first), icon = Icons.Play, large = true)
                MButton("Play from start", { onPlay(item.id, 0) }, large = true)
            } else {
                MButton("Play", { onPlay(item.id, 0) }, Modifier.focusRequester(first), icon = Icons.Play, large = true)
            }
        }
        val cast = item.cast.take(4)
        if (cast.isNotEmpty()) {
            Spacer(Modifier.height(10.dp))
            Text("Cast", style = Type.rowHeading.copy(color = M.PaperSoft))
            Row(horizontalArrangement = Arrangement.spacedBy(22.dp)) {
                cast.forEach { c ->
                    Column {
                        Text(c.name, style = Type.cardTitle)
                        if (c.character.isNotEmpty()) Text(c.character, style = Type.caption)
                    }
                }
            }
        }
    }
}

@Composable
private fun ShowPage(show: ItemDetail, api: MuncherClient, onPlay: (String, Long) -> Unit) {
    val seasons = show.children.filter { it.kind == "season" }
    var season by remember(show.id) { mutableStateOf(show.nextUp?.let { up -> seasons.firstOrNull { it.indexNumber == up.parentIndexNumber } } ?: seasons.firstOrNull()) }
    var episodes by remember(show.id) { mutableStateOf<List<Card>>(if (seasons.isEmpty()) show.children else emptyList()) }
    LaunchedEffect(season?.id) {
        season?.let { s -> runCatching { api.children(s.id) }.onSuccess { episodes = it } }
    }
    Box(Modifier.fillMaxSize().background(M.Ground))
    Row(Modifier.fillMaxSize().padding(start = 68.dp, top = 48.dp, end = 48.dp)) {
        Column(Modifier.width(235.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(show.title, style = Type.title.copy(fontSize = 38.sp, lineHeight = 40.sp), maxLines = 3, overflow = TextOverflow.Ellipsis)
            show.year?.let { Text(it.toString(), style = Type.meta) }
            if (show.overview.isNotEmpty()) Text(show.overview, style = Type.body.copy(fontSize = 13.sp), maxLines = 4, overflow = TextOverflow.Ellipsis)
            show.nextUp?.let { up ->
                MButton("${if (up.positionMs > 0) "Resume" else "Play"} ${Format.episodeCode(up) ?: ""}", { onPlay(up.id, up.positionMs) }, icon = Icons.Play)
            }
            Spacer(Modifier.height(8.dp))
            seasons.forEach { s ->
                Focusable(onClick = { season = s }, onFocus = { season = s }) { focused ->
                    val selected = s.id == season?.id
                    Row(
                        Modifier.fillMaxWidth().clip(RoundedCornerShape(9.dp))
                            .background(if (focused) M.Amber else if (selected) M.Amber.copy(alpha = 0.14f) else androidx.compose.ui.graphics.Color.Transparent)
                            .padding(horizontal = 12.dp, vertical = 9.dp),
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        val color = if (focused) M.Ink else if (selected) M.Amber else M.PaperSoft
                        Text(s.title.ifEmpty { "Season ${s.indexNumber}" }, style = Type.cardTitle.copy(color = color, fontSize = 14.sp))
                        if (s.played) Icon(Icons.Check, "Watched", tint = color, modifier = Modifier.size(14.dp))
                    }
                }
            }
        }
        LazyColumn(
            Modifier.padding(start = 40.dp),
            contentPadding = PaddingValues(vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            items(episodes, key = { it.id }) { ep -> EpisodeRow(ep, api, onPlay) }
        }
    }
}

@Composable
private fun EpisodeRow(ep: Card, api: MuncherClient, onPlay: (String, Long) -> Unit) {
    Focusable(onClick = { onPlay(ep.id, ep.positionMs) }) { focused ->
        Row(
            Modifier.muncherFocus(focused, corner = 12.dp, scale = 1.02f)
                .clip(RoundedCornerShape(12.dp))
                .background(if (focused) M.Surface else androidx.compose.ui.graphics.Color.Transparent)
                .padding(9.dp),
            horizontalArrangement = Arrangement.spacedBy(16.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.width(150.dp).height(84.dp)) {
                Artwork(api.imageUrl(ep.backdropId ?: ep.posterId), Modifier.fillMaxSize(), corner = 7.dp)
                ProgressBar(Format.progress(ep), Modifier.align(Alignment.BottomStart))
            }
            Column(Modifier.width(380.dp)) {
                val runtime = ep.runtimeMs?.let { ", ${Format.duration(it)}" } ?: ""
                Text("Episode ${ep.indexNumber ?: ""}$runtime${Format.timeLeft(ep)?.let { ", $it" } ?: ""}", style = Type.caption)
                Text(ep.title, style = Type.cardTitle.copy(fontSize = 16.sp, color = if (focused) M.Paper else M.PaperSoft), maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (ep.played) Icon(Icons.Check, "Watched", tint = M.Ok, modifier = Modifier.size(16.dp))
        }
    }
}
