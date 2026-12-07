package tv.muncher.tv.ui

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.blur
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.zIndex
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import coil3.compose.AsyncImage
import tv.muncher.core.Format
import tv.muncher.core.api.Card
import tv.muncher.tv.graph

/**
 * Muncher's focus style: the focused thing lifts, gets an accent ring and a bite out of its top
 * right corner, like the logo. [bite] is off for things that are not artwork (buttons, rows).
 */
@Composable
fun Modifier.muncherFocus(focused: Boolean, corner: Dp = 8.dp, scale: Float = 1.07f, bite: Boolean = true): Modifier {
    val s = animatedScale(focused, scale)
    return this
        .zIndex(if (focused) 1f else 0f)
        .graphicsLayer { scaleX = s; scaleY = s }
        .drawWithContent {
            drawContent()
            if (!focused) return@drawWithContent
            val ring = 2.5.dp.toPx()
            val r = corner.toPx() + ring / 2
            drawRoundRect(
                color = M.Accent,
                topLeft = Offset(-ring / 2, -ring / 2),
                size = Size(size.width + ring, size.height + ring),
                cornerRadius = CornerRadius(r, r),
                style = Stroke(ring),
            )
            if (bite) {
                drawCircle(M.Ground, radius = 12.5.dp.toPx(), center = Offset(size.width + 1.5.dp.toPx(), -1.5.dp.toPx()))
                drawCircle(M.Ground, radius = 3.75.dp.toPx(), center = Offset(size.width - 18.75.dp.toPx(), 4.75.dp.toPx()))
            }
        }
}

/**
 * A focusable, clickable box that reports focus to its content. The focus look shows only while
 * a remote or keyboard is in use: on a touch screen focus is invisible (taps press, not focus).
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun Focusable(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onFocus: () -> Unit = {},
    /** Holding OK (or a long touch); null for none. */
    onLongClick: (() -> Unit)? = null,
    content: @Composable (focused: Boolean) -> Unit,
) {
    val interaction = remember { MutableInteractionSource() }
    val focused by interaction.collectIsFocusedAsState()
    val keys = LocalInputModeManager.current.inputMode == InputMode.Keyboard
    LaunchedEffect(focused) { if (focused) onFocus() }
    val click = if (onLongClick != null) {
        Modifier.combinedClickable(interactionSource = interaction, indication = null, onLongClick = onLongClick, onClick = onClick)
    } else {
        Modifier.clickable(interactionSource = interaction, indication = null, onClick = onClick)
    }
    Box(modifier.then(click)) {
        content(focused && keys)
    }
}

@Composable
private fun animatedScale(focused: Boolean, to: Float) =
    animateFloatAsState(if (focused) to else 1f, tween(150), label = "scale").value

/**
 * A title's header details from the batch cache: null until they arrive. Screens load all their
 * titles at once with [tv.muncher.core.api.SummaryCache.load]; this asks for one only if missed.
 */
@Composable
fun rememberSummary(id: String?): tv.muncher.core.api.ItemDetail? {
    val cache = androidx.compose.ui.platform.LocalContext.current.graph.summaries
    cache.changes.collectAsState().value // redraw when details arrive
    LaunchedEffect(id) { if (id != null && cache[id] == null) cache.load(listOf(id)) }
    return cache[id]
}

/** Buttons: the accent colour when focused, a light wash when not. */
@Composable
fun MButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    icon: ImageVector? = null,
    large: Boolean = false,
    /** The current choice among several, such as the sort in use: accent text on the wash. */
    selected: Boolean = false,
) {
    Focusable(onClick, modifier) { focused ->
        val scale = animatedScale(focused, 1.05f)
        Row(
            Modifier
                .graphicsLayer { scaleX = scale; scaleY = scale }
                .clip(RoundedCornerShape(10.dp))
                .background(if (focused) M.Accent else if (selected) M.Accent.copy(alpha = 0.14f) else M.Wash)
                .height(if (large) 42.dp else 36.dp)
                .padding(horizontal = if (large) 20.dp else 16.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val color = if (focused) M.Ink else if (selected) M.Accent else M.Paper
            if (icon != null) Icon(icon, contentDescription = null, tint = color, modifier = Modifier.size(if (large) 16.dp else 14.dp))
            Text(text, style = Type.button.copy(color = color, fontSize = if (large) 15.sp else 13.sp))
        }
    }
}

/**
 * Artwork with a placeholder colour while it loads or when there is none. [blurred] hides what
 * it shows (spoilers): the picture is loaded tiny and stretched, and blurred too where Android
 * can (12 and later), so nothing can be made out.
 */
@Composable
fun Artwork(url: String?, modifier: Modifier = Modifier, corner: Dp = 8.dp, title: String? = null, blurred: Boolean = false) {
    Box(modifier.clip(RoundedCornerShape(corner)).background(M.Raised)) {
        if (blurred && url != null) {
            val context = androidx.compose.ui.platform.LocalContext.current
            val request = remember(url) {
                coil3.request.ImageRequest.Builder(context).data(url).size(24, 14).build()
            }
            AsyncImage(
                model = request,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                filterQuality = androidx.compose.ui.graphics.FilterQuality.High,
                modifier = Modifier.fillMaxSize().graphicsLayer { scaleX = 1.15f; scaleY = 1.15f }.blur(18.dp),
            )
            return@Box
        }
        if (url == null && !title.isNullOrEmpty()) {
            // No artwork: the title itself, so the card still says what it is.
            Text(
                title,
                style = Type.cardTitle.copy(color = M.Quiet, fontSize = 15.sp, fontWeight = androidx.compose.ui.text.font.FontWeight.Bold),
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.align(Alignment.BottomStart).padding(10.dp),
            )
        }
        if (url != null) {
            AsyncImage(model = url, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
        }
    }
}

/** A thin accent bar along the bottom of a card that was started. */
@Composable
fun ProgressBar(fraction: Float, modifier: Modifier = Modifier) {
    if (fraction <= 0f) return
    Box(modifier.fillMaxWidth().height(4.dp).background(Color(0x33EEF0F3))) {
        Box(Modifier.fillMaxWidth(fraction).height(4.dp).background(M.Accent))
    }
}

/** A 2:3 poster with its title under it, and a [note] under that (such as "Waiting for the library"). */
@Composable
fun PosterCard(
    card: Card,
    imageUrl: String?,
    onClick: () -> Unit,
    onFocus: () -> Unit = {},
    width: Dp? = 110.dp,
    modifier: Modifier = Modifier,
    note: String? = null,
) {
    // No width: as wide as its place, such as a cell of a touch screen's grid.
    Focusable(onClick, if (width != null) modifier.width(width) else modifier.fillMaxWidth(), onFocus) { focused ->
        Column {
            Box(Modifier.muncherFocus(focused, corner = 7.dp)) {
                Artwork(imageUrl, Modifier.fillMaxWidth().aspectRatio(2f / 3f), corner = 7.dp, title = card.title, blurred = card.spoiler)
                ProgressBar(Format.progress(card), Modifier.align(Alignment.BottomStart))
            }
            Spacer(Modifier.height(8.dp))
            Text(card.title, style = Type.cardTitle.copy(color = if (focused) M.Paper else M.PaperSoft), maxLines = 1, overflow = TextOverflow.Ellipsis)
            Format.cardLine(card).takeIf { it.isNotEmpty() }?.let { Text(it, style = Type.caption, maxLines = 1) }
            if (note != null) Text(note, style = Type.caption.copy(color = M.Accent), maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** The small "Next up" label on a Continue watching card (the web's `.next-up`). */
@Composable
fun NextUpLabel(modifier: Modifier = Modifier) {
    Text(
        "Next up",
        style = Type.caption.copy(color = M.Ink, fontWeight = FontWeight.Bold, fontSize = 11.sp),
        modifier = modifier.padding(7.dp).clip(RoundedCornerShape(4.dp)).background(M.Accent).padding(horizontal = 6.dp, vertical = 2.dp),
    )
}

/**
 * A 16:9 card for Continue watching, with how far through and what is left. [onLongClick]
 * (holding OK) offers more, such as hiding it.
 */
@Composable
fun WideCard(card: Card, imageUrl: String?, onClick: () -> Unit, onFocus: () -> Unit = {}, modifier: Modifier = Modifier, onLongClick: (() -> Unit)? = null) {
    Focusable(onClick, modifier.width(216.dp), onFocus, onLongClick) { focused ->
        Column {
            Box(Modifier.muncherFocus(focused, corner = 8.dp)) {
                Artwork(imageUrl, Modifier.fillMaxWidth().aspectRatio(16f / 9f), title = card.showTitle ?: card.title, blurred = card.spoiler)
                if (card.nextUp) NextUpLabel(Modifier.align(Alignment.TopStart))
                ProgressBar(Format.progress(card), Modifier.align(Alignment.BottomStart).clip(RoundedCornerShape(bottomStart = 8.dp, bottomEnd = 8.dp)))
            }
            Spacer(Modifier.height(8.dp))
            Text(card.showTitle ?: card.title, style = Type.cardTitle.copy(color = if (focused) M.Paper else M.PaperSoft), maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(Format.cardLine(card), style = Type.caption, maxLines = 1)
        }
    }
}

/** A person's round photo (or initials) with their name and a line under it, such as their part. */
@Composable
fun PersonFace(name: String, imageUrl: String?, line: String, onClick: () -> Unit, modifier: Modifier = Modifier, onFocus: () -> Unit = {}) {
    Focusable(onClick = onClick, modifier = modifier.width(92.dp), onFocus = onFocus) { focused ->
        Column(
            Modifier.muncherFocus(focused, corner = 11.dp, scale = 1.05f, bite = false).clip(RoundedCornerShape(11.dp))
                .background(if (focused) M.Surface else Color.Transparent).padding(vertical = 7.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Box(Modifier.size(70.dp).clip(CircleShape).background(M.Raised), contentAlignment = Alignment.Center) {
                if (imageUrl != null) {
                    AsyncImage(model = imageUrl, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
                } else {
                    Text(initials(name), style = Type.rowHeading.copy(fontSize = 22.sp, color = M.Quiet))
                }
            }
            Spacer(Modifier.height(7.dp))
            Text(name, style = Type.caption.copy(fontSize = 11.sp, fontWeight = FontWeight.SemiBold, color = if (focused) M.Paper else M.PaperSoft), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(horizontal = 4.dp))
            if (line.isNotEmpty()) Text(line, style = Type.caption.copy(fontSize = 10.sp), maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(horizontal = 4.dp))
        }
    }
}

fun initials(name: String) = name.split(' ').filter { it.isNotEmpty() }.take(2).joinToString("") { it.take(1) }

/** A dark wash over artwork so text on it stays readable. */
val heroScrim = Brush.horizontalGradient(0f to M.Ground, 0.3f to M.Ground.copy(alpha = 0.92f), 0.6f to M.Ground.copy(alpha = 0.35f), 0.85f to Color.Transparent)
val bottomScrim = Brush.verticalGradient(0.45f to Color.Transparent, 0.95f to M.Ground)

/** An outlined badge such as 4K or Dolby Vision. */
@Composable
fun Badge(text: String, positive: Boolean = false) {
    Box(
        Modifier
            .clip(RoundedCornerShape(4.dp))
            .background(if (positive) M.Ok.copy(alpha = 0.16f) else Color.Transparent)
            .then(if (positive) Modifier else Modifier.drawWithContent {
                drawContent()
                drawRoundRect(Color(0xFF4F5660), cornerRadius = CornerRadius(4.dp.toPx()), style = Stroke(1.dp.toPx()))
            })
            .padding(horizontal = 5.dp, vertical = 2.dp),
    ) {
        Text(text, style = Type.caption.copy(color = if (positive) Color(0xFF8FE0A8) else M.Paper, fontWeight = androidx.compose.ui.text.font.FontWeight.Bold))
    }
}
