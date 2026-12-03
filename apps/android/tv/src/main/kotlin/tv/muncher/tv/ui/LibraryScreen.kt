package tv.muncher.tv.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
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

private val sorts = listOf("added" to "Recently added", "title" to "A to Z", "year" to "Year", "rating" to "Rating")

/** A library's titles; kept while you open a title and come back, so nothing reloads. */
class LibraryModel(private val api: MuncherClient, private val libraryId: String) : ViewModel() {
    var sort by mutableStateOf("added")
        private set
    val cards = mutableStateListOf<Card>()
    var total by mutableIntStateOf(-1)
        private set
    private var loading = false
    /** The title that had focus last, to return to after Back. */
    var lastFocused by mutableIntStateOf(0)

    init { loadMore() }

    fun sortBy(key: String) {
        if (key == sort) return
        sort = key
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
        viewModelScope.launch {
            runCatching { api.libraryItems(libraryId, sort = forSort, offset = cards.size, limit = 100) }
                .onSuccess { page -> if (forSort == sort) { total = page.total; cards.addAll(page.items) } }
            loading = false
        }
    }
}

/** A library as a poster grid, with sort choices; pages load as focus nears the end. */
@Composable
fun LibraryScreen(libraryId: String, name: String, onOpen: (String) -> Unit) {
    val api = LocalContext.current.graph.api
    val model = viewModel(key = "library-$libraryId") { LibraryModel(api, libraryId) }
    val grid = rememberLazyGridState()
    // Focus goes to the first title when the library opens, and back to the title you opened
    // when you come back to it.
    val restore = remember { FocusRequester() }
    LaunchedEffect(model.cards.isNotEmpty(), model.sort) {
        if (model.cards.isNotEmpty()) runCatching { restore.requestFocus() }
    }

    Column(Modifier.fillMaxSize().padding(start = 24.dp, top = 32.dp, end = 40.dp)) {
        Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(name, style = Type.pageHeading)
            if (model.total >= 0) Text(if (model.total == 1) "1 title" else "${model.total} titles", style = Type.meta.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 4.dp))
        }
        Row(Modifier.padding(top = 14.dp, bottom = 18.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            sorts.forEach { (key, label) ->
                MButton(if (key == model.sort) "✓ $label" else label, { model.sortBy(key) })
            }
        }
        LazyVerticalGrid(
            columns = GridCells.Fixed(7),
            state = grid,
            contentPadding = PaddingValues(top = 6.dp, bottom = 40.dp, start = 4.dp, end = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(16.dp),
            verticalArrangement = Arrangement.spacedBy(20.dp),
        ) {
            itemsIndexed(model.cards, key = { _, c -> c.id }) { index, card ->
                PosterCard(
                    card, api.imageUrl(card.posterId),
                    onClick = { onOpen(card.id) },
                    onFocus = {
                        model.lastFocused = index
                        if (index > model.cards.size - 22) model.loadMore()
                    },
                    width = 104.dp,
                    modifier = if (index == model.lastFocused) Modifier.focusRequester(restore) else Modifier,
                )
            }
        }
    }
}
