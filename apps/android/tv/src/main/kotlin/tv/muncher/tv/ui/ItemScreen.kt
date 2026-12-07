package tv.muncher.tv.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.runtime.derivedStateOf
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusRestorer
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import coil3.compose.AsyncImage
import kotlinx.coroutines.launch
import tv.muncher.core.Details
import tv.muncher.core.Format
import tv.muncher.core.api.Card
import tv.muncher.core.api.Credit
import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.MissingEpisode
import tv.muncher.core.api.MissingEpisodes
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.Prefs
import tv.muncher.core.api.Stream
import tv.muncher.core.api.Version
import tv.muncher.core.playback.Tracks
import tv.muncher.tv.PlayRoute
import tv.muncher.tv.graph

// A title's page: its logo or name, tagline, facts, scores and quality; what will play (and a
// panel to choose the version, audio and subtitles first); Watched and Favourite; then the
// people behind it and the cast. A show's page lists its seasons and episodes in between.
// The same page as the Samsung app's (apps/tizen/src/screens/Item.tsx).

/** A movie's or episode's page, or a show's seasons and episodes. */
@Composable
fun ItemScreen(id: String, onOpen: (String) -> Unit, onPlay: (PlayRoute) -> Unit, onPerson: (String) -> Unit) {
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
            it.kind == "show" || it.kind == "season" -> ShowPage(it, api, onPlay, onPerson)
            else -> PlayablePage(it, api, onPlay, onPerson)
        }
    }
}

@Composable
private fun PlayablePage(item: ItemDetail, api: MuncherClient, onPlay: (PlayRoute) -> Unit, onPerson: (String) -> Unit) {
    var prefs by remember { mutableStateOf<Prefs?>(null) }
    LaunchedEffect(Unit) { prefs = runCatching { api.prefs() }.getOrNull() }
    var position by remember(item.id) { mutableLongStateOf(item.userData?.positionMs ?: 0) }
    var versionId by remember(item.id) { mutableStateOf<String?>(null) }
    var audioId by remember(item.id) { mutableStateOf<String?>(null) }
    var subtitleId by remember(item.id) { mutableStateOf<String?>(null) }
    var panel by remember { mutableStateOf(false) }
    val version = item.versions.firstOrNull { it.id == versionId } ?: item.versions.firstOrNull()
    val streams = version?.files?.firstOrNull()?.streams.orEmpty()
    val fallback = Tracks.defaults(streams, prefs)
    val audio = audioId ?: fallback.audioId
    val subtitle = subtitleId ?: fallback.subtitleId
    val hasChoices = item.versions.size > 1 || streams.any { it.kind == "audio" || it.kind == "subtitle" }
    fun play(at: Long) = onPlay(PlayRoute(item.id, at, version?.id, audio, subtitle))

    val first = remember { FocusRequester() }
    val tracksButton = remember { FocusRequester() }
    LaunchedEffect(item.id) { runCatching { first.requestFocus() } }

    TitleLayout(item, api, overlay = {
        if (panel) {
            ChoicePanel(
                versions = item.versions,
                version = version,
                streams = streams,
                audio = audio,
                subtitle = subtitle,
                onVersion = { versionId = it.id; audioId = null; subtitleId = null },
                onAudio = { audioId = it; versionId = version?.id },
                onSubtitle = { subtitleId = it; versionId = version?.id },
                onClose = { panel = false; runCatching { tracksButton.requestFocus() } },
            )
        }
    }) { toTop ->
        Header(item, api, version, Details.endsAt(item.copy(userData = (item.userData ?: tv.muncher.core.api.UserData()).copy(positionMs = position)), System.currentTimeMillis()))
        Actions(toTop) {
            if (position > 0) {
                MButton("Resume from ${Format.clock(position)}", { play(position) }, Modifier.focusRequester(first), icon = Icons.Play, large = true)
                MButton("Play from start", { play(0) }, large = true)
            } else {
                MButton("Play", { play(0) }, Modifier.focusRequester(first), icon = Icons.Play, large = true)
            }
            if (hasChoices) {
                RoundButton(Icons.Tracks, if (item.versions.size > 1) "Version, audio and subtitles" else "Audio and subtitles", Modifier.focusRequester(tracksButton)) { panel = true }
            }
            WatchedButton(item, api) { played -> if (played) position = 0 }
            FavouriteButton(item, api)
            if (item.kind == "movie") WatchlistButton(item, api)
            if (item.kind == "movie" || item.kind == "episode") ThumbButtons(item, api)
        }
        if (streams.isNotEmpty()) {
            val name = if (item.versions.size > 1 && version != null) Details.versionName(version, item.versions.indexOf(version)) + "  ·  " else ""
            Text(name + Details.choiceLine(streams, audio, subtitle), style = Type.caption.copy(fontSize = 12.sp))
        }
        More(item, api, onPerson)
    }
}

@Composable
private fun ShowPage(show: ItemDetail, api: MuncherClient, onPlay: (PlayRoute) -> Unit, onPerson: (String) -> Unit) {
    val seasons = show.children.filter { it.kind == "season" }
    var season by remember(show.id) { mutableStateOf(show.nextUp?.let { up -> seasons.firstOrNull { it.indexNumber == up.parentIndexNumber } } ?: seasons.firstOrNull()) }
    var episodes by remember(show.id) { mutableStateOf<List<Card>>(if (seasons.isEmpty()) show.children.filter { it.kind == "episode" } else emptyList()) }
    LaunchedEffect(season?.id) {
        season?.let { s -> runCatching { api.children(s.id) }.onSuccess { episodes = it } }
    }
    // The season's stories in one call, not one per episode.
    val summaries = LocalContext.current.graph.summaries
    LaunchedEffect(episodes) { summaries.load(episodes.map { it.id }) }
    val first = remember { FocusRequester() }
    LaunchedEffect(show.id) { runCatching { first.requestFocus() } }
    val next = show.nextUp
    // Aired episodes the library lacks, for people who switched that on (Account on the web).
    var missing by remember(show.id) { mutableStateOf<MissingEpisodes?>(null) }
    LaunchedEffect(show.id) {
        val prefs = runCatching { api.prefs() }.getOrNull()
        if (prefs?.showMissingEpisodes == true) missing = runCatching { api.missingEpisodes(show.id) }.getOrNull()
    }

    TitleLayout(show, api) { toTop ->
        Header(show, api, null, null)
        Actions(toTop) {
            if (next != null) {
                MButton("${if (next.positionMs > 0) "Resume" else "Play"} ${Format.episodeCode(next) ?: ""}", { onPlay(PlayRoute(next.id, next.positionMs)) }, Modifier.focusRequester(first), icon = Icons.Play, large = true)
            }
            WatchedButton(show, api)
            FavouriteButton(show, api, if (next == null) Modifier.focusRequester(first) else Modifier)
            if (show.kind == "show") {
                WatchlistButton(show, api)
                ThumbButtons(show, api)
            }
        }
        if (next != null) {
            val left = Format.timeLeft(next) ?: next.runtimeMs?.let { Format.duration(it) }
            Text("Next: ${next.title}${left?.let { "  ·  $it" } ?: ""}", style = Type.caption.copy(fontSize = 12.sp))
        }
        Spacer(Modifier.height(18.dp))
        if (seasons.size > 1) {
            // Coming into the tabs lands on the season shown.
            val currentTab = remember { FocusRequester() }
            LazyRow(Modifier.focusRestorer(currentTab), contentPadding = PaddingValues(vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                items(seasons, key = { it.id }) { s ->
                    SeasonTab(s, s.id == season?.id, if (s.id == season?.id) Modifier.focusRequester(currentTab) else Modifier) { season = s }
                }
            }
        } else if (seasons.size == 1) {
            Text(seasons[0].title.ifEmpty { "Season 1" }, style = Type.rowHeading)
        }
        Column(Modifier.widthIn(max = 740.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            episodes.forEach { ep -> EpisodeRow(ep, api) { onPlay(PlayRoute(ep.id, ep.positionMs)) } }
            val m = missing
            if (m != null && m.enabled) {
                if (m.unavailable) {
                    Text("Missing episodes could not be checked", style = Type.caption.copy(color = M.Quiet), modifier = Modifier.padding(top = 6.dp))
                } else {
                    // The season shown (a season's own page gets only its own).
                    val number = if (show.kind == "season") null else season?.indexNumber ?: 1
                    m.seasons.filter { number == null || it.season == number }.flatMap { it.episodes }.forEach { MissingRow(it) }
                }
            }
        }
        More(show, api, onPerson)
    }
}

/**
 * The page's frame: the backdrop stays put while the text scrolls up; going below the first
 * screen darkens the picture so the lists read well. [content] gets a function that scrolls
 * back to the top, for the buttons to call when they take focus.
 */
@Composable
private fun TitleLayout(
    item: ItemDetail,
    api: MuncherClient,
    overlay: @Composable () -> Unit = {},
    content: @Composable ColumnScope.(toTop: (Boolean) -> Unit) -> Unit,
) {
    val scroll = rememberScrollState()
    val scope = rememberCoroutineScope()
    val adapt = LocalAdapt.current
    var lower by remember { mutableStateOf(false) }
    // On a TV the picture darkens when focus goes below the buttons; on a touch screen, once
    // the page is scrolled.
    val scrolled by remember { derivedStateOf { scroll.value > 120 } }
    val dim by animateFloatAsState(if (if (adapt.tv) lower else scrolled) 0.86f else 0f, tween(300), label = "dim")
    Box(Modifier.fillMaxSize()) {
        val backdrop = api.imageUrl(item.backdropId ?: item.stillId)
        if (adapt.compact) {
            // A phone held upright: the picture across the top, the page below it.
            Box(Modifier.fillMaxWidth().aspectRatio(16f / 10f)) {
                Artwork(backdrop, Modifier.fillMaxSize(), corner = 0.dp)
                Box(Modifier.fillMaxSize().background(Brush.verticalGradient(0.35f to Color.Transparent, 1f to M.Ground)))
            }
        } else {
            Artwork(backdrop, Modifier.fillMaxSize(), corner = 0.dp)
            Box(Modifier.fillMaxSize().background(heroScrim))
            Box(Modifier.fillMaxSize().background(bottomScrim))
        }
        Box(Modifier.fillMaxSize().background(M.Ground.copy(alpha = dim)))
        val pad = when {
            adapt.tv -> PaddingValues(start = 68.dp, top = 44.dp, end = 48.dp, bottom = 48.dp)
            adapt.compact -> PaddingValues(start = 18.dp, top = 170.dp, end = 18.dp, bottom = 32.dp)
            else -> PaddingValues(start = 36.dp, top = 32.dp, end = 36.dp, bottom = 32.dp)
        }
        Column(
            Modifier.fillMaxSize().verticalScroll(scroll).padding(pad),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            content { atTop ->
                lower = !atTop
                // Back at the buttons: show the top of the page again.
                if (atTop && adapt.tv) scope.launch { scroll.animateScrollTo(0) }
            }
        }
        overlay()
    }
}

/** The row of buttons; focus in it brings the page back to the top. */
@Composable
private fun Actions(toTop: (Boolean) -> Unit, content: @Composable () -> Unit) {
    Spacer(Modifier.height(4.dp))
    var had by remember { mutableStateOf(false) }
    FlowRow(
        // Only real changes: focus coming in, or leaving after it was here.
        Modifier.onFocusChanged { if (it.hasFocus || had) toTop(it.hasFocus); had = it.hasFocus },
        // Narrow screens wrap the buttons onto a second line.
        horizontalArrangement = Arrangement.spacedBy(9.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) { content() }
}

/** Logo (or name), tagline, facts, scores, picture and sound, and the story. */
@Composable
private fun Header(item: ItemDetail, api: MuncherClient, version: Version?, ends: String?) {
    var logoFailed by remember(item.id) { mutableStateOf(false) }
    val logo = api.imageUrl(item.logoId).takeIf { !logoFailed && item.kind != "episode" }
    if (logo != null) {
        AsyncImage(
            model = logo,
            contentDescription = item.title,
            contentScale = ContentScale.Fit,
            alignment = Alignment.CenterStart,
            onError = { logoFailed = true },
            modifier = Modifier.padding(bottom = 6.dp).widthIn(max = 360.dp).heightIn(max = 110.dp),
        )
    } else {
        Text(item.title, style = Type.title.copy(fontSize = 52.sp), maxLines = 3, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 600.dp))
        if (item.originalTitle.isNotEmpty() && item.originalTitle != item.title) Text(item.originalTitle, style = Type.caption.copy(fontSize = 13.sp))
    }
    if (item.tagline.isNotEmpty()) Text(item.tagline, style = Type.body.copy(fontSize = 16.sp, fontStyle = FontStyle.Italic, color = M.Paper), modifier = Modifier.widthIn(max = 540.dp))
    FlowRow(horizontalArrangement = Arrangement.spacedBy(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Details.meta(item).forEach { Text(it, style = Type.meta) }
        if (ends != null) Text(ends, style = Type.meta.copy(color = M.Accent))
    }
    val scores = Details.scores(item)
    val badges = Details.badges(version)
    if (scores.isNotEmpty() || badges.isNotEmpty()) {
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            scores.forEach { s ->
                Row(Modifier.padding(end = 9.dp), horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                    Text(s.source, style = Type.caption.copy(fontWeight = FontWeight.SemiBold))
                    Text(s.value, style = Type.caption.copy(color = M.Paper, fontWeight = FontWeight.Bold))
                }
            }
            badges.forEach { Badge(it) }
        }
    }
    if (item.overview.isNotEmpty()) {
        Text(item.overview, style = Type.body.copy(fontSize = 14.sp, lineHeight = 20.sp), maxLines = 4, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 520.dp))
    }
}

/** A round icon button whose name shows under it while it has focus. */
@Composable
private fun RoundButton(icon: androidx.compose.ui.graphics.vector.ImageVector, hint: String, modifier: Modifier = Modifier, on: Boolean = false, onClick: () -> Unit) {
    Focusable(onClick, modifier) { focused ->
        val scale by animateFloatAsState(if (focused) 1.08f else 1f, tween(150), label = "scale")
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Box(
                Modifier.graphicsLayer { scaleX = scale; scaleY = scale }.size(42.dp).clip(CircleShape).background(if (focused) M.Accent else M.Wash),
                contentAlignment = Alignment.Center,
            ) {
                Icon(icon, contentDescription = hint, tint = if (focused) M.Ink else if (on) M.Accent else M.Paper, modifier = Modifier.size(18.dp))
            }
            Box(Modifier.width(42.dp).height(22.dp), contentAlignment = Alignment.BottomCenter) {
                Text(
                    hint,
                    style = Type.caption.copy(color = M.Paper, fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center),
                    softWrap = false,
                    modifier = Modifier.wrapContentWidth(unbounded = true).alpha(if (focused) 1f else 0f),
                )
            }
        }
    }
}

/** Watched or not: shows and seasons mark every episode. */
@Composable
private fun WatchedButton(item: ItemDetail, api: MuncherClient, onChange: (Boolean) -> Unit = {}) {
    var played by remember(item.id) { mutableStateOf(item.userData?.played == true) }
    val scope = rememberCoroutineScope()
    RoundButton(Icons.Check, if (played) "Watched" else "Mark as watched", on = played) {
        val to = !played
        played = to
        scope.launch { runCatching { api.setPlayed(item.id, to) }.onSuccess { onChange(to) }.onFailure { played = !to } }
    }
}

@Composable
private fun FavouriteButton(item: ItemDetail, api: MuncherClient, modifier: Modifier = Modifier) {
    var fav by remember(item.id) { mutableStateOf(item.userData?.favorite == true) }
    val scope = rememberCoroutineScope()
    RoundButton(if (fav) Icons.HeartFilled else Icons.Heart, if (fav) "In favourites" else "Add to favourites", modifier, on = fav) {
        val to = !fav
        fav = to
        scope.launch { runCatching { api.setFavorite(item.id, to) }.onSuccess { fav = it }.onFailure { fav = !to } }
    }
}

/** On the watchlist or not (movies and shows). */
@Composable
private fun WatchlistButton(item: ItemDetail, api: MuncherClient) {
    var on by remember(item.id) { mutableStateOf(item.userData?.watchlist == true) }
    val scope = rememberCoroutineScope()
    RoundButton(if (on) Icons.BookmarkFilled else Icons.Bookmark, if (on) "On your watchlist" else "Add to watchlist", on = on) {
        val to = !on
        on = to
        scope.launch { runCatching { api.setWatchlist(item.id, to) }.onSuccess { on = it }.onFailure { on = !to } }
    }
}

/** Thumbs up and down; the one that is on is filled, and pressing it again takes it back. */
@Composable
private fun ThumbButtons(item: ItemDetail, api: MuncherClient) {
    var rating by remember(item.id) { mutableStateOf(item.userData?.rating ?: 0) }
    val scope = rememberCoroutineScope()
    fun rate(to: Int) {
        val before = rating
        rating = to
        scope.launch { runCatching { api.setRating(item.id, to) }.onSuccess { rating = it }.onFailure { rating = before } }
    }
    RoundButton(if (rating == 1) Icons.ThumbUpFilled else Icons.ThumbUp, "I like this", on = rating == 1) { rate(if (rating == 1) 0 else 1) }
    RoundButton(if (rating == -1) Icons.ThumbDownFilled else Icons.ThumbDown, "I don't like this", on = rating == -1) { rate(if (rating == -1) 0 else -1) }
}

/**
 * An aired episode the library lacks: greyed, and nothing to play. It still takes focus, so
 * the remote can scroll the list down to it.
 */
@Composable
private fun MissingRow(ep: MissingEpisode) {
    Focusable(onClick = {}) { focused ->
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp))
                .background(if (focused) M.Surface else Color.Transparent)
                .padding(horizontal = 9.dp, vertical = 10.dp)
                .alpha(if (focused) 0.8f else 0.55f),
            horizontalArrangement = Arrangement.spacedBy(17.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            val name = ep.title?.takeIf { it.isNotEmpty() }?.let { "E${ep.number} · $it" } ?: "Episode ${ep.number}"
            Text(name, style = Type.cardTitle.copy(fontSize = 15.sp, color = M.PaperSoft), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            ep.airDate?.let { airDate(it) }?.let { Text(it, style = Type.caption) }
            Text("Not in the library", style = Type.caption)
        }
    }
}

/** "31 Jan 2025" in the device's language, or the date as sent when it can't be read. */
private fun airDate(iso: String): String = runCatching {
    java.time.LocalDate.parse(iso.take(10)).format(java.time.format.DateTimeFormatter.ofLocalizedDate(java.time.format.FormatStyle.MEDIUM))
}.getOrDefault(iso)

/** Version, audio and subtitles, chosen before playing. Back closes it. */
@Composable
private fun ChoicePanel(
    versions: List<Version>,
    version: Version?,
    streams: List<Stream>,
    audio: String,
    subtitle: String,
    onVersion: (Version) -> Unit,
    onAudio: (String) -> Unit,
    onSubtitle: (String) -> Unit,
    onClose: () -> Unit,
) {
    BackHandler(onBack = onClose)
    val audios = streams.filter { it.kind == "audio" }
    val subs = streams.filter { it.kind == "subtitle" }
    val first = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { first.requestFocus() } }
    fun audioChosen(a: Stream) = a.id == audio || (audio.isEmpty() && (a.default || audios.none { it.default } && a == audios.first()))
    // Tapping beside the panel closes it, like Back.
    Box(Modifier.fillMaxSize().background(Color.Black.copy(alpha = 0.6f)).pointerInput(Unit) { detectTapGestures { onClose() } })
    if (LocalAdapt.current.compact) {
        // A phone held upright: the three lists one under the other.
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
            LazyColumn(
                Modifier.fillMaxWidth().heightIn(max = (LocalAdapt.current.heightDp * 0.8f).dp).clip(RoundedCornerShape(topStart = 18.dp, topEnd = 18.dp))
                    .background(M.Surface).pointerInput(Unit) { detectTapGestures { } }.padding(horizontal = 18.dp),
                contentPadding = PaddingValues(vertical = 20.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                if (versions.size > 1) {
                    item { PanelHeading("Version") }
                    itemsIndexed(versions, key = { _, v -> v.id }) { i, v -> ChoiceRow(Details.versionName(v, i), v == version) { onVersion(v) } }
                }
                item { PanelHeading("Audio") }
                items(audios, key = { it.id }) { a -> ChoiceRow(Tracks.label(a), audioChosen(a)) { onAudio(a.id) } }
                item { PanelHeading("Subtitles") }
                item { ChoiceRow("Off", subtitle.isEmpty()) { onSubtitle("") } }
                items(subs, key = { "s" + it.id }) { s -> ChoiceRow(Tracks.label(s), s.id == subtitle) { onSubtitle(s.id) } }
                item { Spacer(Modifier.height(8.dp)); MButton("Done", onClose, large = true) }
            }
        }
        return
    }
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.CenterEnd) {
        Row(
            Modifier.fillMaxHeight().width(if (versions.size > 1) 620.dp else 430.dp).background(M.Surface.copy(alpha = 0.97f))
                .pointerInput(Unit) { detectTapGestures { } }.padding(horizontal = 28.dp, vertical = 36.dp),
            horizontalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            if (versions.size > 1) {
                LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    item { PanelHeading("Version") }
                    itemsIndexed(versions, key = { _, v -> v.id }) { i, v -> ChoiceRow(Details.versionName(v, i), v == version) { onVersion(v) } }
                }
            }
            LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                item { PanelHeading("Audio") }
                items(audios, key = { it.id }) { a ->
                    val chosen = audioChosen(a)
                    ChoiceRow(Tracks.label(a), chosen, if (chosen) Modifier.focusRequester(first) else Modifier) { onAudio(a.id) }
                }
            }
            LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                item { PanelHeading("Subtitles") }
                item { ChoiceRow("Off", subtitle.isEmpty(), if (audios.isEmpty()) Modifier.focusRequester(first) else Modifier) { onSubtitle("") } }
                items(subs, key = { it.id }) { s -> ChoiceRow(Tracks.label(s), s.id == subtitle) { onSubtitle(s.id) } }
                item {
                    if (LocalAdapt.current.tv) Text("Back closes this.", style = Type.caption, modifier = Modifier.padding(top = 14.dp))
                    else MButton("Done", onClose, Modifier.padding(top = 14.dp))
                }
            }
        }
    }
}

@Composable
private fun PanelHeading(text: String) = Text(text, style = Type.rowHeading.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 8.dp))

@Composable
private fun ChoiceRow(label: String, chosen: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Focusable(onClick, modifier) { focused ->
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp))
                .background(if (focused) M.Accent else if (chosen) M.Accent.copy(alpha = 0.14f) else Color.Transparent)
                .padding(horizontal = 12.dp, vertical = 9.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            val color = if (focused) M.Ink else if (chosen) M.Accent else M.PaperSoft
            Text(label, style = Type.cardTitle.copy(color = color, fontSize = 14.sp), modifier = Modifier.weight(1f, fill = false))
            if (chosen) Icon(Icons.Check, null, tint = color, modifier = Modifier.size(14.dp))
        }
    }
}

@Composable
private fun SeasonTab(s: Card, current: Boolean, modifier: Modifier = Modifier, onSelect: () -> Unit) {
    Focusable(onClick = onSelect, modifier = modifier, onFocus = onSelect) { focused ->
        val scale by animateFloatAsState(if (focused) 1.05f else 1f, tween(150), label = "scale")
        Row(
            Modifier.graphicsLayer { scaleX = scale; scaleY = scale }.clip(RoundedCornerShape(16.dp))
                .background(if (focused) M.Accent else if (current) M.Accent.copy(alpha = 0.14f) else M.Wash)
                .height(32.dp).padding(horizontal = 15.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val color = if (focused) M.Ink else if (current) M.Accent else M.PaperSoft
            Text(s.title.ifEmpty { "Season ${s.indexNumber}" }, style = Type.cardTitle.copy(color = color, fontSize = 13.sp))
            if (s.played) Icon(Icons.Check, "Watched", tint = if (focused) M.Ink else M.Ok, modifier = Modifier.size(12.dp))
        }
    }
}

/** An episode in a show's list, with its story (lists don't carry it; the page loads them together). */
@Composable
private fun EpisodeRow(ep: Card, api: MuncherClient, onPlay: () -> Unit) {
    val overview = rememberSummary(ep.id)?.overview.orEmpty()
    Focusable(onClick = onPlay) { focused ->
        Row(
            Modifier.fillMaxWidth().muncherFocus(focused, corner = 12.dp, scale = 1.015f, bite = false)
                .clip(RoundedCornerShape(12.dp))
                .background(if (focused) M.Surface else Color.Transparent)
                .padding(9.dp),
            horizontalArrangement = Arrangement.spacedBy(17.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.width(160.dp).height(90.dp)) {
                Artwork(api.imageUrl(ep.backdropId ?: ep.posterId), Modifier.fillMaxSize(), corner = 7.dp, blurred = ep.spoiler)
                ProgressBar(Format.progress(ep), Modifier.align(Alignment.BottomStart))
            }
            Column(Modifier.weight(1f)) {
                val runtime = ep.runtimeMs?.let { "  ·  ${Format.duration(it)}" } ?: ""
                Text("Episode ${ep.indexNumber ?: ""}$runtime${Format.timeLeft(ep)?.let { "  ·  $it" } ?: ""}", style = Type.caption)
                Text(ep.title, style = Type.cardTitle.copy(fontSize = 15.sp, fontWeight = FontWeight.Bold, color = if (focused) M.Paper else M.PaperSoft), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(vertical = 3.dp))
                if (overview.isNotEmpty()) Text(overview, style = Type.caption.copy(lineHeight = 16.sp, color = if (focused) M.PaperSoft else M.Quiet), maxLines = 3, overflow = TextOverflow.Ellipsis)
            }
            if (ep.played) Icon(Icons.Check, "Watched", tint = M.Ok, modifier = Modifier.size(16.dp))
        }
    }
}

/** Directed by, written by, studio; then the cast with their photos. */
@Composable
private fun More(item: ItemDetail, api: MuncherClient, onPerson: (String) -> Unit) {
    val credits = Details.credits(item)
    val cast = item.cast.take(20)
    if (credits.isEmpty() && cast.isEmpty()) return
    Spacer(Modifier.height(22.dp))
    if (credits.isNotEmpty()) {
        FlowRow(horizontalArrangement = Arrangement.spacedBy(32.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            credits.forEach { c ->
                Column {
                    Text(c.label, style = Type.caption)
                    Text(c.names, style = Type.cardTitle.copy(fontSize = 14.sp, color = M.Paper), modifier = Modifier.padding(top = 3.dp))
                }
            }
        }
        Spacer(Modifier.height(12.dp))
    }
    if (cast.isNotEmpty()) {
        Text("Cast", style = Type.rowHeading)
        // Coming into the row starts at its first person (then where you left it).
        val firstPerson = remember { FocusRequester() }
        LazyRow(Modifier.focusRestorer(firstPerson), contentPadding = PaddingValues(vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            itemsIndexed(cast, key = { i, c -> "$i-${c.name}" }) { i, c -> Person(c, api, onPerson, if (i == 0) Modifier.focusRequester(firstPerson) else Modifier) }
        }
    }
}

@Composable
private fun Person(c: Credit, api: MuncherClient, onPerson: (String) -> Unit, modifier: Modifier = Modifier) =
    PersonFace(c.name, api.imageUrl(c.imageId), c.character, onClick = { if (c.personId.isNotEmpty()) onPerson(c.personId) }, modifier = modifier)
