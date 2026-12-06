package tv.muncher.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.tv.material3.Text
import coil3.compose.AsyncImage
import kotlinx.coroutines.launch
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.Person
import tv.muncher.tv.graph
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

class PersonModel(api: MuncherClient, id: String) : ViewModel() {
    var person by mutableStateOf<Person?>(null)
        private set
    var error by mutableStateOf("")
        private set
    /** The title that had focus last, to return to after Back. */
    var lastFocused by mutableIntStateOf(0)

    init {
        viewModelScope.launch {
            runCatching { api.person(id) }
                .onSuccess { person = it }
                .onFailure { error = it.message ?: "The server did not answer." }
        }
    }
}

/** A person: their photo, birthday and story, then the titles here they are in. */
@Composable
fun PersonScreen(id: String, onOpen: (String) -> Unit) {
    val api = LocalContext.current.graph.api
    val model = viewModel(key = "person-$id") { PersonModel(api, id) }
    val adapt = LocalAdapt.current
    val person = model.person
    val cards = person?.items.orEmpty().filter { it.kind in watchable }
    val restore = remember { FocusRequester() }
    LaunchedEffect(cards.isNotEmpty()) { if (adapt.tv && cards.isNotEmpty()) runCatching { restore.requestFocus() } }
    val pad = when {
        adapt.tv -> PaddingValues(start = 48.dp, top = 32.dp, end = 48.dp, bottom = 40.dp)
        adapt.compact -> PaddingValues(start = 16.dp, top = 16.dp, end = 16.dp, bottom = 24.dp)
        else -> PaddingValues(start = 24.dp, top = 20.dp, end = 24.dp, bottom = 24.dp)
    }

    LazyVerticalGrid(
        columns = if (adapt.tv) GridCells.Fixed(7) else GridCells.Adaptive(if (adapt.compact) 100.dp else 120.dp),
        modifier = Modifier.fillMaxSize(),
        contentPadding = pad,
        horizontalArrangement = Arrangement.spacedBy(if (adapt.compact) 10.dp else 16.dp),
        verticalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        item(span = { GridItemSpan(maxLineSpan) }) {
            when {
                model.error.isNotEmpty() -> Text("Can't load this person: ${model.error}", style = Type.body.copy(color = M.Error))
                person != null -> Header(person, api, cards.isEmpty())
            }
        }
        itemsIndexed(cards, key = { _, c -> c.id }) { index, card ->
            PosterCard(
                card, api.imageUrl(card.posterId),
                onClick = { model.lastFocused = index; onOpen(card.id) },
                onFocus = { model.lastFocused = index },
                width = if (adapt.tv) 104.dp else null,
                modifier = if (index == model.lastFocused) Modifier.focusRequester(restore) else Modifier,
            )
        }
    }
}

@Composable
private fun Header(person: Person, api: MuncherClient, empty: Boolean) {
    val compact = LocalAdapt.current.compact
    val touch = LocalAdapt.current.touch
    var open by remember { mutableStateOf(false) }
    Column {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(if (compact) 84.dp else 104.dp).clip(CircleShape).background(M.Raised), contentAlignment = Alignment.Center) {
                val url = api.imageUrl(person.imageId)
                if (url != null) {
                    AsyncImage(model = url, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
                } else {
                    Text(initials(person.name), style = Type.pageHeading.copy(color = M.Quiet))
                }
            }
            Column(Modifier.padding(start = 20.dp)) {
                Text(person.name, style = Type.pageHeading)
                bornOn(person.birthday)?.let { Text(it, style = Type.meta.copy(color = M.Quiet), modifier = Modifier.padding(top = 4.dp)) }
            }
        }
        person.biography?.takeIf { it.isNotBlank() }?.let { bio ->
            // A long story shows four lines; on a touch screen a tap shows all of it.
            Text(
                bio,
                style = Type.body.copy(fontSize = 14.sp),
                maxLines = if (open) Int.MAX_VALUE else 4,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(top = 14.dp).widthIn(max = 720.dp).then(
                    if (touch) Modifier.clickable(interactionSource = remember { MutableInteractionSource() }, indication = null) { open = !open } else Modifier,
                ),
            )
        }
        if (empty) Text("No titles here yet.", style = Type.body, modifier = Modifier.padding(top = 18.dp))
    }
}

/** "Born 3 May 1970" in the phone's language, from a date (any time part is ignored). */
private fun bornOn(birthday: String?): String? = runCatching {
    "Born " + LocalDate.parse(birthday!!.take(10)).format(DateTimeFormatter.ofLocalizedDate(FormatStyle.LONG))
}.getOrNull()
