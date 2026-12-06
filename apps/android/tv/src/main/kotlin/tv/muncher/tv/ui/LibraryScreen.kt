package tv.muncher.tv.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.snapshotFlow
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.tv.material3.Text
import kotlinx.coroutines.launch
import tv.muncher.core.api.Card
import tv.muncher.core.api.MuncherClient
import tv.muncher.tv.graph

/** Each sort with its name, and its name when reversed: one press picks it, the next turns it round. */
private val sorts = listOf(
    Triple("added", "Recently added", "Oldest added"),
    Triple("title", "A to Z", "Z to A"),
    Triple("year", "Newest year", "Oldest year"),
    Triple("rating", "Highest rated", "Lowest rated"),
)

/** A library's titles; kept while you open a title and come back, so nothing reloads. */
class LibraryModel(private val api: MuncherClient, private val libraryId: String) : ViewModel() {
    var sort by mutableStateOf("added")
        private set
    var reverse by mutableStateOf(false)
        private set
    val cards = mutableStateListOf<Card>()
    var total by mutableIntStateOf(-1)
        private set
    private var loading = false
    /** The title that had focus last, to return to after Back. */
    var lastFocused by mutableIntStateOf(0)

    init { loadMore() }

    /** Picks a sort; picking the current one again reverses it. */
    fun sortBy(key: String) {
        if (key == sort) reverse = !reverse else { sort = key; reverse = false }
        cards.clear()
        total = -1
        lastFocused = 0
        loading = false
        loadMore()
    }

    fun loadMore() {
        if (loading || (total >= 0 && cards.size >= total)) return
        loading = true
        val forSort = sort
        val forReverse = reverse
        viewModelScope.launch {
            runCatching { api.libraryItems(libraryId, sort = forSort, offset = cards.size, limit = 100, reverse = forReverse) }
                .onSuccess { page -> if (forSort == sort && forReverse == reverse) { total = page.total; cards.addAll(page.items) } }
            loading = false
        }
    }
}

/**
 * A library as a poster grid, with a search box and sort choices; pages load as focus nears the
 * end. While searching, the grid shows the library's matches, best first; choosing a sort ends
 * the search.
 */
@Composable
fun LibraryScreen(libraryId: String, name: String, onOpen: (String) -> Unit) {
    val api = LocalContext.current.graph.api
    val model = viewModel(key = "library-$libraryId") { LibraryModel(api, libraryId) }
    val search = viewModel(key = "library-search-$libraryId") { SearchModel(api, libraryId) }
    val searching = search.searching
    val cards = if (searching) search.result?.items.orEmpty() else model.cards
    val grid = rememberLazyGridState()
    // Focus goes to the first title when the library opens, and back to the title you opened
    // when you come back to it.
    val restore = remember { FocusRequester() }
    val adapt = LocalAdapt.current
    LaunchedEffect(model.cards.isNotEmpty(), model.sort, model.reverse) {
        // Touch screens show no focus, and the grid keeps its own scroll position.
        if (adapt.tv && model.cards.isNotEmpty()) runCatching { restore.requestFocus() }
    }
    LaunchedEffect(model.sort, model.reverse, search.result) { if (adapt.touch) grid.scrollToItem(0) }
    // The next page loads as the end comes near, whether by focus or by swiping.
    LaunchedEffect(grid) {
        snapshotFlow { grid.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0 }
            .collect { last -> if (!search.searching && model.cards.isNotEmpty() && last > model.cards.size - 22) model.loadMore() }
    }
    val pad = when { adapt.tv -> PaddingValues(start = 24.dp, top = 32.dp, end = 40.dp); adapt.compact -> PaddingValues(start = 16.dp, top = 16.dp, end = 16.dp); else -> PaddingValues(start = 24.dp, top = 20.dp, end = 24.dp) }

    Column(Modifier.fillMaxSize().padding(pad)) {
        Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(name, style = Type.pageHeading)
            val count = when {
                !searching -> if (model.total < 0) "" else if (model.total == 1) "1 title" else "${model.total} titles"
                search.result == null || search.waiting -> ""
                else -> if (cards.size == 1) "1 match" else "${cards.size} matches"
            }
            if (count.isNotEmpty()) Text(count, style = Type.meta.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 4.dp))
        }
        val field = @Composable { m: Modifier -> SearchField(search.query, search::type, "Search $name", m, small = true) }
        // A touch screen puts the search box on its own line; a TV's fits in the row of sorts.
        if (adapt.touch) field(Modifier.padding(top = 12.dp).widthIn(max = 460.dp).fillMaxWidth())
        Row(
            Modifier.padding(top = if (adapt.tv) 14.dp else 10.dp, bottom = if (adapt.tv) 18.dp else 10.dp).horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (adapt.tv) field(Modifier.width(230.dp))
            sorts.forEach { (key, label, reversed) ->
                val on = key == model.sort && !searching
                MButton(
                    when { !on -> label; model.reverse -> "↑ $reversed"; else -> "↓ $label" },
                    {
                        if (searching) {
                            // Ends the search, listing the library this way (as it was, if it is the current sort).
                            search.type("")
                            if (key != model.sort) model.sortBy(key)
                        } else {
                            model.sortBy(key)
                        }
                    },
                    selected = on,
                )
            }
        }
        when {
            searching && search.error.isNotEmpty() -> Text("Can't search: ${search.error}", style = Type.body.copy(color = M.Error))
            searching && search.result != null && !search.waiting && cards.isEmpty() -> Text("Nothing in $name matches “${search.query.trim()}”.", style = Type.body)
        }
        LazyVerticalGrid(
            // A TV's screen is always 960 dp wide; touch screens fit as many as they can.
            columns = if (adapt.tv) GridCells.Fixed(7) else GridCells.Adaptive(if (adapt.compact) 100.dp else 120.dp),
            state = grid,
            contentPadding = PaddingValues(top = 6.dp, bottom = 40.dp, start = 4.dp, end = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(if (adapt.compact) 10.dp else 16.dp),
            verticalArrangement = Arrangement.spacedBy(20.dp),
        ) {
            itemsIndexed(cards, key = { _, c -> c.id }) { index, card ->
                val key = "s-${card.id}"
                val target = if (searching) key == search.lastFocused else index == model.lastFocused
                PosterCard(
                    card, api.imageUrl(card.posterId),
                    onClick = { if (searching) search.lastFocused = key; onOpen(card.id) },
                    onFocus = { if (searching) search.lastFocused = key else model.lastFocused = index },
                    width = if (adapt.tv) 104.dp else null,
                    modifier = if (target) Modifier.focusRequester(restore) else Modifier,
                )
            }
        }
    }
}
