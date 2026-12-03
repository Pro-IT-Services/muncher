package tv.muncher.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.launch
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Text
import tv.muncher.core.Format
import tv.muncher.core.api.Card
import tv.muncher.core.api.MuncherClient
import tv.muncher.tv.graph

data class HomeRow(val title: String, val cards: List<Card>, val wide: Boolean = false)

/**
 * Home: the focused title's artwork and details on top, then Continue watching (one row across
 * all libraries) and what was added to each library. Nothing plays by itself.
 */
/** Home's rows; kept while you open a title and come back, so nothing reloads. */
class HomeModel(private val api: MuncherClient) : ViewModel() {
    var rows by mutableStateOf<List<HomeRow>?>(null)
        private set
    var error by mutableStateOf("")
        private set
    var hero by mutableStateOf<Card?>(null)
    /** The card that had focus last ("row title/card id"), to return to after Back. */
    var lastFocused by mutableStateOf<String?>(null)

    init { refresh() }

    /** Loads the rows; on a return to Home it runs again quietly, so progress is current. */
    fun refresh() {
        viewModelScope.launch {
            try {
                val home = api.home()
                val libs = api.libraries().filter { it.kind in setOf("movie", "show", "anime", "documentary") }
                val added = libs.map { lib -> HomeRow("Recently added in ${lib.name}", api.libraryItems(lib.id, sort = "added", limit = 20).items) }
                rows = listOfNotNull(HomeRow("Continue watching", home.continueWatching, wide = true).takeIf { it.cards.isNotEmpty() }) +
                    added.filter { it.cards.isNotEmpty() }
                if (hero == null) hero = rows?.firstOrNull()?.cards?.firstOrNull()
            } catch (e: Exception) {
                if (rows == null) error = "Can't load Home: ${e.message}"
            }
        }
    }
}

@Composable
fun HomeScreen(onOpen: (String) -> Unit, onPlay: (String, Long) -> Unit) {
    val graph = LocalContext.current.graph
    val api = remember { graph.api }
    val model = viewModel { HomeModel(api) }
    val rows = model.rows
    val error = model.error
    val hero = model.hero
    // Focus starts on the first card, and comes back to the card you opened after Back.
    val first = remember { FocusRequester() }
    var entered by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) { if (model.rows != null) model.refresh() }
    LaunchedEffect(rows) {
        if (!rows.isNullOrEmpty() && !entered) {
            entered = true
            runCatching { first.requestFocus() }
        }
    }
    val keys = rows.orEmpty().flatMap { r -> r.cards.map { "${r.title}/${it.id}" } }.toSet()
    val restoreKey = model.lastFocused?.takeIf { it in keys }

    Box(Modifier.fillMaxSize()) {
        Hero(hero, api)
        val list = rows
        when {
            error.isNotEmpty() -> Text(error, style = Type.body.copy(color = M.Error), modifier = Modifier.padding(start = 24.dp, top = 60.dp))
            list == null -> Unit
            list.isEmpty() -> Text("Nothing here yet. Add a library on the web under Server → Libraries.", style = Type.body, modifier = Modifier.padding(start = 24.dp, top = 300.dp))
            else -> LazyColumn(
                contentPadding = PaddingValues(top = 290.dp, bottom = 48.dp),
                verticalArrangement = Arrangement.spacedBy(26.dp),
            ) {
                items(list, key = { it.title }) { row ->
                    Column {
                        Text(row.title, style = Type.rowHeading, modifier = Modifier.padding(start = 24.dp, bottom = 12.dp))
                        LazyRow(
                            contentPadding = PaddingValues(horizontal = 24.dp, vertical = 6.dp),
                            horizontalArrangement = Arrangement.spacedBy(if (row.wide) 18.dp else 14.dp),
                        ) {
                            items(row.cards, key = { it.id }) { card ->
                                val key = "${row.title}/${card.id}"
                                val target = restoreKey?.let { it == key } ?: (row === list.first() && card === row.cards.first())
                                val m = if (target) Modifier.focusRequester(first) else Modifier
                                val focus = { model.hero = card; model.lastFocused = key }
                                if (row.wide) {
                                    WideCard(card, api.imageUrl(card.backdropId ?: card.posterId), onClick = { open(card, onOpen, onPlay) }, onFocus = focus, modifier = m)
                                } else {
                                    PosterCard(card, api.imageUrl(card.posterId), onClick = { onOpen(card.id) }, onFocus = focus, modifier = m)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

/** Continue watching plays straight away; other cards open their page. */
private fun open(card: Card, onOpen: (String) -> Unit, onPlay: (String, Long) -> Unit) {
    if (card.kind == "movie" || card.kind == "episode") onPlay(card.id, card.positionMs) else onOpen(card.id)
}

@Composable
private fun Hero(card: Card?, api: MuncherClient) {
    if (card == null) return
    Box(Modifier.fillMaxWidth().height(350.dp)) {
        Artwork(api.imageUrl(card.backdropId ?: card.posterId), Modifier.align(Alignment.TopEnd).width(730.dp).height(350.dp), corner = 0.dp)
        Box(Modifier.align(Alignment.TopEnd).width(730.dp).height(350.dp).background(heroScrim))
        Box(Modifier.fillMaxSize().background(bottomScrim))
        Column(Modifier.padding(start = 24.dp, top = 56.dp).width(460.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(card.showTitle ?: card.title, style = Type.title, maxLines = 2, overflow = TextOverflow.Ellipsis)
            val line = listOfNotNull(
                card.title.takeIf { card.kind == "episode" },
                Format.episodeCode(card),
                card.year?.toString(),
                card.runtimeMs?.let { Format.duration(it) }.takeIf { card.positionMs == 0L },
                Format.timeLeft(card),
            ).joinToString("    ")
            Text(line, style = Type.meta, maxLines = 1)
        }
        Spacer(Modifier.height(1.dp))
    }
}
