package tv.muncher.tv.ui

import android.graphics.Typeface
import android.view.KeyEvent as AndroidKeyEvent
import androidx.activity.compose.BackHandler
import android.app.Activity
import android.os.SystemClock
import android.content.Context
import android.content.ContextWrapper
import android.content.pm.ActivityInfo
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.runtime.DisposableEffect
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.annotation.OptIn
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.layout.wrapContentSize
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.border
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
import androidx.compose.foundation.layout.widthIn
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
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
import androidx.media3.exoplayer.upstream.DefaultBandwidthMeter
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.CaptionStyleCompat
import androidx.media3.ui.PlayerView
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import tv.muncher.core.Format
import tv.muncher.core.api.Announcement
import tv.muncher.core.api.Card
import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.announcement
import tv.muncher.core.api.PlaybackRequest
import tv.muncher.core.api.PlaybackStart
import tv.muncher.core.api.Prefs
import tv.muncher.core.api.Stream
import tv.muncher.core.playback.Autoplay
import tv.muncher.core.playback.Quality
import tv.muncher.core.playback.Scrubber
import tv.muncher.core.playback.StallWatch
import tv.muncher.core.playback.SubtitleLook
import tv.muncher.core.playback.Thumbnails
import tv.muncher.core.playback.TrackChoice
import tv.muncher.core.playback.Tracks
import tv.muncher.tv.Capabilities
import tv.muncher.tv.graph

private const val SIDE_SUBTITLE_ID = "muncher-subtitle"

/**
 * Plays a movie or episode. The server decides how (the file as it is, remuxed or converted)
 * from this TV's profile; subtitles are drawn here in the person's subtitle look. At the end of
 * an episode it offers the next one ([onPlayNext] with the episode and where to start).
 */
@OptIn(UnstableApi::class)
@Composable
fun PlayerScreen(route: tv.muncher.tv.PlayRoute, onExit: () -> Unit, onPlayNext: (String, Long) -> Unit) {
    val itemId = route.itemId
    val startMs = route.startMs
    // The version chosen on the title's page, else the first.
    fun versionOf(d: ItemDetail?) = d?.versions?.let { vs -> vs.firstOrNull { it.id == route.versionId } ?: vs.firstOrNull() }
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
    /** Which column of the panel gets focus: 0 subtitles, 1 audio, 2 quality. */
    var panelColumn by remember { mutableIntStateOf(0) }
    /**
     * The quality the person chose (remembered on this device), and for Auto the level the
     * stream is at: where the server started it, then where Auto stepped down to.
     */
    var quality by remember { mutableStateOf<Quality?>(null) }
    var autoLevel by remember { mutableStateOf<Quality?>(null) }
    /** The next episode, counting down to play by itself; or held while asking "Are you still watching?". */
    var upNext by remember { mutableStateOf<Card?>(null) }
    var stillWatching by remember { mutableStateOf<Card?>(null) }
    var countdown by remember { mutableIntStateOf(Autoplay.COUNTDOWN) }
    /** The end was reached (or the credits skipped to it) and reported as watched; its position. */
    var finishedAt by remember { mutableStateOf<Long?>(null) }
    /** A message an admin sent, over the top of the picture for 20 seconds. */
    var banner by remember { mutableStateOf<Announcement?>(null) }
    /** A short note over the video, such as Auto lowering the quality. */
    var notice by remember { mutableStateOf("") }
    val stalls = remember { StallWatch() }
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
    /** What the end of the stream does; set below, once the functions it calls exist. */
    val ended = remember { java.util.concurrent.atomic.AtomicReference<() -> Unit> {} }

    DisposableEffect(player) {
        val listener = object : Player.Listener {
            override fun onIsPlayingChanged(isPlaying: Boolean) { playing = isPlaying }
            override fun onPlaybackStateChanged(state: Int) { if (state == Player.STATE_ENDED) ended.get().invoke() }
            override fun onTracksChanged(tracks: MediaTracks) {
                applyTrackChoice(player, tracks, wanted.value)
                val chosen = tracks.groups.filter { it.isSelected }.joinToString { g ->
                    val f = g.getTrackFormat(0)
                    "${f.sampleMimeType} ${f.language ?: ""} ${f.label ?: ""}".trim()
                }
                android.util.Log.i("MuncherPlayer", "tracks: $chosen")
            }
            override fun onPlayerError(e: androidx.media3.common.PlaybackException) { error = "Playback stopped: ${e.errorCodeName}" }
            // Waiting for data after the person moved isn't a stall.
            override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) {
                if (reason == Player.DISCONTINUITY_REASON_SEEK) stalls.started(SystemClock.elapsedRealtime())
            }
        }
        player.addListener(listener)
        onDispose {
            player.removeListener(listener)
            val s = start
            // After the end was reported as watched, leave it at the end.
            val at = finishedAt ?: player.currentPosition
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

    /** What the server is asked for now: the chosen level, or for Auto where it has got to (at first nothing). */
    fun limit(): Quality = quality.let { q -> if (q == null || q == Quality.AUTO) autoLevel ?: Quality.AUTO else q }

    suspend fun begin(atMs: Long, tracks: TrackChoice) {
        val detail = item ?: return
        val q = limit()
        val previous = start
        if (previous != null) runCatching { api.stopPlayback(previous.playId, previous.sessionId, atMs) }
        val version = versionOf(detail)
        val s = try {
            api.startPlayback(
                itemId,
                PlaybackRequest(
                    versionId = version?.id,
                    audioStreamId = tracks.audioId.ifEmpty { null },
                    subtitleStreamId = tracks.subtitleId.ifEmpty { null },
                    startMs = atMs,
                    profile = Capabilities.profile(context),
                    // Auto at first sends nothing: the server starts at the person's default here.
                    quality = q.requestId,
                ),
            )
        } catch (e: Exception) {
            error = "Muncher can't play this: ${e.message}"
            return
        }
        start = s
        choice = tracks
        // Auto shows the level the server started at, and steps down from there.
        if (quality == null || quality == Quality.AUTO) Quality.level(s.quality.ifEmpty { null })?.let { autoLevel = it }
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
        stalls.started(SystemClock.elapsedRealtime())
        error = ""
    }

    /** Another quality: starts again from here, and is remembered for the next film. */
    fun chooseQuality(next: Quality) {
        quality = next
        autoLevel = null
        stalls.reset(SystemClock.elapsedRealtime())
        scope.launch { graph.saveQuality(next) }
        // No need to start again when the stream is already at that level (Auto: where the
        // server would start it).
        val now = start?.quality?.let { Quality.level(it.ifEmpty { null }) }
        val target = if (next == Quality.AUTO) Quality.startLevel(prefs) else next
        if (now != null && target != null && now == target) {
            if (next == Quality.AUTO) autoLevel = now
        } else {
            scope.launch { begin(player.currentPosition, choice) }
        }
    }

    // Auto: the stream keeps stalling, so ask for less, sized by the speed ExoPlayer measured.
    fun lowerAuto() {
        stalls.reset(SystemClock.elapsedRealtime())
        val measured = DefaultBandwidthMeter.getSingletonInstance(context).bitrateEstimate
        val next = Quality.lower(autoLevel, measured) ?: return
        autoLevel = next
        notice = "Slow connection: now ${next.label}"
        scope.launch { begin(player.currentPosition, choice) }
    }
    LaunchedEffect(notice) {
        if (notice.isNotEmpty()) { delay(6_000); notice = "" }
    }

    LaunchedEffect(itemId) {
        // Unless the Up next countdown started this, the episodes-in-a-row count starts again.
        graph.autoplay.entered(itemId)
        try {
            val detail = api.item(itemId)
            item = detail
            prefs = runCatching { api.prefs() }.getOrNull()
            // A level above this connection's ceiling is not offered: the best allowed one instead.
            quality = Quality.within(graph.quality(), Quality.ceiling(prefs))
            val streams = versionOf(detail)?.files?.firstOrNull()?.streams.orEmpty()
            // Tracks chosen on the title's page, else the person's preferred ones.
            val fallback = Tracks.defaults(streams, prefs)
            begin(startMs, TrackChoice(route.audioId ?: fallback.audioId, route.subtitleId ?: fallback.subtitleId))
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
            val waiting = player.playbackState == Player.STATE_BUFFERING && player.playWhenReady
            if (quality == Quality.AUTO && start != null && stalls.update(waiting, SystemClock.elapsedRealtime())) lowerAuto()
            delay(250)
        }
    }

    fun touch() { lastInput = System.currentTimeMillis(); controls = true }

    // ── The end of an episode: Up next, or "Are you still watching?" ─────────────────────
    /** The show's next episode, when it is another one: offered with a countdown, or asked about. */
    suspend fun offerNext() {
        val detail = item ?: return
        val showId = detail.show?.id ?: return
        if (detail.kind != "episode") return
        val next = runCatching { api.item(showId).nextUp }.getOrNull() ?: return
        if (next.id == itemId) return
        controls = false
        panel = false
        if (graph.autoplay.shouldAsk(prefs?.stillWatchingAfter ?: 3)) {
            player.pause()
            stillWatching = next
        } else {
            countdown = Autoplay.COUNTDOWN
            upNext = next
        }
    }

    /** The end was reached, or the credits skipped to it: saved as watched, then what comes next. */
    fun finish() {
        if (finishedAt != null) return
        val end = duration.takeIf { it > 0 } ?: start?.durationMs?.takeIf { it > 0 } ?: player.currentPosition
        finishedAt = end
        scope.launch {
            runCatching { api.reportProgress(itemId, end, end) }
            offerNext()
        }
    }
    ended.set(::finish)

    fun playNext(next: Card) {
        upNext = null
        stillWatching = null
        onPlayNext(next.id, next.positionMs)
    }

    LaunchedEffect(upNext) {
        val next = upNext ?: return@LaunchedEffect
        while (countdown > 0) {
            delay(1_000)
            countdown--
        }
        // Nobody pressed anything: the next episode starts by itself, and counts.
        graph.autoplay.counted(next.id)
        playNext(next)
    }

    // ── Skip lengths: the person's, for the remote's left and right and a double tap ──────
    val skipBackMs = (prefs?.skipBackSeconds ?: 10).coerceIn(5, 60) * 1_000L
    val skipForwardMs = (prefs?.skipForwardSeconds ?: 10).coerceIn(5, 60) * 1_000L

    // ── Announcements from an admin, while the player is open ──────────────────────────────
    LaunchedEffect(Unit) {
        while (true) {
            try {
                api.events().collect { e -> e.announcement()?.let { banner = it } }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                // Dropped or refused: try again in a moment.
            }
            delay(5_000)
        }
    }
    LaunchedEffect(banner) {
        if (banner != null) { delay(20_000); banner = null }
    }

    // Holding left or right (or rewind and fast forward) moves a target along the line, faster
    // the longer the key is held, with a preview picture; letting go jumps there once. A short
    // press of left or right moves the person's skip length (10 s unless changed on the web).
    // The rules are in core (Scrubber), shared with the phone app later.
    val scrubber = remember { Scrubber { android.os.SystemClock.uptimeMillis() } }
    var scrub by remember { mutableStateOf<Long?>(null) }
    fun scrubStep(direction: Int, base: Long, repeat: Boolean) {
        if (finishedAt != null && direction < 0) finishedAt = null // watching again
        val end = (duration.takeIf { it > 0 } ?: start?.durationMs ?: 0L).let { if (it > 1_000) it - 1_000 else 0L }
        scrubber.step(direction, base, repeat, player.currentPosition, end)?.let { scrub = it }
        touch()
    }
    fun commitScrub(): Boolean {
        val target = scrubber.commit() ?: return false
        scrub = null
        player.seekTo(target)
        touch()
        return true
    }

    // Touch screens: a finger drags along the line to a place (with the preview picture) and
    // letting go jumps there.
    fun dragTo(fraction: Float) {
        val d = duration.takeIf { it > 0 } ?: return
        scrub = (fraction.coerceIn(0f, 1f) * d).toLong()
        touch()
    }
    fun dragDone() {
        scrub?.let { player.seekTo(it) }
        scrub = null
        touch()
    }

    val adapt = LocalAdapt.current
    val view = LocalView.current
    if (adapt.touch) {
        // Phones and tablets play on their side, full screen; the bars come back with a swipe.
        DisposableEffect(Unit) {
            val activity = view.context.findActivity()
            val before = activity?.requestedOrientation
            activity?.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
            val bars = activity?.window?.let { WindowCompat.getInsetsController(it, view) }
            bars?.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            bars?.hide(WindowInsetsCompat.Type.systemBars())
            onDispose {
                bars?.show(WindowInsetsCompat.Type.systemBars())
                if (before != null) activity.requestedOrientation = before
            }
        }
    }
    val side = if (adapt.tv) 68.dp else 24.dp

    BackHandler {
        when {
            upNext != null || stillWatching != null -> onExit()
            banner != null -> banner = null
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
    val asking = upNext != null || stillWatching != null
    // With the controls hidden the screen itself holds focus, so the remote's keys reach it.
    LaunchedEffect(controls, panel, asking) { if (!controls && !panel && !asking) runCatching { rootFocus.requestFocus() } }

    Box(
        Modifier.fillMaxSize().background(Color.Black)
            // A tap shows the controls or hides them; a double tap on the left or right half
            // goes back or forward 10 seconds.
            // Any touch means someone is there: the episodes-in-a-row count starts again.
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        if (awaitPointerEvent(PointerEventPass.Initial).type == PointerEventType.Press) graph.autoplay.input()
                    }
                }
            }
            .pointerInput(skipBackMs, skipForwardMs) {
                detectTapGestures(
                    onTap = { if (controls && playing && !panel) controls = false else touch() },
                    onDoubleTap = { at ->
                        val by = if (at.x < size.width / 2) -skipBackMs else skipForwardMs
                        player.seekTo((player.currentPosition + by).coerceAtLeast(0))
                        touch()
                    },
                )
            }
            .focusRequester(rootFocus).focusable().onPreviewKeyEvent { e ->
            val code = e.key.nativeKeyCode
            val repeat = e.nativeKeyEvent.repeatCount > 0
            if (e.type == KeyEventType.KeyUp) {
                // Letting go of a seeking key jumps to where it was moved.
                return@onPreviewKeyEvent when (code) {
                    AndroidKeyEvent.KEYCODE_DPAD_LEFT, AndroidKeyEvent.KEYCODE_DPAD_RIGHT,
                    AndroidKeyEvent.KEYCODE_MEDIA_FAST_FORWARD, AndroidKeyEvent.KEYCODE_MEDIA_REWIND -> commitScrub()
                    else -> false
                }
            }
            if (e.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
            // Any key means someone is there: the episodes-in-a-row count starts again.
            graph.autoplay.input()
            // The Up next panel or the question has the keys.
            if (asking) return@onPreviewKeyEvent false
            when (code) {
                AndroidKeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> { if (player.isPlaying) player.pause() else player.play(); touch(); true }
                AndroidKeyEvent.KEYCODE_MEDIA_PLAY -> { player.play(); true }
                AndroidKeyEvent.KEYCODE_MEDIA_PAUSE -> { player.pause(); touch(); true }
                AndroidKeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> { scrubStep(1, 30_000, repeat); true }
                AndroidKeyEvent.KEYCODE_MEDIA_REWIND -> { scrubStep(-1, 30_000, repeat); true }
                else -> {
                    if (!controls) {
                        // The first press only shows the controls (centre also pauses).
                        when (code) {
                            AndroidKeyEvent.KEYCODE_DPAD_CENTER, AndroidKeyEvent.KEYCODE_ENTER -> player.pause()
                            AndroidKeyEvent.KEYCODE_DPAD_LEFT -> scrubStep(-1, skipBackMs, repeat)
                            AndroidKeyEvent.KEYCODE_DPAD_RIGHT -> scrubStep(1, skipForwardMs, repeat)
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
                Column(Modifier.padding(start = side, top = 32.dp)) {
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
                    modifier = Modifier.align(Alignment.TopEnd).padding(top = 36.dp, end = side),
                )
            }
            val shown = scrub ?: position
            Column(Modifier.align(Alignment.BottomStart).fillMaxWidth().padding(horizontal = side, vertical = 24.dp)) {
                val tp = start?.trickplay
                val at = scrub
                if (at != null && tp != null && tp.count > 0 && duration > 0) {
                    SeekThumb(tp, at, (at.toFloat() / duration).coerceIn(0f, 1f), api)
                }
                SeekBar(shown, duration, start?.markers.orEmpty().filter { it.kind == "intro" }.map { it.startMs to it.endMs }, seekFocus, firstButton,
                    onScrub = { direction, repeat -> scrubStep(direction, if (direction < 0) skipBackMs else skipForwardMs, repeat) },
                    onDrag = ::dragTo,
                    onDragEnd = ::dragDone,
                    touch = adapt.touch,
                    onToggle = {
                        if (!commitScrub()) {
                            if (player.isPlaying) player.pause() else player.play()
                            touch()
                        }
                    })
                Row(Modifier.fillMaxWidth().padding(top = 8.dp), horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(Format.clock(shown), style = Type.meta)
                    if (duration > 0) Text("${Format.duration((duration - shown).coerceAtLeast(0))} left", style = Type.meta)
                }
                // On a narrow phone the buttons scroll sideways instead of squeezing their labels.
                Row(Modifier.padding(top = 12.dp).horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    val streams = versionOf(item)?.files?.firstOrNull()?.streams.orEmpty()
                    val sub = streams.firstOrNull { it.id == choice.subtitleId }
                    MButton(if (playing) "Pause" else "Play", { if (player.isPlaying) player.pause() else player.play(); touch() }, Modifier.focusRequester(firstButton), icon = if (playing) Icons.Pause else Icons.Play)
                    MButton("Subtitles: ${sub?.let { Tracks.label(it) } ?: "Off"}", { panelColumn = 0; panel = true }, icon = Icons.Subtitles)
                    MButton("Audio", { panelColumn = 1; panel = true }, icon = Icons.Audio)
                    MButton("Quality: ${qualityLabel(quality ?: Quality.AUTO, autoLevel)}", { panelColumn = 2; panel = true }, icon = Icons.Quality)
                }
            }
            LaunchedEffect(Unit) { if (adapt.tv) runCatching { seekFocus.requestFocus() } }
        }

        val skip = skippable ?: credits
        if (skip != null && !panel && !asking) {
            Box(Modifier.align(Alignment.BottomEnd).padding(end = side, bottom = if (controls) 150.dp else 60.dp)) {
                MButton(if (skip.kind == "credits") "Skip credits" else if (skip.kind == "recap") "Skip recap" else "Skip intro", {
                    player.seekTo(skip.endMs)
                    touch()
                    // Credits that run to the end: that is the end of the episode.
                    val end = duration.takeIf { it > 0 } ?: start?.durationMs ?: 0L
                    if (skip.kind == "credits" && end > 0 && skip.endMs >= end - 2_000) finish()
                }, icon = Icons.Skip, large = true)
            }
        }

        if (notice.isNotEmpty()) {
            Text(
                notice,
                style = Type.body.copy(color = M.Paper),
                modifier = Modifier.align(Alignment.TopCenter).padding(top = 36.dp)
                    .clip(RoundedCornerShape(50)).background(M.Surface.copy(alpha = 0.92f)).padding(horizontal = 20.dp, vertical = 9.dp),
            )
        }

        banner?.let { b ->
            AnnouncementBanner(b, onClose = { banner = null }, modifier = Modifier.align(Alignment.TopCenter).padding(top = 24.dp, start = side, end = side))
        }

        upNext?.let { next ->
            NextPanel(
                heading = "Up next: ${Autoplay.label(next)}",
                line = "Plays in $countdown s",
                yes = "Play now",
                onYes = { playNext(next) },
                onStop = onExit,
                modifier = Modifier.align(Alignment.BottomEnd).padding(end = side, bottom = 60.dp),
            )
        }
        stillWatching?.let { next ->
            NextPanel(
                heading = "Are you still watching?",
                line = "Up next: ${Autoplay.label(next)}",
                yes = "Yes, keep playing",
                onYes = { graph.autoplay.input(); playNext(next) },
                onStop = onExit,
                modifier = Modifier.align(Alignment.Center),
            )
        }

        if (panel) {
            val streams = versionOf(item)?.files?.firstOrNull()?.streams.orEmpty()
            TracksPanel(
                streams = streams,
                choice = choice,
                quality = quality ?: Quality.AUTO,
                autoLevel = autoLevel,
                levels = Quality.offered(Quality.ceiling(prefs)),
                column = panelColumn,
                onChoose = { next ->
                    panel = false
                    if (next != choice) scope.launch { begin(player.currentPosition, next) }
                },
                onQuality = { q ->
                    panel = false
                    chooseQuality(q)
                },
                modifier = Modifier.align(Alignment.CenterEnd),
            )
        }
    }
}

/** The progress line; left and right seek (see Scrubber), centre pauses or plays. */
@Composable
private fun SeekBar(
    position: Long,
    duration: Long,
    intro: List<Pair<Long, Long>>,
    focus: FocusRequester,
    below: FocusRequester,
    onScrub: (direction: Int, repeat: Boolean) -> Unit,
    onToggle: () -> Unit,
    onDrag: (fraction: Float) -> Unit,
    onDragEnd: () -> Unit,
    touch: Boolean,
) {
    var focused by remember { mutableStateOf(false) }
    val fraction = if (duration > 0) (position.toFloat() / duration).coerceIn(0f, 1f) else 0f
    Box(
        Modifier.fillMaxWidth().height(if (touch) 40.dp else 22.dp)
            // A finger: tap a place on the line, or drag along it.
            .pointerInput(Unit) {
                detectTapGestures { at -> onDrag(at.x / size.width); onDragEnd() }
            }
            .pointerInput(Unit) {
                detectHorizontalDragGestures(
                    onDragStart = { at -> onDrag(at.x / size.width) },
                    onDragEnd = onDragEnd,
                    onDragCancel = onDragEnd,
                ) { change, _ -> change.consume(); onDrag(change.position.x / size.width) }
            }
            .focusRequester(focus)
            .focusProperties { down = below }
            .onFocusChanged { focused = it.isFocused }
            .onPreviewKeyEvent { e ->
                if (e.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
                when (e.key.nativeKeyCode) {
                    AndroidKeyEvent.KEYCODE_DPAD_LEFT -> { onScrub(-1, e.nativeKeyEvent.repeatCount > 0); true }
                    AndroidKeyEvent.KEYCODE_DPAD_RIGHT -> { onScrub(1, e.nativeKeyEvent.repeatCount > 0); true }
                    AndroidKeyEvent.KEYCODE_DPAD_CENTER, AndroidKeyEvent.KEYCODE_ENTER -> { onToggle(); true }
                    else -> false
                }
            }
            .focusable(),
        contentAlignment = Alignment.CenterStart,
    ) {
        Box(Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(3.dp)).background(Color(0x40EEF0F3))) {
            Box(Modifier.fillMaxWidth(fraction).fillMaxHeight().background(M.Accent))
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

/** "Auto", or "Auto (720p · 4 Mbit/s)" once the level it plays at is known. */
private fun qualityLabel(q: Quality, autoLevel: Quality?) =
    if (q == Quality.AUTO && autoLevel != null) "Auto (${autoLevel.label})" else q.label

/**
 * Subtitles and audio, chosen from the file's tracks, and the picture quality; choosing
 * restarts at the same place. Focus starts in [column] (0 subtitles, 1 audio, 2 quality).
 */
@Composable
private fun TracksPanel(
    streams: List<Stream>,
    choice: TrackChoice,
    quality: Quality,
    autoLevel: Quality?,
    /** Auto and the levels under this connection's ceiling. */
    levels: List<Quality>,
    column: Int,
    onChoose: (TrackChoice) -> Unit,
    onQuality: (Quality) -> Unit,
    modifier: Modifier,
) {
    val subs = streams.filter { it.kind == "subtitle" }
    val audios = streams.filter { it.kind == "audio" }
    val firstSub = remember { FocusRequester() }
    val firstAudio = remember { FocusRequester() }
    val firstQuality = remember { FocusRequester() }
    LaunchedEffect(Unit) {
        val target = when {
            column == 2 -> firstQuality
            column == 1 && audios.isNotEmpty() -> firstAudio
            else -> firstSub
        }
        runCatching { target.requestFocus() }
    }
    Row(
        modifier.fillMaxHeight().width(640.dp).background(M.Surface.copy(alpha = 0.97f)).padding(horizontal = 28.dp, vertical = 36.dp),
        horizontalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            item { Text("Subtitles", style = Type.rowHeading.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 8.dp)) }
            item { TrackRow("Off", choice.subtitleId.isEmpty(), Modifier.focusRequester(firstSub)) { onChoose(choice.copy(subtitleId = "")) } }
            items(subs, key = { it.id }) { s -> TrackRow(Tracks.label(s), s.id == choice.subtitleId) { onChoose(choice.copy(subtitleId = s.id)) } }
        }
        LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            item { Text("Audio", style = Type.rowHeading.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 8.dp)) }
            items(audios, key = { it.id }) { a ->
                val selected = a.id == choice.audioId || (choice.audioId.isEmpty() && (a.default || audios.none { it.default } && a == audios.first()))
                TrackRow(Tracks.label(a), selected, if (a == audios.first()) Modifier.focusRequester(firstAudio) else Modifier) { onChoose(choice.copy(audioId = a.id)) }
            }
        }
        LazyColumn(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            item { Text("Quality", style = Type.rowHeading.copy(color = M.Quiet), modifier = Modifier.padding(bottom = 8.dp)) }
            items(levels, key = { it.id }) { q ->
                TrackRow(qualityLabel(q, autoLevel), q == quality, if (q == levels.first()) Modifier.focusRequester(firstQuality) else Modifier) { onQuality(q) }
            }
        }
    }
}

/** The admin's announcement: the title in bold, the body under it, and Close. */
@Composable
private fun AnnouncementBanner(a: Announcement, onClose: () -> Unit, modifier: Modifier) {
    Row(
        modifier.widthIn(max = 720.dp).clip(RoundedCornerShape(12.dp)).background(M.Surface.copy(alpha = 0.95f))
            .border(1.dp, M.Accent.copy(alpha = 0.5f), RoundedCornerShape(12.dp))
            .padding(start = 20.dp, end = 8.dp, top = 12.dp, bottom = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f, fill = false), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Text(a.title, style = Type.body.copy(color = M.Paper, fontWeight = FontWeight.Bold))
            a.body?.takeIf { it.isNotEmpty() }?.let { Text(it, style = Type.body.copy(fontSize = 14.sp)) }
        }
        MButton("Close", onClose, icon = Icons.Close)
    }
}

/** Up next, or "Are you still watching?": what comes next, a yes and Stop. Focus starts on yes. */
@Composable
private fun NextPanel(heading: String, line: String, yes: String, onYes: () -> Unit, onStop: () -> Unit, modifier: Modifier) {
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
    Column(
        modifier.widthIn(max = 520.dp).clip(RoundedCornerShape(14.dp)).background(M.Surface.copy(alpha = 0.96f)).padding(22.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(heading, style = Type.pageHeading.copy(fontSize = 20.sp), maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(line, style = Type.meta)
        Row(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            MButton(yes, onYes, Modifier.focusRequester(focus), icon = Icons.Play, large = true)
            MButton("Stop", onStop, large = true)
        }
    }
}

@Composable
private fun TrackRow(label: String, selected: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Focusable(onClick, modifier) { focused ->
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp))
                .background(if (focused) M.Accent else if (selected) M.Accent.copy(alpha = 0.14f) else Color.Transparent)
                .padding(horizontal = 12.dp, vertical = 9.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            val color = if (focused) M.Ink else if (selected) M.Accent else M.PaperSoft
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

/**
 * The seek thumbnail for a place in the video, cut out of the server's thumbnail sheet (one
 * picture every intervalMs, cols × rows to a sheet), above the knob.
 */
@Composable
private fun SeekThumb(tp: tv.muncher.core.api.Trickplay, at: Long, fraction: Float, api: tv.muncher.core.api.MuncherClient) {
    val spot = Thumbnails.locate(tp, at)
    val w = 192.dp
    val h = w * tp.height.toFloat() / maxOf(1, tp.width)
    androidx.compose.foundation.layout.BoxWithConstraints(Modifier.fillMaxWidth().padding(bottom = 10.dp)) {
        val left = (maxWidth * fraction - w / 2).coerceIn(0.dp, maxWidth - w)
        Box(
            Modifier.padding(start = left).size(w, h)
                .clip(RoundedCornerShape(6.dp))
                .background(Color.Black)
                .border(1.5.dp, M.Paper, RoundedCornerShape(6.dp)),
        ) {
            coil3.compose.AsyncImage(
                model = api.resolve(tp.url.replace("{n}", spot.sheet.toString())),
                contentDescription = null,
                contentScale = androidx.compose.ui.layout.ContentScale.FillBounds,
                modifier = Modifier
                    .wrapContentSize(Alignment.TopStart, unbounded = true)
                    .requiredSize(w * tp.cols, h * tp.rows)
                    .offset(x = -w * spot.col, y = -h * spot.row),
            )
            Text(
                Format.clock(at),
                style = Type.cardTitle.copy(color = M.Paper, shadow = androidx.compose.ui.graphics.Shadow(Color.Black, blurRadius = 6f)),
                modifier = Modifier.align(Alignment.BottomCenter).padding(bottom = 4.dp),
            )
        }
    }
}

private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}
