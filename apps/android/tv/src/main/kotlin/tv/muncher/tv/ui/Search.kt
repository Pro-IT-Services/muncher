package tv.muncher.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import tv.muncher.core.api.Card
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.SearchResult
import tv.muncher.tv.graph

/** What the app can open: other kinds (music, books, photos) are left out of results. */
val watchable = setOf("movie", "show", "season", "episode")

/**
 * Searching as you type, everywhere or in one library: the server is asked once typing pauses
 * for a moment. The last answer stays while the next loads, so results don't blink.
 */
class SearchModel(private val api: MuncherClient, private val libraryId: String? = null) : ViewModel() {
    var query by mutableStateOf("")
        private set
    var result by mutableStateOf<SearchResult?>(null)
        private set
    var error by mutableStateOf("")
        private set
    /** Typed, not answered yet. */
    var waiting by mutableStateOf(false)
        private set
    /** The result opened last, to come back to after Back. */
    var lastFocused by mutableStateOf<String?>(null)
    private var job: Job? = null

    val searching get() = query.isNotBlank()

    fun type(q: String) {
        query = q
        job?.cancel()
        val text = q.trim()
        if (text.isEmpty()) {
            result = null
            error = ""
            waiting = false
            return
        }
        waiting = true
        job = viewModelScope.launch {
            delay(300)
            try {
                result = api.search(text, libraryId, if (libraryId != null) 100 else 60)
                error = ""
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = e.message ?: "The server did not answer."
            }
            waiting = false
        }
    }
}

/**
 * A search field: a remote's centre button or a tap opens the keyboard, and its Search key
 * closes it (and, with a remote, goes down to the results). Up and down leave the field, and so
 * do left at the start of the text and right at its end. Touch screens get a clear button.
 */
@Composable
fun SearchField(value: String, onChange: (String) -> Unit, placeholder: String, modifier: Modifier = Modifier, small: Boolean = false) {
    var focused by remember { mutableStateOf(false) }
    val keyboard = LocalSoftwareKeyboardController.current
    val focusManager = LocalFocusManager.current
    val tv = LocalAdapt.current.tv
    // The text with its cursor, so arrows know whether they are at an end.
    var field by remember { mutableStateOf(TextFieldValue(value, TextRange(value.length))) }
    if (field.text != value) field = TextFieldValue(value, TextRange(value.length))
    BasicTextField(
        value = field,
        onValueChange = {
            field = it
            if (it.text != value) onChange(it.text)
        },
        singleLine = true,
        textStyle = Type.body.copy(color = M.Paper, fontSize = if (small) 14.sp else 17.sp, fontWeight = FontWeight.Medium),
        cursorBrush = SolidColor(M.Accent),
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
        keyboardActions = KeyboardActions(onSearch = {
            keyboard?.hide()
            if (tv) focusManager.moveFocus(FocusDirection.Down)
        }),
        modifier = modifier.onFocusChanged { focused = it.isFocused }.onPreviewKeyEvent { e ->
            if (e.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
            val sel = field.selection
            when (e.key) {
                Key.DirectionDown -> focusManager.moveFocus(FocusDirection.Down)
                Key.DirectionUp -> focusManager.moveFocus(FocusDirection.Up)
                Key.DirectionLeft -> sel.collapsed && sel.start == 0 && focusManager.moveFocus(FocusDirection.Left)
                Key.DirectionRight -> sel.collapsed && sel.end == field.text.length && focusManager.moveFocus(FocusDirection.Right)
                else -> false
            }
        },
        decorationBox = { inner ->
            val shape = RoundedCornerShape(10.dp)
            Row(
                Modifier.clip(shape).background(M.Raised).border(if (focused) 2.dp else 1.dp, if (focused) M.Accent else M.Line, shape)
                    .height(if (small) 36.dp else 46.dp).padding(start = 12.dp, end = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Search, contentDescription = null, tint = M.Quiet, modifier = Modifier.size(if (small) 15.dp else 18.dp))
                Spacer(Modifier.width(10.dp))
                Box(Modifier.weight(1f)) {
                    if (value.isEmpty()) Text(placeholder, style = Type.body.copy(color = M.Quiet, fontSize = if (small) 14.sp else 17.sp), maxLines = 1)
                    inner()
                }
                if (value.isNotEmpty() && !tv) {
                    Box(Modifier.size(36.dp).clip(RoundedCornerShape(18.dp)).clickable { onChange("") }, contentAlignment = Alignment.Center) {
                        Icon(Icons.Close, contentDescription = "Clear", tint = M.Quiet, modifier = Modifier.size(16.dp))
                    }
                }
            }
        },
    )
}

/**
 * Search across every library: movies and shows, episodes and people, as you type. It opens
 * ready to type; coming back from a result returns to it.
 */
@Composable
fun SearchScreen(onOpen: (String) -> Unit, onPerson: (String) -> Unit) {
    val api = LocalContext.current.graph.api
    val model = viewModel(key = "search") { SearchModel(api) }
    val adapt = LocalAdapt.current
    val field = remember { FocusRequester() }
    val restore = remember { FocusRequester() }
    val list = rememberLazyListState()
    val keyboard = LocalSoftwareKeyboardController.current
    val result = model.result
    val items = result?.items.orEmpty().filter { it.kind in watchable }
    val titles = items.filter { it.kind != "episode" }
    val episodes = items.filter { it.kind == "episode" }
    val people = result?.people.orEmpty()
    LaunchedEffect(Unit) {
        // First time: straight to typing. After Back: a remote returns to the result it opened.
        val back = model.lastFocused
        if (back == null) runCatching { field.requestFocus() }
        else if (adapt.tv) runCatching { restore.requestFocus() }.onFailure { runCatching { field.requestFocus() } }
    }
    // Scrolling the results puts the keyboard away.
    LaunchedEffect(list.isScrollInProgress) { if (list.isScrollInProgress) keyboard?.hide() }

    val side = if (adapt.compact) 16.dp else 24.dp
    val note = when {
        !model.searching -> "Type a title, an episode's name or a person."
        model.error.isNotEmpty() -> "Can't search: ${model.error}"
        result != null && !model.waiting && titles.isEmpty() && episodes.isEmpty() && people.isEmpty() -> "Nothing matches “${model.query.trim()}”."
        else -> ""
    }
    fun mark(key: String) = if (key == model.lastFocused) Modifier.focusRequester(restore) else Modifier
    fun open(key: String, go: () -> Unit) {
        model.lastFocused = key
        go()
    }

    Column(Modifier.fillMaxSize()) {
        Column(Modifier.padding(start = side, end = side, top = if (adapt.tv) 32.dp else 16.dp)) {
            Text("Search", style = Type.pageHeading)
            Spacer(Modifier.height(12.dp))
            SearchField(
                model.query, model::type, "Titles, episodes, people",
                Modifier.widthIn(max = 560.dp).fillMaxWidth().focusRequester(field),
            )
        }
        LazyColumn(
            Modifier.fillMaxSize(),
            state = list,
            contentPadding = PaddingValues(top = 18.dp, bottom = 40.dp),
            verticalArrangement = Arrangement.spacedBy(22.dp),
        ) {
            if (note.isNotEmpty()) item(key = "note") {
                Text(note, style = Type.body.copy(color = if (model.error.isNotEmpty()) M.Error else M.PaperSoft), modifier = Modifier.padding(horizontal = side))
            }
            if (titles.isNotEmpty()) item(key = "titles") {
                ResultRow("Movies and shows", side, titles) { card ->
                    val key = "t-${card.id}"
                    PosterCard(card, api.imageUrl(card.posterId), onClick = { open(key) { onOpen(card.id) } }, onFocus = { model.lastFocused = key }, width = if (adapt.tv) 104.dp else 110.dp, modifier = mark(key))
                }
            }
            if (episodes.isNotEmpty()) item(key = "episodes") {
                ResultRow("Episodes", side, episodes) { card ->
                    val key = "e-${card.id}"
                    WideCard(card, api.imageUrl(card.backdropId ?: card.posterId), onClick = { open(key) { onOpen(card.id) } }, onFocus = { model.lastFocused = key }, modifier = mark(key))
                }
            }
            if (people.isNotEmpty()) item(key = "people") {
                Column {
                    Text("People", style = Type.rowHeading, modifier = Modifier.padding(start = side, bottom = 10.dp))
                    LazyRow(contentPadding = PaddingValues(horizontal = side, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        items(people, key = { it.id }) { p ->
                            val key = "p-${p.id}"
                            PersonFace(
                                p.name, api.imageUrl(p.imageId), if (p.credits == 1) "1 title" else if (p.credits > 1) "${p.credits} titles" else "",
                                onClick = { open(key) { onPerson(p.id) } }, onFocus = { model.lastFocused = key }, modifier = mark(key),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ResultRow(title: String, side: androidx.compose.ui.unit.Dp, cards: List<Card>, card: @Composable (Card) -> Unit) {
    Column {
        Text(title, style = Type.rowHeading, modifier = Modifier.padding(start = side, bottom = 10.dp))
        LazyRow(contentPadding = PaddingValues(horizontal = side, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(14.dp)) {
            items(cards, key = { it.id }) { card(it) }
        }
    }
}
