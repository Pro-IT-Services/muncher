import { useCallback, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import type { Card, ItemDetail, PlaybackStart, Prefs, Stream, Trickplay } from "../api";
import { PlayIcon, useApp } from "../app";
import { clock, defaultTracks, duration, subtitleCss, trackLabel } from "../format";
import { useImage } from "../images";
import { focusEl, restoreFocus, useKeyUp, useKeys } from "../nav";
import { Keys, profileFor } from "../platform";
import { AvPlayEngine, cueAt, Html5Engine, parseVtt, usesAvPlay, type Cue, type Engine } from "./engine";
import { openEvents } from "../events";
import { advanced, arrived, episodesInARow, interrupted, nextLabel, shouldAskStillWatching, skipSeconds, stillWatchingAfter } from "./autoplay";
import { AUTO, levelOf, lowerQuality, offeredQualities, qualityLabel, saveQuality, savedQuality, StallWatch, withinCeiling, type Quality } from "./quality";

/** Credits that end this close to the end of the file: skipping them finishes the episode. */
const CREDITS_TO_END_MS = 10000;
/** How long an announcement stays over the player. */
const ANNOUNCEMENT_MS = 20000;

type Choice = { audio: string; subtitle: string };

/**
 * Plays a movie or episode. The server decides how (the file as it is, or converted to HLS)
 * from this TV's profile; subtitles are drawn by the app in the person's subtitle look.
 */
export function PlayerScreen(props: { id: string; startMs: number; versionId?: string; audio?: string; subtitle?: string }) {
  const { id, startMs } = props;
  const { api, session, back, go } = useApp();
  const videoRef = useRef<HTMLVideoElement>(null);
  const engine = useRef<Engine | null>(null);
  const started = useRef<PlaybackStart | null>(null);
  const cues = useRef<Cue[]>([]);
  const embeddedText = useRef<{ text: string; until: number }>({ text: "", until: 0 });
  const triedConverting = useRef(false);
  const detailRef = useRef<ItemDetail | null>(null);
  const choiceRef = useRef<Choice>({ audio: "", subtitle: "" });
  // The quality the person chose (remembered on this TV), and the level Auto plays at: the one
  // the server started at, or the one Auto stepped down to (autoLowered: then it is asked for).
  const qualityRef = useRef<Quality>(savedQuality());
  const autoRef = useRef<Quality | null>(null);
  const autoLowered = useRef(false);
  const prefsRef = useRef<Prefs | null>(null);
  /** The episode ended (or its credits were skipped to the end) and was reported finished. */
  const finished = useRef(false);
  const stalls = useRef(new StallWatch());
  const [quality, setQuality] = useState<Quality>(qualityRef.current);
  const [autoLevel, setAutoLevel] = useState<Quality | null>(null);
  /** A short note over the video, such as Auto lowering the quality. */
  const [notice, setNotice] = useState("");
  /** Which column of the panel gets focus: subtitles, audio or quality. */
  const [column, setColumn] = useState<"sub" | "audio" | "quality">("sub");

  const [item, setItem] = useState<ItemDetail | null>(null);
  const [prefs, setPrefs] = useState<Prefs | null>(null);
  const [start, setStart] = useState<PlaybackStart | null>(null);
  const [choice, setChoice] = useState<Choice>({ audio: "", subtitle: "" });
  const [error, setError] = useState("");
  const [controls, setControls] = useState(true);
  const [panel, setPanel] = useState(false);
  const [now, setNow] = useState(startMs);
  const [total, setTotal] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [text, setText] = useState("");
  const lastInput = useRef(Date.now());
  /** The player was left; what is still loading must not start. */
  const closed = useRef(false);
  /** The next episode at the end: counting down to it, or asking "Are you still watching?". */
  const [next, setNext] = useState<{ card: Card; ask: boolean } | null>(null);
  const [countdown, setCountdown] = useState(10);
  /** An admin's announcement over the player. */
  const [banner, setBanner] = useState<{ title: string; body?: string } | null>(null);

  // The version chosen on the title's page, else the first.
  const versionOf = (d: ItemDetail) => d.versions?.find((v) => v.id === props.versionId) ?? d.versions?.[0];
  const streams: Stream[] = (item && versionOf(item)?.files?.[0]?.streams) ?? [];

  /** The level the server is asked for: the chosen one; with Auto none (the person's default), until it steps down. */
  const asked = (): string | undefined =>
    qualityRef.current.id !== AUTO.id ? qualityRef.current.id : autoLowered.current && autoRef.current ? autoRef.current.id : undefined;

  const begin = useCallback(
    async (detail: ItemDetail, atMs: number, tracks: Choice, forceTranscode = false) => {
      const e = engine.current!;
      const previous = started.current;
      if (previous) void api.stopPlayback(previous.playId, previous.sessionId, atMs).catch(() => {});
      const version = versionOf(detail);
      const list = version?.files?.[0]?.streams ?? [];
      const quality = asked();
      let s: PlaybackStart;
      try {
        s = await api.startPlayback(detail.id, {
          versionId: version?.id,
          audioStreamId: tracks.audio || undefined,
          subtitleStreamId: tracks.subtitle || undefined,
          startMs: Math.round(atMs),
          forceTranscode: forceTranscode || undefined,
          quality,
          ...profileFor(),
        });
      } catch (err) {
        setError(`Muncher can't play this: ${(err as Error).message}`);
        return;
      }
      if (closed.current) {
        // The player was left while the server was still answering.
        void api.stopPlayback(s.playId, s.sessionId, atMs).catch(() => {});
        return;
      }
      started.current = s;
      setStart(s);
      // Auto shows the level the stream really started at, and steps down from there.
      if (qualityRef.current.id === AUTO.id) {
        const at = levelOf(s.quality) ?? (autoLowered.current ? autoRef.current : null);
        autoRef.current = at;
        setAutoLevel(at);
      }
      setChoice(tracks);
      choiceRef.current = tracks;
      cues.current = [];
      embeddedText.current = { text: "", until: 0 };
      try {
        await e.start(api.resolve(s.url), !!s.hls, atMs);
      } catch (err) {
        // A file the TV turned down after all: ask the server to convert it, once.
        if (closed.current) return;
        if (!triedConverting.current && s.method !== "transcode") {
          triedConverting.current = true;
          return begin(detail, atMs, tracks, true);
        }
        setError(`Playback stopped: ${(err as Error).message}`);
        return;
      }
      stalls.current.started(Date.now());
      setError("");
      const sub = list.find((x) => x.id === tracks.subtitle);
      if (sub && s.subtitle?.mode === "vtt" && s.subtitle.url) {
        api.text(s.subtitle.url).then((t) => { cues.current = parseVtt(t); }, () => {});
      } else if (sub && s.subtitle?.mode === "embedded") {
        const subs = list.filter((x) => x.kind === "subtitle" && !x.external);
        e.selectEmbeddedText(sub.language, subs.indexOf(sub));
      }
    },
    [api],
  );

  /** Another quality: starts again from here, and is remembered for the next film. */
  const chooseQuality = (q: Quality) => {
    const before = qualityRef.current.id;
    qualityRef.current = q;
    autoRef.current = null;
    autoLowered.current = false;
    setQuality(q);
    setAutoLevel(null);
    saveQuality(q);
    stalls.current.reset(Date.now());
    const detail = detailRef.current;
    if (detail && q.id !== before) void begin(detail, engine.current?.time() ?? 0, choiceRef.current);
  };

  /** Auto: the stream keeps stalling, so ask for less, sized by the speed the player measured. */
  const lowerAuto = () => {
    stalls.current.reset(Date.now());
    const next = lowerQuality(autoRef.current, engine.current?.measuredBps() ?? 0);
    const detail = detailRef.current;
    if (!next || !detail) return;
    autoRef.current = next;
    autoLowered.current = true;
    setAutoLevel(next);
    setNotice(`Slow connection: now ${next.label}`);
    void begin(detail, engine.current?.time() ?? 0, choiceRef.current);
  };

  // The engine, then the title, the person's preferences and the first start.
  useEffect(() => {
    const e: Engine = usesAvPlay ? new AvPlayEngine(session!.token) : new Html5Engine(videoRef.current!, session!.token);
    engine.current = e;
    closed.current = false;
    // Unless the countdown started this episode, the episodes-in-a-row count starts again.
    arrived(id);
    e.onEnded = () => void finishRef.current();
    e.onError = (m) => setError(`Playback stopped: ${m}`);
    e.onText = (t, d) => { embeddedText.current = { text: t, until: Date.now() + (d || 4000) }; };
    let live = true;
    (async () => {
      try {
        const [detail, p] = await Promise.all([api.item(id), api.prefs().catch(() => null)]);
        if (!live) return;
        detailRef.current = detail;
        prefsRef.current = p;
        setItem(detail);
        setPrefs(p);
        // A level above the ceiling for this connection plays at the ceiling (and stays saved).
        const q = withinCeiling(qualityRef.current, p);
        if (q !== qualityRef.current) {
          qualityRef.current = q;
          setQuality(q);
        }
        // Tracks chosen on the title's page, else the person's preferred ones.
        const fallback = defaultTracks(versionOf(detail)?.files?.[0]?.streams ?? [], p);
        await begin(detail, startMs, {
          audio: props.audio ?? fallback.audio,
          subtitle: props.subtitle ?? fallback.subtitle,
        });
      } catch (err) {
        if (live) setError(`Can't load this title: ${(err as Error).message}`);
      }
    })();
    return () => {
      live = false;
      closed.current = true;
      const s = started.current;
      const at = e.time();
      e.stop();
      if (s) {
        // Leaving the player: save where we are (unless it was reported finished) and end the
        // server's stream.
        // Left before the first picture, there is no place yet: the saved one stays.
        if (!finished.current && at > 0) void api.reportProgress(id, at, s.durationMs || undefined).catch(() => {});
        void api.stopPlayback(s.playId, s.sessionId, finished.current ? endOf() : at).catch(() => {});
      }
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  // Time for the controls and subtitles, progress to the server every 10 s, controls hide after 5 s.
  useEffect(() => {
    let lastReport = Date.now();
    let lastTime = startMs;
    const timer = window.setInterval(() => {
      const e = engine.current;
      if (!e) return;
      const t = e.time();
      // A jump (the person moved in the video) makes the player wait for data; that isn't a stall.
      if (Math.abs(t - lastTime) > 1500) stalls.current.started(Date.now());
      lastTime = t;
      if (qualityRef.current.id === AUTO.id && started.current && stalls.current.update(e.waiting(), Date.now())) lowerAuto();
      setNow(t);
      setTotal(e.duration() || started.current?.durationMs || 0);
      setPlaying(e.playing());
      const emb = embeddedText.current;
      setText(cues.current.length ? cueAt(cues.current, t) : emb.until > Date.now() ? emb.text : "");
      if (e.playing() && Date.now() - lastReport > 10000 && started.current && !finished.current) {
        lastReport = Date.now();
        void api.reportProgress(id, t, started.current.durationMs || undefined).catch(() => {});
      }
      if (Date.now() - lastInput.current > 5000 && e.playing()) setControls((c) => (c ? false : c));
    }, 250);
    return () => clearInterval(timer);
  }, [api, id]);

  // The person switched to another app or a TV channel, or turned the TV off: the same as Back.
  // At once (flushSync), because the TV stops the app's code as soon as it is hidden.
  useEffect(() => {
    const hidden = () => {
      if (document.hidden) flushSync(back);
    };
    document.addEventListener("visibilitychange", hidden);
    return () => document.removeEventListener("visibilitychange", hidden);
  }, [back]);

  // Announcements from the admins, while the player is open.
  useEffect(
    () =>
      openEvents(api, (ev) => {
        if (ev.event !== "announcement") return;
        try {
          const a = JSON.parse(ev.data) as { title?: string; body?: string };
          if (a.title) setBanner({ title: a.title, body: a.body || undefined });
        } catch {
          // not one we can read
        }
      }),
    [api],
  );
  useEffect(() => {
    if (!banner) return;
    const t = window.setTimeout(() => setBanner(null), ANNOUNCEMENT_MS);
    return () => clearTimeout(t);
  }, [banner]);

  /** The end of the video, for reporting it finished. */
  const endOf = () => {
    const e = engine.current;
    return e?.duration() || started.current?.durationMs || e?.time() || 0;
  };

  /**
   * The episode ended, or its credits were skipped to the end: report it finished, then offer
   * the show's next episode (a countdown, or "Are you still watching?" after a few in a row).
   * Without one, and for movies, the player closes as before.
   */
  const finish = async () => {
    if (finished.current) return;
    finished.current = true;
    const end = endOf();
    await api.reportProgress(id, end, end || undefined).catch(() => {});
    const detail = detailRef.current;
    const showId = detail?.kind === "episode" ? detail.show?.id : undefined;
    const show = showId ? await api.item(showId).catch(() => null) : null;
    const n = show?.nextUp;
    if (!n || n.id === id) {
      back();
      return;
    }
    const ask = shouldAskStillWatching(stillWatchingAfter(prefsRef.current), episodesInARow());
    if (ask) engine.current?.pause();
    setPanel(false);
    setControls(false);
    setCountdown(10);
    setNext({ card: n, ask });
  };
  const finishRef = useRef(finish);
  finishRef.current = finish;

  /** Plays the next episode in place of this one. */
  const playNext = (c: Card) => go({ name: "play", id: c.id, startMs: c.positionMs ?? 0 }, true);

  // The countdown to the next episode; at 0 it starts by itself, one more in a row.
  useEffect(() => {
    if (!next || next.ask) return;
    if (countdown <= 0) {
      advanced(next.card.id);
      playNext(next.card);
      return;
    }
    const t = window.setTimeout(() => setCountdown((c) => c - 1), 1000);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [next, countdown]);

  // Focus on the panel's first button when it comes up.
  useEffect(() => {
    if (next) requestAnimationFrame(() => restoreFocus(undefined, document.querySelector(".upnext") ?? document));
  }, [next]);

  // Notes over the video go away after 6 seconds.
  useEffect(() => {
    if (!notice) return;
    const t = window.setTimeout(() => setNotice(""), 6000);
    return () => clearTimeout(t);
  }, [notice]);

  const touch = () => {
    lastInput.current = Date.now();
    setControls(true);
  };
  const toggle = () => {
    const e = engine.current;
    if (!e) return;
    if (e.playing()) e.pause();
    else e.play();
    touch();
  };
  // Holding Left or Right (or rewind and fast forward) moves a target along the bar, faster the
  // longer the key is held, with a preview picture of that place; letting go jumps there once.
  // A short press moves by the person's skip lengths (10 seconds unless they chose others).
  const skips = skipSeconds(prefs);
  const skipBy = (seconds: number) => {
    const e = engine.current;
    if (!e) return;
    const end = Math.max(0, (e.duration() || started.current?.durationMs || Infinity) - 1000);
    e.seek(Math.min(Math.max(0, e.time() + seconds * 1000), end));
    touch();
  };
  const scrubRef = useRef<{ target: number; started: number; last: number; dir: number } | null>(null);
  const [scrub, setScrub] = useState<number | null>(null);
  const scrubStep = (dir: number, base: number, repeat: boolean) => {
    const e = engine.current;
    if (!e) return;
    const now = Date.now();
    const end = Math.max(0, (e.duration() || started.current?.durationMs || Infinity) - 1000);
    const clamp = (t: number) => Math.min(Math.max(0, t), end);
    const s = scrubRef.current;
    if (!s || s.dir !== dir) {
      scrubRef.current = { target: clamp((s ? s.target : e.time()) + dir * base), started: now, last: now, dir };
    } else {
      // Remotes repeat a held key many times a second; steps come at most every 150 ms.
      if (repeat && now - s.last < 150) return;
      const held = (now - s.started) / 1000;
      const step = held < 1 ? base : held < 2.5 ? Math.max(base, 30000) : held < 5 ? 60000 : held < 8 ? 120000 : 300000;
      s.target = clamp(s.target + dir * step);
      s.last = now;
    }
    setScrub(scrubRef.current!.target);
    touch();
  };
  const commitScrub = () => {
    const s = scrubRef.current;
    if (!s) return false;
    scrubRef.current = null;
    setScrub(null);
    engine.current?.seek(s.target);
    touch();
    return true;
  };


  const markers = start?.markers ?? [];
  const skippable = markers.find((m) => (m.kind === "intro" || m.kind === "recap") && now >= m.startMs && now < m.endMs - 1500)
    ?? markers.find((m) => m.kind === "credits" && now >= m.startMs && now < m.endMs);
  /** Skips the intro, recap or credits; credits that run to the end finish the episode. */
  const skip = () => {
    if (!skippable) return;
    const end = engine.current?.duration() || started.current?.durationMs || 0;
    if (skippable.kind === "credits" && (!end || skippable.endMs >= end - CREDITS_TO_END_MS)) void finish();
    else engine.current?.seek(skippable.endMs);
  };

  useKeys(
    useCallback(
      (code: number, e: KeyboardEvent) => {
        lastInput.current = Date.now();
        // Someone is there: the episodes-in-a-row count starts again.
        interrupted();
        const isBack = code === Keys.back || code === Keys.escape || code === Keys.backspace;
        if (next) {
          // The next-episode panel: its buttons take OK and the arrows; Back and Stop stop.
          if (isBack || code === Keys.stop) {
            back();
            return true;
          }
          return false;
        }
        if (isBack) {
          if (banner) setBanner(null);
          else if (panel) setPanel(false);
          else if (controls && playing) setControls(false);
          else back();
          return true;
        }
        if (code === Keys.playPause) { toggle(); return true; }
        if (code === Keys.play) { engine.current?.play(); return true; }
        if (code === Keys.pause) { engine.current?.pause(); touch(); return true; }
        if (code === Keys.stop) { back(); return true; }
        if (code === Keys.fastForward) { scrubStep(1, skips.forward * 1000, e.repeat); return true; }
        if (code === Keys.rewind) { scrubStep(-1, skips.back * 1000, e.repeat); return true; }
        if (panel) return false;
        if (!controls) {
          // The first press shows the controls; OK skips the intro when that is offered.
          if (code === Keys.enter) {
            if (skippable) skip();
            else engine.current?.pause();
          }
          if (code === Keys.left) { scrubStep(-1, skips.back * 1000, e.repeat); return true; }
          if (code === Keys.right) { scrubStep(1, skips.forward * 1000, e.repeat); return true; }
          touch();
          return true;
        }
        const onSeek = (document.activeElement as HTMLElement | null)?.classList.contains("seek");
        if (onSeek && code === Keys.left) { scrubStep(-1, skips.back * 1000, e.repeat); return true; }
        if (onSeek && code === Keys.right) { scrubStep(1, skips.forward * 1000, e.repeat); return true; }
        if (code === Keys.enter && commitScrub()) return true;
        if (onSeek && code === Keys.enter) { toggle(); return true; }
        return false;
      },
      // eslint-disable-next-line react-hooks/exhaustive-deps
      [panel, controls, playing, skippable, back, next, banner, skips.back, skips.forward],
    ),
  );
  useKeyUp(
    useCallback((code: number) => {
      if (code === Keys.left || code === Keys.right || code === Keys.fastForward || code === Keys.rewind) return commitScrub();
      return false;
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []),
  );

  // Focus: the progress line when the controls appear, the panel's first entry when it opens.
  useEffect(() => {
    if (panel) requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-trap]") ?? document));
    else if (controls) requestAnimationFrame(() => focusEl(document.querySelector<HTMLElement>(".player .seek")));
  }, [controls, panel]);

  const style = prefs?.subtitleStyle ?? prefs?.serverSubtitleStyle;
  const sub = streams.find((s) => s.id === choice.subtitle);
  const shown = scrub ?? now;
  const fraction = total > 0 ? Math.min(1, shown / total) : 0;
  const how = start?.method === "direct" ? "Plays as it is" : start?.method === "remux" ? "Plays as it is, repackaged" : start?.method === "transcode" ? "Converted by Muncher" : "";

  return (
    // A click or touch (in a browser) counts like a key: someone is there.
    <div className="player" onMouseDown={interrupted} onTouchStart={interrupted}>
      {usesAvPlay ? <object type="application/avplayer" /> : <video ref={videoRef} />}
      {text && (
        <div className="subtitles" style={{ ...subtitleCss(style, 1080), bottom: controls ? "30%" : subtitleCss(style, 1080).bottom }}>
          <span style={{ background: subtitleCss(style, 1080).background }}>{text}</span>
        </div>
      )}
      {error ? (
        <div className="center-msg" data-main="">
          <p className="body">{error}</p>
          <div className="btn large" data-focus="" data-default="" tabIndex={-1} onClick={back} ref={(el) => { if (el) focusEl(el); }}>
            Back
          </div>
        </div>
      ) : (
        controls && (
          <>
            <div className="shade" />
            <div className="top">
              <div>
                {item?.kind === "episode" && <div className="meta">Season {item.parentIndexNumber}, episode {item.indexNumber}</div>}
                <h1 className="page-heading" style={{ fontSize: 48 }}>{item?.title}</h1>
              </div>
              <div className="how">{how}</div>
            </div>
            <div className="bottom" data-main="">
              {scrub !== null && start?.trickplay && <Thumb tp={start.trickplay} at={scrub} fraction={fraction} />}
              <div className="seek" data-focus="" tabIndex={-1}>
                <div className="track">
                  <div className="done" style={{ width: `${fraction * 100}%` }} />
                  {total > 0 &&
                    markers
                      .filter((m) => m.kind === "intro")
                      .map((m) => <div key={m.startMs} className="intro" style={{ left: `${(m.startMs / total) * 100}%`, width: `${((m.endMs - m.startMs) / total) * 100}%` }} />)}
                  <div className="knob" style={{ left: `${fraction * 100}%` }} />
                </div>
              </div>
              <div className="times">
                <span>{clock(shown)}</span>
                {total > 0 && <span>{duration(Math.max(0, total - shown))} left</span>}
              </div>
              <div>
                <div className="btn" data-focus="" data-key="skip-back" tabIndex={-1} onClick={() => skipBy(-skips.back)}>
                  −{skips.back} s
                </div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={toggle}>
                  {playing ? "Pause" : <><PlayIcon />Play</>}
                </div>
                <div className="btn" data-focus="" data-key="skip-forward" tabIndex={-1} onClick={() => skipBy(skips.forward)}>
                  +{skips.forward} s
                </div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={() => { setColumn("sub"); setPanel(true); }}>
                  Subtitles: {sub ? trackLabel(sub) : "Off"}
                </div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={() => { setColumn("audio"); setPanel(true); }}>
                  Audio
                </div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={() => { setColumn("quality"); setPanel(true); }}>
                  Quality: {qualityLabel(quality, autoLevel)}
                </div>
              </div>
            </div>
          </>
        )
      )}
      {skippable && !panel && !error && !next && (
        <div className={`skip${controls ? "" : " low"}`}>
          <div className="btn large" data-focus="" tabIndex={-1} onClick={() => { skip(); touch(); }}>
            {skippable.kind === "credits" ? "Skip credits" : skippable.kind === "recap" ? "Skip recap" : "Skip intro"}
          </div>
        </div>
      )}
      {notice && <div className={`notice${banner ? " below" : ""}`}>{notice}</div>}
      {banner && (
        <div className="announcement">
          <div className="text">
            <b>{banner.title}</b>
            {banner.body && <p>{banner.body}</p>}
          </div>
          <div className="btn" data-focus="" tabIndex={-1} onClick={() => setBanner(null)}>
            Close
          </div>
        </div>
      )}
      {next && !error && (
        <div className="upnext" data-trap="">
          {next.ask ? (
            <>
              <h2>Are you still watching?</h2>
              <p className="line">Up next: {nextLabel(next.card)}</p>
            </>
          ) : (
            <>
              <h2>Up next: {nextLabel(next.card)}</h2>
              <p className="line">Plays in {Math.max(0, countdown)} s</p>
            </>
          )}
          <div>
            <div className="btn" data-focus="" data-default="" tabIndex={-1} onClick={() => playNext(next.card)}>
              {next.ask ? "Yes, keep playing" : <><PlayIcon />Play now</>}
            </div>
            <div className="btn" data-focus="" tabIndex={-1} onClick={back}>
              Stop
            </div>
          </div>
        </div>
      )}
      {panel && item && (
        <Tracks
          streams={streams}
          choice={choice}
          offered={offeredQualities(prefs)}
          quality={quality}
          autoLevel={autoLevel}
          column={column}
          onChoose={(c) => {
            setPanel(false);
            if (c.audio !== choice.audio || c.subtitle !== choice.subtitle) void begin(item, engine.current?.time() ?? 0, c);
          }}
          onQuality={(q) => {
            setPanel(false);
            chooseQuality(q);
          }}
        />
      )}
    </div>
  );
}

/**
 * Subtitles and audio from the file's tracks, and the picture quality; choosing one restarts at
 * the same place. Focus starts on the chosen entry of `column`.
 */
function Tracks(props: {
  streams: Stream[];
  choice: Choice;
  /** Auto and the levels within the ceiling for this connection. */
  offered: Quality[];
  quality: Quality;
  autoLevel: Quality | null;
  column: "sub" | "audio" | "quality";
  onChoose: (c: Choice) => void;
  onQuality: (q: Quality) => void;
}) {
  const { streams, choice, column, onChoose } = props;
  const subs = streams.filter((s) => s.kind === "subtitle");
  const audios = streams.filter((s) => s.kind === "audio");
  const audioChosen = (a: Stream) => a.id === choice.audio || (!choice.audio && (a.default || (!audios.some((x) => x.default) && a === audios[0])));
  const opt = (key: string, label: string, chosen: boolean, onClick: () => void, isDefault = false) => (
    <div key={key} className={`opt${chosen ? " chosen" : ""}`} data-focus="" data-default={isDefault ? "" : undefined} tabIndex={-1} onClick={onClick}>
      {label}
      {chosen && <span>✓</span>}
    </div>
  );
  return (
    <div className="tracks" data-trap="">
      <div className="col">
        <h2>Subtitles</h2>
        {opt("off", "Off", !choice.subtitle, () => onChoose({ ...choice, subtitle: "" }), column === "sub" && !choice.subtitle)}
        {subs.map((s) => opt(s.id, trackLabel(s), s.id === choice.subtitle, () => onChoose({ ...choice, subtitle: s.id }), column === "sub" && s.id === choice.subtitle))}
      </div>
      <div className="col">
        <h2>Audio</h2>
        {audios.map((a) => opt(a.id, trackLabel(a), audioChosen(a), () => onChoose({ ...choice, audio: a.id }), column === "audio" && audioChosen(a)))}
      </div>
      <div className="col">
        <h2>Quality</h2>
        {props.offered.map((q) => opt(q.id, qualityLabel(q, props.autoLevel), q.id === props.quality.id, () => props.onQuality(q), column === "quality" && q.id === props.quality.id))}
      </div>
    </div>
  );
}

/** The seek thumbnail for a place in the video, cut out of the server's thumbnail sheet. */
function Thumb({ tp, at, fraction }: { tp: Trickplay; at: number; fraction: number }) {
  const { api } = useApp();
  const idx = Math.min(tp.count - 1, Math.max(0, Math.floor(at / tp.intervalMs)));
  const per = tp.cols * tp.rows;
  const sheet = Math.floor(idx / per);
  const inSheet = idx % per;
  const src = useImage(api.resolve(tp.url.replace("{n}", String(sheet))), api.token);
  const scale = 384 / tp.width; // 384 × 216 for 16:9 pictures
  const w = tp.width * scale;
  const h = tp.height * scale;
  const track = 1648; // the bar's width: 1920 less 136 on each side
  const left = Math.min(Math.max(fraction * track - w / 2, 0), track - w);
  return (
    <div className="thumb" style={{ left, width: w, height: h }}>
      {src && (
        <div
          style={{
            width: w,
            height: h,
            backgroundImage: `url("${src}")`,
            backgroundSize: `${tp.cols * w}px ${tp.rows * h}px`,
            backgroundPosition: `-${(inSheet % tp.cols) * w}px -${Math.floor(inSheet / tp.cols) * h}px`,
          }}
        />
      )}
      <span>{clock(at)}</span>
    </div>
  );
}
