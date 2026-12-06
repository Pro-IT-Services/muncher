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
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.withFrameNanos
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.window.Dialog
import android.view.KeyEvent as AndroidKeyEvent
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.nativeKeyCode
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import kotlinx.coroutines.delay
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.launch
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.tv.material3.Text
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.widthIn
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontStyle
import coil3.compose.AsyncImage
import tv.muncher.core.Details
import tv.muncher.core.Format
import tv.muncher.core.api.Card
import tv.muncher.core.api.Home
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.WatchlistEntry
import tv.muncher.tv.graph

/**
 * A row of Home. [waiting] are watchlist titles not in the library yet, by the stand-in card's
 * id: they show their TMDb poster and can't be opened. [continueRow] cards can be hidden.
 */
data class HomeRow(
    val title: String,
    val cards: List<Card>,
    val wide: Boolean = false,
    val continueRow: Boolean = false,
    val waiting: Map<String, WatchlistEntry> = emptyMap(),
    /** Notes under cards, by card id, such as "Now in the library". */
    val notes: Map<String, String> = emptyMap(),
)

/** Stand-in cards for watchlist titles waiting for the library have ids starting with this. */
private const val WAITING = "watchlist:"

/** What Hide from Continue watching acts on: an episode stands for its show. */
private fun hideTarget(card: Card) = if (card.kind == "episode" && card.showId != null) card.showId!! else card.id

/** The name the notice uses: an episode's show. */
private fun hideName(card: Card) = if (card.kind == "episode") card.showTitle ?: card.title else card.title

/**
 * Home: the focused title's artwork and details on top, then Continue watching (one row across
 * all libraries), the watchlist and what was added to each library. Nothing plays by itself.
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
    /** The card just hidden from Continue watching, for the notice with Undo. */
    var hidden by mutableStateOf<Card?>(null)
    var hideError by mutableStateOf("")
    /** Goes up when focus must move to [lastFocused] again (after a card left its row). */
    var refocus by mutableIntStateOf(0)
        private set

    private var home: Home? = null
    private var watchlist: List<WatchlistEntry> = emptyList()
    private var added: List<HomeRow> = emptyList()
    /** Titles hidden here (hide targets), left out until the next load leaves them out anyway. */
    private val gone = mutableSetOf<String>()

    init { refresh() }

    /** Loads the rows; on a return to Home it runs again quietly, so progress is current. */
    fun refresh() {
        viewModelScope.launch {
            try {
                val h = api.home()
                val libs = api.libraries().filter { it.kind in setOf("movie", "show", "anime", "documentary") }
                // Older servers have no watchlist: no row then.
                val wl = runCatching { api.watchlist() }.getOrDefault(emptyList())
                added = libs.map { lib -> HomeRow("Recently added in ${lib.name}", api.libraryItems(lib.id, sort = "added", limit = 20).items) }
                    .filter { it.cards.isNotEmpty() }
                home = h
                watchlist = wl
                build()
                if (hero == null) hero = rows?.firstOrNull()?.cards?.firstOrNull()
            } catch (e: Exception) {
                if (rows == null) error = "Can't load Home: ${e.message}"
            }
        }
    }

    private fun build() {
        val cont = home?.continueWatching.orEmpty().filter { hideTarget(it) !in gone }
        val entries = watchlist.take(20)
        val waiting = entries.filter { it.card == null }.associateBy { WAITING + it.id }
        val wlCards = entries.map { e -> e.card ?: Card(id = WAITING + e.id, kind = e.kind, title = e.title, year = e.year) }
        val notes = entries.filter { it.arrived && it.card != null }.associate { it.card!!.id to "Now in the library" } +
            waiting.keys.associateWith { "Waiting for the library" }
        rows = listOfNotNull(
            HomeRow("Continue watching", cont, wide = true, continueRow = true).takeIf { it.cards.isNotEmpty() },
            HomeRow("Your watchlist", wlCards, waiting = waiting, notes = notes).takeIf { it.cards.isNotEmpty() },
        ) + added
    }

    /** Hides a Continue watching card; focus moves to [focusNext] (a row/card key) once it has gone. */
    fun hide(card: Card, focusNext: String?) {
        viewModelScope.launch {
            try {
                api.setContinueHidden(hideTarget(card), true)
            } catch (e: Exception) {
                hidden = null
                hideError = "Can't hide this: ${e.message}"
                return@launch
            }
            hideError = ""
            gone += hideTarget(card)
            hidden = card
            lastFocused = focusNext
            if (hero?.id == card.id) hero = null
            build()
            refocus++
        }
    }

    /** Shows the hidden card again. */
    fun undo() {
        val card = hidden ?: return
        hidden = null
        viewModelScope.launch {
            try {
                api.setContinueHidden(hideTarget(card), false)
                gone -= hideTarget(card)
                // The card is back where it was (the row's data still has it); focus goes to it.
                lastFocused = "Continue watching/${card.id}"
                build()
                refocus++
            } catch (e: Exception) {
                hideError = "Can't show it again: ${e.message}"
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
    // Every title's header details in one call (per 100), so the header changes with focus at once.
    LaunchedEffect(rows) { rows?.let { r -> graph.summaries.load(r.flatMap { row -> row.cards.filter { it.id !in row.waiting }.map { it.showId ?: it.id } }) } }
    val adapt = LocalAdapt.current
    LaunchedEffect(rows) {
        // A remote needs a starting point; a touch screen shows no focus and keeps its scroll.
        if (adapt.tv && !rows.isNullOrEmpty() && !entered) {
            entered = true
            runCatching { first.requestFocus() }
        }
    }
    // A hidden card left its row: focus goes to its neighbour (or the next row) once drawn.
    LaunchedEffect(model.refocus) {
        if (model.refocus > 0 && adapt.tv) {
            withFrameNanos { }
            runCatching { first.requestFocus() }
        }
    }
    val keys = rows.orEmpty().flatMap { r -> r.cards.map { "${r.title}/${it.id}" } }.toSet()
    val restoreKey = model.lastFocused?.takeIf { it in keys }

    // Holding OK on a Continue watching card offers to hide it.
    var menu by remember { mutableStateOf<Pair<Card, String?>?>(null) }
    menu?.let { (card, next) ->
        HideDialog(card, onHide = { menu = null; model.hide(card, next) }, onCancel = { menu = null })
    }
    /** The menu for [card] in [row]; focus moves next to the card to its right, else left, else the next row. */
    fun longPress(card: Card, row: HomeRow, list: List<HomeRow>): () -> Unit = {
        val i = row.cards.indexOf(card)
        val neighbour = row.cards.getOrNull(i + 1) ?: row.cards.getOrNull(i - 1)
        val next = neighbour?.let { "${row.title}/${it.id}" }
            ?: list.getOrNull(list.indexOf(row) + 1)?.let { r -> r.cards.firstOrNull()?.let { "${r.title}/${it.id}" } }
        menu = card to next
    }
    val listState = rememberLazyListState()
    val showNotice = model.hidden != null || model.hideError.isNotEmpty()
    LaunchedEffect(model.hidden) {
        if (model.hidden != null) {
            // The notice goes above the rows: bring it into view.
            withFrameNanos { }
            listState.scrollToItem(0)
            delay(8_000)
            model.hidden = null
        }
    }
    LaunchedEffect(model.hideError) {
        if (model.hideError.isNotEmpty()) { delay(8_000); model.hideError = "" }
    }

    if (adapt.touch) {
        TouchHome(rows, error, hero, api, onOpen, onPlay, listState, showNotice, notice = { HideNotice(model, null) }, onLongPress = { card, row -> longPress(card, row, rows.orEmpty())() })
        return
    }
    Box(Modifier.fillMaxSize()) {
        Hero(hero, api)
        val list = rows
        when {
            error.isNotEmpty() -> Text(error, style = Type.body.copy(color = M.Error), modifier = Modifier.padding(start = 24.dp, top = 60.dp))
            list == null -> Unit
            list.isEmpty() && model.hidden == null -> Text("Nothing here yet. Add a library on the web under Server → Libraries.", style = Type.body, modifier = Modifier.padding(start = 24.dp, top = 300.dp))
            // The rows scroll below the header, never over its text.
            else -> LazyColumn(
                Modifier.padding(top = 262.dp),
                state = listState,
                contentPadding = PaddingValues(top = 28.dp, bottom = 48.dp),
                verticalArrangement = Arrangement.spacedBy(26.dp),
            ) {
                if (showNotice) {
                    // Up from the first row reaches Undo.
                    item(key = "notice") { HideNotice(model, first) }
                }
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
                                val waiting = row.waiting[card.id]
                                when {
                                    row.wide -> WideCard(
                                        card, api.imageUrl(card.backdropId ?: card.posterId), onClick = { open(card, onOpen, onPlay) }, onFocus = focus, modifier = m,
                                        onLongClick = if (row.continueRow) longPress(card, row, list) else null,
                                    )
                                    // Not in the library yet: its TMDb poster, and nothing to open.
                                    waiting != null -> PosterCard(card, waiting.posterUrl, onClick = {}, onFocus = focus, modifier = m, note = row.notes[card.id])
                                    else -> PosterCard(card, api.imageUrl(card.posterId), onClick = { onOpen(card.id) }, onFocus = focus, modifier = m, note = row.notes[card.id])
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

/** Asks before hiding a Continue watching card. */
@Composable
private fun HideDialog(card: Card, onHide: () -> Unit, onCancel: () -> Unit) {
    Dialog(onDismissRequest = onCancel) {
        val hide = remember { FocusRequester() }
        LaunchedEffect(Unit) { runCatching { hide.requestFocus() } }
        // OK is still held from the long press that opened this: its repeats and its release
        // must not press Hide. Only a fresh press counts.
        var armed by remember { mutableStateOf(false) }
        Column(
            Modifier.onPreviewKeyEvent { e ->
                val code = e.key.nativeKeyCode
                if (code != AndroidKeyEvent.KEYCODE_DPAD_CENTER && code != AndroidKeyEvent.KEYCODE_ENTER && code != AndroidKeyEvent.KEYCODE_NUMPAD_ENTER) return@onPreviewKeyEvent false
                if (e.type == KeyEventType.KeyDown && e.nativeKeyEvent.repeatCount == 0) armed = true
                !armed
            }.width(440.dp).background(M.Surface, RoundedCornerShape(16.dp)).padding(28.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Text(hideName(card), style = Type.pageHeading.copy(fontSize = 22.sp), maxLines = 2, overflow = TextOverflow.Ellipsis)
            Text("Your progress is kept. Playing it again brings it back.", style = Type.body)
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                MButton("Hide from Continue Watching", onHide, Modifier.focusRequester(hide))
                MButton("Cancel", onCancel)
            }
        }
    }
}

/**
 * "{title} is hidden from Continue Watching. Your progress is kept." with Undo, for 8 seconds.
 * When Undo had focus as it goes, focus goes back to the rows ([rows]).
 */
@Composable
private fun HideNotice(model: HomeModel, rows: FocusRequester?) {
    val card = model.hidden
    val side = if (LocalAdapt.current.compact) 16.dp else 24.dp
    var undoFocused by remember { mutableStateOf(false) }
    androidx.compose.runtime.DisposableEffect(Unit) {
        onDispose { if (undoFocused && rows != null) runCatching { rows.requestFocus() } }
    }
    if (card == null) {
        if (model.hideError.isNotEmpty()) Text(model.hideError, style = Type.body.copy(color = M.Error), modifier = Modifier.padding(horizontal = side))
        return
    }
    Row(
        Modifier.padding(horizontal = side).clip(RoundedCornerShape(10.dp)).background(M.Surface).padding(start = 16.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text("${hideName(card)} is hidden from Continue Watching. Your progress is kept.", style = Type.body.copy(color = M.Paper), modifier = Modifier.weight(1f, fill = false))
        MButton("Undo", { model.undo() }, Modifier.onFocusChanged { undoFocused = it.hasFocus })
    }
}

/**
 * Home on a touch screen: the header is the first title's and scrolls away with the rows;
 * tapping it opens that title. A long touch on a Continue watching card offers to hide it.
 */
@Composable
private fun TouchHome(
    rows: List<HomeRow>?,
    error: String,
    hero: Card?,
    api: MuncherClient,
    onOpen: (String) -> Unit,
    onPlay: (String, Long) -> Unit,
    state: androidx.compose.foundation.lazy.LazyListState,
    showNotice: Boolean,
    notice: @Composable () -> Unit,
    onLongPress: (Card, HomeRow) -> Unit,
) {
    val side = if (LocalAdapt.current.compact) 16.dp else 24.dp
    LazyColumn(Modifier.fillMaxSize(), state = state, contentPadding = PaddingValues(bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(22.dp)) {
        if (showNotice) item(key = "notice") { notice() }
        if (hero != null) item(key = "hero") { TouchHero(hero, api) { if (!hero.id.startsWith(WAITING)) onOpen(hero.showId ?: hero.id) } }
        when {
            error.isNotEmpty() -> item { Text(error, style = Type.body.copy(color = M.Error), modifier = Modifier.padding(horizontal = side, vertical = 40.dp)) }
            rows == null -> Unit
            rows.isEmpty() -> item { Text("Nothing here yet. Add a library on the web under Server → Libraries.", style = Type.body, modifier = Modifier.padding(horizontal = side, vertical = 40.dp)) }
            else -> items(rows, key = { it.title }) { row ->
                Column {
                    Text(row.title, style = Type.rowHeading, modifier = Modifier.padding(start = side, bottom = 10.dp))
                    LazyRow(
                        contentPadding = PaddingValues(horizontal = side),
                        horizontalArrangement = Arrangement.spacedBy(if (row.wide) 14.dp else 12.dp),
                    ) {
                        items(row.cards, key = { it.id }) { card ->
                            val waiting = row.waiting[card.id]
                            when {
                                row.wide -> WideCard(
                                    card, api.imageUrl(card.backdropId ?: card.posterId), onClick = { open(card, onOpen, onPlay) },
                                    onLongClick = if (row.continueRow) ({ onLongPress(card, row) }) else null,
                                )
                                waiting != null -> PosterCard(card, waiting.posterUrl, onClick = {}, note = row.notes[card.id])
                                else -> PosterCard(card, api.imageUrl(card.posterId), onClick = { onOpen(card.id) }, note = row.notes[card.id])
                            }
                        }
                    }
                }
            }
        }
    }
}

/** The touch layout's header: the picture across the width, the logo or name, tagline and facts on it. */
@Composable
private fun TouchHero(card: Card, api: MuncherClient, onClick: () -> Unit) {
    val titleId = card.showId ?: card.id
    val d = rememberSummary(titleId.takeUnless { it.startsWith(WAITING) })
    val adapt = LocalAdapt.current
    val compact = adapt.compact
    var logoFailed by remember(titleId) { mutableStateOf(false) }
    // A phone on its side is short: the header leaves room for the first row below it.
    val tall = minOf(if (compact) 300 else 340, (adapt.heightDp * 0.6f).toInt())
    Focusable(onClick, Modifier.fillMaxWidth().height(tall.dp)) {
        Box(Modifier.fillMaxSize()) {
            Artwork(api.imageUrl(card.backdropId ?: card.posterId), Modifier.fillMaxSize(), corner = 0.dp)
            Box(Modifier.fillMaxSize().background(Brush.verticalGradient(0.2f to Color.Transparent, 0.62f to M.Ground.copy(alpha = 0.75f), 1f to M.Ground)))
            Column(
                Modifier.align(Alignment.BottomStart).padding(horizontal = if (compact) 16.dp else 24.dp).widthIn(max = 520.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                val name = card.showTitle ?: card.title
                val logo = d?.let { api.imageUrl(it.logoId) }?.takeIf { !logoFailed }
                if (logo != null) {
                    AsyncImage(
                        model = logo, contentDescription = name, contentScale = ContentScale.Fit, alignment = Alignment.CenterStart,
                        onError = { logoFailed = true }, modifier = Modifier.widthIn(max = 260.dp).heightIn(max = 80.dp),
                    )
                } else {
                    Text(name, style = Type.title.copy(fontSize = 34.sp, lineHeight = 36.sp), maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                if (d != null && card.kind != "episode" && d.tagline.isNotEmpty()) {
                    Text(d.tagline, style = Type.body.copy(fontStyle = FontStyle.Italic, color = M.Paper), maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                Text(heroLine(card, d), style = Type.meta, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

/** Episode name and code, year, genres, length or time left, and the best known score. */
private fun heroLine(card: Card, d: tv.muncher.core.api.ItemDetail?): String {
    val score = d?.let { Details.scores(it).firstOrNull() }
    return listOfNotNull(
        card.title.takeIf { card.kind == "episode" },
        Format.episodeCode(card),
        card.year?.toString(),
        d?.takeIf { card.kind != "episode" }?.let { Details.genres(it, 2).joinToString(", ").ifEmpty { null } },
        card.runtimeMs?.let { Format.duration(it) }.takeIf { card.positionMs == 0L },
        Format.timeLeft(card),
        score?.let { "${it.source} ${it.value}" },
    ).joinToString("    ")
}

/** Continue watching plays straight away; other cards open their page. */
private fun open(card: Card, onOpen: (String) -> Unit, onPlay: (String, Long) -> Unit) {
    if (card.kind == "movie" || card.kind == "episode") onPlay(card.id, card.positionMs) else onOpen(card.id)
}

/** The focused title's backdrop, logo, tagline and facts, from the details loaded for all of Home. */
@Composable
private fun Hero(card: Card?, api: MuncherClient) {
    if (card == null) return
    val titleId = card.showId ?: card.id // an episode shows its show's logo
    val d = rememberSummary(titleId.takeUnless { it.startsWith(WAITING) })
    var logoFailed by remember(titleId) { mutableStateOf(false) }
    Box(Modifier.fillMaxWidth().height(350.dp)) {
        Artwork(api.imageUrl(card.backdropId ?: card.posterId), Modifier.align(Alignment.TopEnd).width(730.dp).height(350.dp), corner = 0.dp)
        Box(Modifier.align(Alignment.TopEnd).width(730.dp).height(350.dp).background(heroScrim))
        Box(Modifier.fillMaxSize().background(bottomScrim))
        Column(Modifier.padding(start = 24.dp, top = 52.dp).width(460.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            val name = card.showTitle ?: card.title
            val logo = d?.let { api.imageUrl(it.logoId) }?.takeIf { !logoFailed }
            if (logo != null) {
                AsyncImage(
                    model = logo,
                    contentDescription = name,
                    contentScale = ContentScale.Fit,
                    alignment = Alignment.CenterStart,
                    onError = { logoFailed = true },
                    modifier = Modifier.widthIn(max = 320.dp).heightIn(max = 95.dp),
                )
            } else {
                Text(name, style = Type.title, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
            if (d != null && card.kind != "episode" && d.tagline.isNotEmpty()) {
                Text(d.tagline, style = Type.body.copy(fontStyle = FontStyle.Italic, color = M.Paper), maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
            Text(heroLine(card, d), style = Type.meta, maxLines = 1)
        }
        Spacer(Modifier.height(1.dp))
    }
}
