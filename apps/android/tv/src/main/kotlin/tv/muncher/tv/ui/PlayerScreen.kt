package tv.muncher.tv.ui

import android.graphics.Typeface
import android.view.KeyEvent as AndroidKeyEvent
import androidx.activity.compose.BackHandler
import androidx.annotation.OptIn
import androidx.compose.foundation.background
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.nativeKeyCode
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.key.key
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks as MediaTracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.CaptionStyleCompat
import androidx.media3.ui.PlayerView
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import tv.muncher.core.Format
import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.PlaybackRequest
import tv.muncher.core.api.PlaybackStart
import tv.muncher.core.api.Prefs
import tv.muncher.core.api.Stream
import tv.muncher.core.playback.SubtitleLook
import tv.muncher.core.playback.TrackChoice
import tv.muncher.core.playback.Tracks
import tv.muncher.tv.Capabilities
import tv.muncher.tv.graph

private const val SIDE_SUBTITLE_ID = "muncher-subtitle"

/**
 * Plays a movie or episode. The server decides how (the file as it is, remuxed or converted)
 * from this TV's profile; subtitles are drawn here in the person's subtitle look.
 */
@OptIn(UnstableApi::class)
@Composable
fun PlayerScreen(itemId: String, startMs: Long, onExit: () -> Unit, onPlayNext: (String) -> Unit) {
    val context = LocalContext.current
    val graph = context.graph
    val api = remember { graph.api }
    val scope = rememberCoroutineScope()

    var item by remember { mutableStateOf<ItemDetail?>(null) }
    var prefs by remember { mutableStateOf<Prefs?>(null) }
    var start by remember { mutableStateOf<PlaybackStart?>(null) }
    var choice by remember { mutableStateOf(TrackChoice("", "")) }
    var error by remember { mutableStateOf("") }
    var controls by remember { mutableStateOf(true) }
    var panel by remember { mutableStateOf(false) }
    var position by remember { mutableLongStateOf(startMs) }
    var duration by remember { mutableLongStateOf(0L) }
    var playing by remember { mutableStateOf(false) }
    var lastInput by remember { mutableLongStateOf(System.currentTimeMillis()) }

    val player = remember {
        val http = OkHttpDataSource.Factory(graph.http).setDefaultRequestProperties(mapOf("Authorization" to (api.authorization ?: "")))
        ExoPlayer.Builder(context).setMediaSourceFactory(DefaultMediaSourceFactory(http)).build()
    }
    // What the text and audio track choice should be once the player knows the file's tracks.
    val wanted = remember { mutableStateOf<Pair<Stream?, Stream?>>(null to null) }

    DisposableEffect(player) {
        val listener = object : Player.Listener {
            override fun onIsPlayingChanged(isPlaying: Boolean) { playing = isPlaying }
            override fun onTracksChanged(tracks: MediaTracks) {
                applyTrackChoice(player, tracks, wanted.value)
                val chosen = tracks.groups.filter { it.isSelected }.joinToString { g ->
                    val f = g.getTrackFormat(0)
                    "${f.sampleMimeType} ${f.language ?: ""} ${f.label ?: ""}".trim()
                }
                android.util.Log.i("MuncherPlayer", "tracks: $chosen")
            }
            override fun onPlayerError(e: androidx.media3.common.PlaybackException) { error = "Playback stopped: ${e.errorCodeName}" }
        }
        player.addListener(listener)
        onDispose {
            player.removeListener(listener)
            val s = start
            val at = player.currentPosition
            player.release()
            if (s != null) {
                // Leaving the player: save where we are and end the server's stream.
                scope.launch(NonCancellable) {
                    runCatching { api.reportProgress(itemId, at, s.durationMs.takeIf { it > 0 }) }
                    runCatching { api.stopPlayback(s.playId, s.sessionId, at) }
                }
            }
        }
    }

    suspend fun begin(atMs: Long, tracks: TrackChoice) {
        val detail = item ?: return
        val previous = start
        if (previous != null) runCatching { api.stopPlayback(previous.playId, previous.sessionId, atMs) }
        val version = detail.versions.firstOrNull()
        val s = try {
            api.startPlayback(
                itemId,
                PlaybackRequest(
                    versionId = version?.id,
                    audioStreamId = tracks.audioId.ifEmpty { null },
                    subtitleStreamId = tracks.subtitleId.ifEmpty { null },
                    startMs = atMs,
                    profile = Capabilities.profile(context),
                ),
            )
        } catch (e: Exception) {
            error = "Muncher can't play this: ${e.message}"
            return
        }
        start = s
        choice = tracks
        val streams = version?.files?.firstOrNull()?.streams.orEmpty()
        val sub = streams.firstOrNull { it.id == tracks.subtitleId }
        wanted.value = streams.firstOrNull { it.id == tracks.audioId } to sub

        val media = MediaItem.Builder()
            .setUri(api.resolve(s.url))
            .apply { if (s.hls) setMimeType(MimeTypes.APPLICATION_M3U8) }
        val subtitle = s.subtitle
        if (subtitle?.mode == "vtt" && subtitle.url != null) {
            media.setSubtitleConfigurations(
                listOf(
                    MediaItem.SubtitleConfiguration.Builder(android.net.Uri.parse(api.resolve(subtitle.url!!)))
                        .setId(SIDE_SUBTITLE_ID)
                        .setMimeType(MimeTypes.TEXT_VTT)
                        .setLanguage(sub?.language)
                        .setSelectionFlags(C.SELECTION_FLAG_DEFAULT)
                        .build(),
                ),
            )
        }
        player.trackSelectionParameters = player.trackSelectionParameters.buildUpon()
            .clearOverrides()
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, sub == null || subtitle?.mode == "burn")
            .build()
        player.setMediaItem(media.build(), atMs)
        player.prepare()
        player.play()
        error = ""
    }

    LaunchedEffect(itemId) {
        try {
            val detail = api.item(itemId)
            item = detail
            prefs = runCatching { api.prefs() }.getOrNull()
            val streams = detail.versions.firstOrNull()?.files?.firstOrNull()?.streams.orEmpty()
            begin(startMs, Tracks.defaults(streams, prefs))
        } catch (e: Exception) {
            error = "Can't load this title: ${e.message}"
        }
    }

    // Position for the controls, progress to the server every 10 s, controls hide after 5 s.
    LaunchedEffect(player) {
        var lastReport = 0L
        while (true) {
            position = player.currentPosition
            duration = player.duration.takeIf { it > 0 } ?: start?.durationMs ?: 0
            val now = System.currentTimeMillis()
            if (playing && now - lastReport > 10_000 && start != null) {
                lastReport = now
                val at = position
                launch { runCatching { api.reportProgress(itemId, at, duration.takeIf { it > 0 }) } }
            }
            if (controls && !panel && playing && now - lastInput > 5_000) controls = false
            delay(250)
        }
    }

    fun touch() { lastInput = System.currentTimeMillis(); controls = true }
    fun seekBy(ms: Long) {
        player.seekTo((player.currentPosition + ms).coerceIn(0, (duration.takeIf { it > 0 } ?: Long.MAX_VALUE)))
        touch()
    }

    BackHandler {
        when {
            panel -> panel = false
            controls && playing -> controls = false
            else -> onExit()
        }
    }

    val controlsShown = controls && error.isEmpty()
    val look = SubtitleLook.from(prefs?.effectiveSubtitleStyle ?: tv.muncher.core.api.SubtitleStyle())
    val skippable = start?.markers?.firstOrNull { (it.kind == "intro" || it.kind == "recap") && position >= it.startMs && position < it.endMs - 1500 }
    val credits = start?.markers?.firstOrNull { it.kind == "credits" && position >= it.startMs && position < it.endMs }
    val seekFocus = remember { FocusRequester() }
    val rootFocus = remember { FocusRequester() }
    val firstButton = remember { FocusRequester() }
    // With the controls hidden the screen itself holds focus, so the remote's keys reach it.
    LaunchedEffect(controls, panel) { if (!controls && !panel) runCatching { rootFocus.requestFocus() } }

    Box(
        Modifier.fillMaxSize().background(Color.Black).focusRequester(rootFocus).focusable().onPreviewKeyEvent { e ->
            if (e.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
            when (e.key.nativeKeyCode) {
                AndroidKeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> { if (player.isPlaying) player.pause() else player.play(); touch(); true }
                AndroidKeyEvent.KEYCODE_MEDIA_PLAY -> { player.play(); true }
                AndroidKeyEvent.KEYCODE_MEDIA_PAUSE -> { player.pause(); touch(); true }
                AndroidKeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> { seekBy(30_000); true }
                AndroidKeyEvent.KEYCODE_MEDIA_REWIND -> { seekBy(-10_000); true }
                else -> {
                    if (!controls) {
                        // The first press only shows the controls (centre also pauses).
                        when (e.key.nativeKeyCode) {
                            AndroidKeyEvent.KEYCODE_DPAD_CENTER, AndroidKeyEvent.KEYCODE_ENTER -> player.pause()
                            AndroidKeyEvent.KEYCODE_DPAD_LEFT -> seekBy(-10_000)
                            AndroidKeyEvent.KEYCODE_DPAD_RIGHT -> seekBy(10_000)
                        }
                        touch()
                        true
                    } else {
                        lastInput = System.currentTimeMillis()
                        false
                    }
                }
            }
        },
    ) {
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    useController = false
                    isFocusable = false
                    descendantFocusability = android.view.ViewGroup.FOCUS_BLOCK_DESCENDANTS
                    resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FIT
                    this.player = player
                    keepScreenOn = true
                }
            },
            update = { view ->
                view.subtitleView?.apply {
                    setApplyEmbeddedStyles(false)
                    setApplyEmbeddedFontSizes(false)
                    setFractionalTextSize(look.textSizeFraction)
                    // Lifted above the controls while they show.
                    setBottomPaddingFraction(if (controlsShown) maxOf(look.bottomFraction, 0.3f) else look.bottomFraction)
                    setStyle(
                        CaptionStyleCompat(
                            look.textColor.toInt(),
                            look.backgroundColor.toInt(),
                            android.graphics.Color.TRANSPARENT,
                            if (look.outline) CaptionStyleCompat.EDGE_TYPE_OUTLINE else CaptionStyleCompat.EDGE_TYPE_NONE,
                            android.graphics.Color.BLACK,
                            when (look.font) {
                                "serif" -> Typeface.SERIF
                                "mono" -> Typeface.MONOSPACE
                                else -> Typeface.create("sans-serif-medium", Typeface.NORMAL)
                            },
                        ),
                    )
                }
            },
            modifier = Modifier.fillMaxSize(),
        )

        if (error.isNotEmpty()) {
            Column(Modifier.align(Alignment.Center).width(560.dp), verticalArrangement = Arrangement.spacedBy(14.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(error, style = Type.body.copy(color = M.Paper))
                MButton("Back", onExit, large = true)
            }
            return@Box
        }

        if (controls) {
            Box(Modifier.fillMaxSize().background(Brush.verticalGradient(0f to Color(0xBF000000), 0.3f to Color.Transparent, 0.55f to Color.Transparent, 1f to Color(0xE0000000))))
            val detail = item
            if (detail != null) {
                Column(Modifier.padding(start = 68.dp, top = 32.dp)) {
                    val parent = (detail.parentIndexNumber?.let { s -> "Season $s, episode ${detail.indexNumber ?: ""}" })
                    if (detail.kind == "episode" && parent != null) Text(parent, style = Type.meta)
                    Text(detail.title, style = Type.pageHeading.copy(fontSize = 24.sp))
                }
                Text(
                    when (start?.method) {
                        "direct" -> "Plays as it is"
                        "remux" -> "Plays as it is, repackaged"
                        "transcode" -> "Converted by Muncher"
                        else -> ""
                    },
                    style = Type.caption,
                    modifier = Modifier.align(Alignment.TopEnd).padding(top = 36.dp, end = 68.dp),
                )
            }
            Column(Modifier.align(Alignment.BottomStart).fillMaxWidth().padding(horizontal = 68.dp, vertical = 24.dp)) {
                SeekBar(position, duration, start?.markers.orEmpty().filter { it.kind == "intro" }.map { it.startMs to it.endMs }, seekFocus, firstButton, onSeek = { seekBy(it) }, onToggle = {
                    if (player.isPlaying) player.pause() else player.play()
                    touch()
                })
                Row(Modifier.fillMaxWidth().padding(top = 8.dp), horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(Format.clock(position), style = Type.meta)
                    if (duration > 0) Text("${Format.duration((duration - position).coerceAtLeast(0))} left", style = Type.meta)
                }
                Row(Modifier.padding(top = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    val streams = item?.versions?.firstOrNull()?.files?.firstOrNull()?.streams.orEmpty()
                    val sub = streams.firstOrNull { it.id == choice.subtitleId }
                    MButton(if (playing) "Pause" else "Play", { if (player.isPlaying) player.pause() else player.play(); touch() }, Modifier.focusRequester(firstButton), icon = if (playing) Icons.Pause else Icons.Play)
                    MButton("Subtitles: ${sub?.let { Tracks.label(it) } ?: "Off"}", { panel = true }, icon = Icons.Subtitles)
                    MButton("Audio", { panel = true }, icon = Icons.Audio)
                }
            }
            LaunchedEffect(Unit) { runCatching { seekFocus.requestFocus() } }
        }

        val skip = skippable ?: credits
        if (skip != null && !panel) {
            Box(Modifier.align(Alignment.BottomEnd).padding(end = 68.dp, bottom = if (controls) 150.dp else 60.dp)) {
                MButton(if (skip.kind == "credits") "Skip credits" else if (skip.kind == "recap") "Skip recap" else "Skip intro", {
                    player.seekTo(skip.endMs)
                    touch()
                }, icon = Icons.Skip, large = true)
            }
        }

        if (panel) {
            val streams = item?.versions?.firstOrNull()?.files?.firstOrNull()?.streams.orEmpty()
            TracksPanel(
                streams = streams,
                choice = choice,
                onChoose = { next ->
                    panel = false
                    scope.launch { begin(player.currentPosition, next) }
                },
                modifier = Modifier.align(Alignment.CenterEnd),
            )
        }
    }
}

/** The progress line; left and right move 10 seconds, centre pauses or plays. */
@Composable
private fun SeekBar(
    position: Long,
    duration: Long,
    intro: List<Pair<Long, Long>>,
    focus: FocusRequester,
    below: FocusRequester,
    onSeek: (Long) -> Unit,
    onToggle: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val fraction = if (duration > 0) (position.toFloat() / duration).coerceIn(0f, 1f) else 0f
    Box(
        Modifier.fillMaxWidth().height(22.dp)
            .focusRequester(focus)
            .focusProperties { down = below }
            .onFocusChanged { focused = it.isFocused }
            .onPreviewKeyEvent { e ->
                if (e.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
                when (e.key.nativeKeyCode) {
                    AndroidKeyEvent.KEYCODE_DPAD_LEFT -> { onSeek(-10_000); true }
                    AndroidKeyEvent.KEYCODE_DPAD_RIGHT -> { onSeek(10_000); true }
                    AndroidKeyEvent.KEYCODE_DPAD_CENTER, AndroidKeyEvent.KEYCODE_ENTER -> { onToggle(); true }
                    else -> false
                }
            }
            .focusable(),
        contentAlignment = Alignment.CenterStart,
    ) {
        Box(Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(3.dp)).background(Color(0x40F3EDE2))) {
            Box(Modifier.fillMaxWidth(fraction).fillMaxHeight().background(M.Amber))
        }
        if (duration > 0) intro.forEach { (s, e) ->
            Row(Modifier.fillMaxWidth()) {
                Spacer(Modifier.fillMaxWidth(s.toFloat() / duration))
                Box(Modifier.width(2.dp).height(11.dp).background(M.Paper.copy(alpha = 0.6f)))
            }
        }
        Row(Modifier.fillMaxWidth()) {
            Spacer(Modifier.fillMaxWidth(fraction))
            Box(Modifier.size(if (focused) 16.dp else 12.dp).clip(CircleShape).background(M.Paper))
        }
    }
}

/** Subtitles and audio, chosen from the file's tracks; choosing restarts at the same place. */
@Composable
private fun TracksPanel(streams: List<Stream>, choice: TrackChoice, onChoose: (TrackChoice) -> Unit, modifier: Modifier) {
    val subs = streams.filter { it.kind == "subtitle" }
    val audios = streams.filter { it.kind == "audio" }
    val first = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { first.requestFocus() } }
    Row(
        modifier.fillMaxHeight().width(420.dp).background(M.Surface.copy(alpha = 0.97f)).padding(horizontal = 28.dp, vertical = 36.dp),
        horizontalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            item { Text("Subtitles", style = Type.rowHeading.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 8.dp)) }
            item { TrackRow("Off", choice.subtitleId.isEmpty(), Modifier.focusRequester(first)) { onChoose(choice.copy(subtitleId = "")) } }
            items(subs, key = { it.id }) { s -> TrackRow(Tracks.label(s), s.id == choice.subtitleId) { onChoose(choice.copy(subtitleId = s.id)) } }
        }
        LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            item { Text("Audio", style = Type.rowHeading.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 8.dp)) }
            items(audios, key = { it.id }) { a ->
                val selected = a.id == choice.audioId || (choice.audioId.isEmpty() && (a.default || audios.none { it.default } && a == audios.first()))
                TrackRow(Tracks.label(a), selected) { onChoose(choice.copy(audioId = a.id)) }
            }
        }
    }
}

@Composable
private fun TrackRow(label: String, selected: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Focusable(onClick, modifier) { focused ->
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp))
                .background(if (focused) M.Amber else if (selected) M.Amber.copy(alpha = 0.14f) else Color.Transparent)
                .padding(horizontal = 12.dp, vertical = 9.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            val color = if (focused) M.Ink else if (selected) M.Amber else M.PaperSoft
            Text(label, style = Type.cardTitle.copy(color = color, fontSize = 14.sp))
            if (selected) Icon(Icons.Check, null, tint = color, modifier = Modifier.size(14.dp))
        }
    }
}

/**
 * Picks the text and audio tracks the person chose among those ExoPlayer found: the sidecar
 * WebVTT the server sent, or an embedded track in the same language.
 */
@OptIn(UnstableApi::class)
private fun applyTrackChoice(player: ExoPlayer, tracks: MediaTracks, wanted: Pair<Stream?, Stream?>) {
    val (audio, sub) = wanted
    val params = player.trackSelectionParameters.buildUpon()
    var changed = false
    if (sub != null) {
        val text = tracks.groups.filter { it.type == C.TRACK_TYPE_TEXT }
        val group = text.firstOrNull { g -> g.getTrackFormat(0).id == SIDE_SUBTITLE_ID }
            ?: text.filter { sameLanguage(it.getTrackFormat(0).language, sub.language) }.maxByOrNull { matchScore(it.getTrackFormat(0), sub) }
        if (group != null && !group.isSelected) {
            params.setOverrideForType(TrackSelectionOverride(group.mediaTrackGroup, 0))
            changed = true
        }
    }
    if (audio != null) {
        val group = tracks.groups.firstOrNull { g -> g.type == C.TRACK_TYPE_AUDIO && (0 until g.length).any { sameLanguage(g.getTrackFormat(it).language, audio.language) } }
        if (group != null && !group.isSelected && tracks.groups.count { it.type == C.TRACK_TYPE_AUDIO } > 1) {
            params.setOverrideForType(TrackSelectionOverride(group.mediaTrackGroup, 0))
            changed = true
        }
    }
    if (changed) player.trackSelectionParameters = params.build()
}

/**
 * How well one of ExoPlayer's tracks fits a stream the server listed. Files often carry two
 * tracks in one language (full and forced), so the forced flag, the title and the track number
 * (Matroska numbers tracks from 1, ffprobe counts streams from 0) tell them apart.
 */
@OptIn(UnstableApi::class)
private fun matchScore(f: androidx.media3.common.Format, s: Stream): Int {
    var score = 0
    if (((f.selectionFlags and C.SELECTION_FLAG_FORCED) != 0) == s.forced) score += 2
    if (!f.label.isNullOrEmpty() && f.label == s.title) score += 2
    if (f.id?.substringAfterLast(':') == (s.index + 1).toString()) score += 1
    return score
}

private fun sameLanguage(a: String?, b: String?): Boolean {
    if (a.isNullOrEmpty() || b.isNullOrEmpty()) return false
    return a == b || Tracks.languageName(a) == Tracks.languageName(b)
}
