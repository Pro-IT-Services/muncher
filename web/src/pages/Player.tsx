import { useCallback, useEffect, useMemo, useRef, useState, type PointerEvent as RPointerEvent } from "react";
import { ArrowClockwiseIcon, ArrowCounterClockwiseIcon, ArrowLeftIcon, CornersOutIcon, GearSixIcon, PauseIcon, PlayIcon, ScreencastIcon, SpeakerHighIcon, SpeakerSlashIcon } from "@phosphor-icons/react";
import type HlsType from "hls.js";
import { api, ApiError, type Card, type ItemDetail, type MediaFile, type MediaStream, type SystemInfo } from "../api";
import { loadCast, loadMedia, pickDevice, remote, type CastStart } from "../cast";
import { browserProfile, preferNativeHLS } from "../capabilities";
import { N_, t } from "../i18n";
import { reasonName } from "../format";
import { clock, displayTitle, episodeCode } from "../media";
import { pauseMusic } from "../music";
import { navigate, useLocation } from "../router";
import { TogetherBar, useTogether } from "./Together";
import { DEFAULT_SUBTITLE_STYLE, textCSS, type SubtitleStyle } from "../subtitleStyle";
import { hasNativeFullscreen, setNativeFullscreen } from "../nativeApp";
import { audioFormatName } from "../audioFormat";
import { QUALITIES, qualityIndex } from "../quality";
import { AnnouncementBanner } from "./NotifyPrefs";

const REPORT_EVERY_MS = 10_000;

type SegmentKind = "intro" | "credits" | "recap" | "preview";
type Marker = { kind: SegmentKind; startMs: number; endMs: number; source: string; confidence?: number };
/** What the player does in a segment: skip it, offer a button, nothing. */
type SkipAction = "auto" | "ask" | "off";
const SEGMENT_KINDS: SegmentKind[] = ["intro", "recap", "credits", "preview"];
const SEGMENT_NAME: Record<SegmentKind, string> = { intro: N_("Intro"), recap: N_("Recap"), credits: N_("End credits"), preview: N_("Preview") };
const SKIP_LABEL: Record<SegmentKind, string> = {
  intro: N_("Skip intro"),
  recap: N_("Skip recap"),
  credits: N_("Skip credits"),
  preview: N_("Skip preview"),
};
const SKIPPED: Record<SegmentKind, string> = {
  intro: N_("Intro skipped"),
  recap: N_("Recap skipped"),
  credits: N_("Credits skipped"),
  preview: N_("Preview skipped"),
};
/** Detected segments are skipped by themselves only when detection is this sure. */
const AUTO_SKIP_CONFIDENCE = 0.75;
/** Credits that end this close to the end run to it: skipping them ends the video. */
const CREDITS_TO_END_MS = 10_000;

function segmentSource(m: Marker): string {
  if (m.source === "manual") return t("set by hand");
  if (m.source === "chapter") return t("from chapters");
  return t("found, {n} % sure", { n: Math.round((m.confidence ?? 1) * 100) });
}
type Trickplay = { width: number; height: number; intervalMs: number; cols: number; rows: number; count: number; url: string };
type Started = {
  playId: string;
  sessionId?: string;
  method: "direct" | "remux" | "transcode";
  reasons: string[];
  backend: string;
  url: string;
  hls: boolean;
  durationMs: number;
  video?: { width: number; height: number; bitrate: number; toneMap: boolean };
  subtitle?: { id: string; mode: "vtt" | "embedded" | "burn"; url?: string; assUrl?: string; fontsUrl?: string };
  markers: Marker[];
  trickplay?: Trickplay;
};

/** Episodes started by themselves in a row, with no key or touch since. A
 *  page-level count: the player is left and entered at every episode. */
let autoplayRun = 0;
/** The episode the last countdown started; any other way in starts the count again. */
let autoplayTarget = "";

function methodLabel(s: Started): string {
  const why = s.reasons.map(reasonName).join(", ");
  switch (s.method) {
    case "direct":
      return t("Direct play");
    case "remux":
      return t("Direct stream ({reasons})", { reasons: why });
    default:
      return s.backend && s.backend !== "software"
        ? t("Converting on {backend} ({reasons})", { backend: s.backend.toUpperCase(), reasons: why })
        : t("Converting ({reasons})", { reasons: why });
  }
}

type Prefs = {
  audioLanguage: string;
  subtitleLanguage: string;
  subtitleMode: "off" | "forced" | "always";
  subtitleStyle?: SubtitleStyle | null;
  serverSubtitleStyle?: SubtitleStyle;
  segmentSkip?: Partial<Record<SegmentKind, SkipAction>>;
  stillWatchingAfter?: number;
  skipBackSeconds?: number;
  skipForwardSeconds?: number;
  defaultQualityHome?: string;
  defaultQualityAway?: string;
  maxQualityHome?: string;
  maxQualityAway?: string;
  homeNetwork?: boolean;
};

/** "+0.3" or "-1.5": a subtitle delay in seconds (later is positive). */
const delayText = (d: number) =>
  new Intl.NumberFormat(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1, signDisplay: "exceptZero" }).format(d);

const sameLang = (a?: string, b?: string) => !!a && !!b && (a === b || a.slice(0, 2) === b.slice(0, 2));

/** Audio in the preferred language (else the file's default); subtitles
 *  off, forced only, or always, preferring the subtitle language. */
function defaultTracks(streams: MediaStream[], p: Prefs | null): { audio: string; subtitle: string } {
  const audios = streams.filter((s) => s.kind === "audio");
  const subs = streams.filter((s) => s.kind === "subtitle");
  const audio = p?.audioLanguage ? (audios.find((a) => sameLang(a.language, p.audioLanguage))?.id ?? "") : "";
  const mode = p?.subtitleMode ?? "forced";
  let subtitle = "";
  if (mode === "always") {
    const pick = subs.filter((s) => !s.forced);
    subtitle = (p?.subtitleLanguage ? pick.find((s) => sameLang(s.language, p.subtitleLanguage)) : pick[0])?.id ?? "";
  }
  if (!subtitle && mode !== "off") {
    const forced = subs.filter((s) => s.forced);
    const audioLang = audios.find((a) => a.id === audio)?.language ?? (audios.find((a) => a.default) ?? audios[0])?.language;
    subtitle = (forced.find((s) => sameLang(s.language, audioLang)) ?? forced[0])?.id ?? "";
  }
  return { audio, subtitle };
}

function back(item: ItemDetail | null) {
  if (history.length > 1) history.back();
  else navigate(item ? `/item/${item.id}` : "/");
}

function streamLabel(s: MediaStream): string {
  const lang = s.language ? s.language.toUpperCase() : "";
  if (s.kind === "audio") {
    const ch = s.channelLayout || (s.channels ? t("{n} ch", { n: s.channels }) : "");
    return [lang || t("Audio"), audioFormatName(s.audioFormat) || s.codec.toUpperCase(), ch, s.title].filter(Boolean).join(" · ");
  }
  const pic = !s.webVtt && /pgs|dvd|dvb|xsub/.test(s.codec) ? t("burned in") : "";
  return [lang || t("Subtitles"), s.title, s.forced ? t("forced") : "", s.external ? t("external") : "", pic].filter(Boolean).join(" · ");
}

export function Player({ itemId, isAdmin = false }: { itemId: string; isAdmin?: boolean }) {
  const { search } = useLocation();
  const params = useMemo(() => new URLSearchParams(search), [search]);
  const videoRef = useRef<HTMLVideoElement>(null);
  const hlsRef = useRef<HlsType | null>(null);
  const [item, setItem] = useState<ItemDetail | null>(null);
  const [error, setError] = useState("");
  const [part, setPart] = useState(0);
  const [started, setStarted] = useState<Started | null>(null);
  const [audioId, setAudioId] = useState("");
  const [subId, setSubId] = useState("");
  const [quality, setQuality] = useState(0);
  const [upNext, setUpNext] = useState<Card | null>(null);
  // "Are you still watching?": the next episode, held until the person answers.
  const [stillWatching, setStillWatching] = useState<Card | null>(null);
  const [countdown, setCountdown] = useState(10);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [paused, setPaused] = useState(true);
  const [buffering, setBuffering] = useState(true);
  const [menu, setMenu] = useState(false);
  const [idle, setIdle] = useState(false);
  const [hover, setHover] = useState<{ x: number; t: number } | null>(null);
  const [muted, setMuted] = useState(false);
  const [gen, setGen] = useState(0); // bumped to start the stream again
  const startAt = useRef(0); // seconds into the current part
  const lastReport = useRef(0);
  const finished = useRef(false);
  const retried = useRef(false);
  const current = useRef<Started | null>(null);

  const prefs = useRef<Prefs | null>(null);
  const nativeFullscreen = useRef(false);
  // Leaving the player ends the app's full screen.
  useEffect(
    () => () => {
      if (nativeFullscreen.current) setNativeFullscreen(false);
    },
    [],
  );
  const [subStyle, setSubStyle] = useState<SubtitleStyle>(DEFAULT_SUBTITLE_STYLE);
  useEffect(pauseMusic, []); // a video stops the music
  useEffect(() => {
    // Preferences first, so the first stream already has the right tracks.
    Promise.all([api.get<ItemDetail>(`/api/v1/items/${itemId}`), api.get<Prefs>("/api/v1/me/prefs").catch(() => null)])
      .then(([it, p]) => {
        prefs.current = p;
        // The person's default quality for this connection, never above the ceiling.
        const home = p?.homeNetwork ?? true;
        setQuality(Math.max(qualityIndex(home ? p?.defaultQualityHome : p?.defaultQualityAway), qualityIndex(home ? p?.maxQualityHome : p?.maxQualityAway)));
        setSubStyle(p?.subtitleStyle ?? p?.serverSubtitleStyle ?? DEFAULT_SUBTITLE_STYLE);
        setItem(it);
      })
      .catch((e) => setError(String(e.message ?? e)));
  }, [itemId]);

  const version = useMemo(() => {
    if (!item?.versions?.length) return undefined;
    return item.versions.find((v) => v.id === params.get("v")) ?? item.versions[0];
  }, [item, params]);
  const parts: MediaFile[] = useMemo(() => (version?.files ?? []).filter((f) => !f.missing), [version]);
  const offsets = useMemo(() => {
    const o: number[] = [];
    let acc = 0;
    for (const f of parts) {
      o.push(acc);
      acc += f.durationMs ?? 0;
    }
    return o;
  }, [parts]);
  const totalMs = version?.durationMs ?? item?.runtimeMs ?? 0;
  const file = parts[part];

  // Where to start: the resume point unless ?t=0.
  useEffect(() => {
    if (!item || parts.length === 0) return;
    const start = params.get("t") === "0" ? 0 : item.userData.positionMs;
    let p = 0;
    for (let i = 0; i < parts.length; i++) if (start >= offsets[i]) p = i;
    setPart(p);
    startAt.current = (start - offsets[p]) / 1000;
    // Default tracks from the viewer's preferences.
    const { audio, subtitle } = defaultTracks(parts[p].streams, prefs.current);
    setAudioId(audio);
    setSubId(subtitle);
  }, [item, parts, offsets, params]);

  const position = useCallback(() => {
    const v = videoRef.current;
    return v ? Math.round(offsets[part] + v.currentTime * 1000) : 0;
  }, [offsets, part]);

  // Watching together: moves within the current part follow the group.
  const seekTo = useCallback(
    (ms: number) => {
      const v = videoRef.current;
      const local = (ms - offsets[part]) / 1000;
      if (v && local >= 0) v.currentTime = Math.min(local, v.duration || local);
    },
    [offsets, part],
  );
  // Casting to a Chromecast, when the server allows it and the browser can.
  const [castBase, setCastBase] = useState("");
  const [casting, setCasting] = useState<{ device: string; start: CastStart } | null>(null);
  const [remoteState, setRemoteState] = useState({ time: 0, paused: false });
  const [castError, setCastError] = useState("");
  useEffect(() => {
    api
      .get<SystemInfo>("/api/v1/system/info")
      .then(async (info) => {
        if (info.cast && (await loadCast())) setCastBase(info.castAddress || window.location.origin);
      })
      .catch(() => undefined);
  }, []);

  const together = useTogether({
    itemId,
    initialGroup: params.get("together") ?? "",
    videoRef,
    position,
    seekTo,
    ready: !!item && !!file,
  });

  const report = useCallback(
    (pos: number, beacon = false) => {
      if (!item || pos <= 0) return;
      lastReport.current = Date.now();
      const body = { positionMs: pos, durationMs: totalMs };
      const url = `/api/v1/items/${item.id}/progress`;
      if (beacon && navigator.sendBeacon) navigator.sendBeacon(url, new Blob([JSON.stringify(body)], { type: "application/json" }));
      else void api.post(url, body).catch(() => undefined);
    },
    [item, totalMs],
  );

  const stopStream = useCallback((s: Started | null, posMs: number, beacon = false) => {
    if (!s) return;
    const body = { playId: s.playId, sessionId: s.sessionId ?? "", positionMs: posMs };
    if (beacon && navigator.sendBeacon) navigator.sendBeacon("/api/v1/playback/stop", new Blob([JSON.stringify(body)], { type: "application/json" }));
    else void api.post("/api/v1/playback/stop", body).catch(() => undefined);
  }, []);

  // Ask the server how to play, then attach the stream. Runs again when the
  // part, audio track, subtitle or quality changes, from where we are.
  useEffect(() => {
    if (!item || !version || !file) return;
    let cancelled = false;
    const q = QUALITIES[quality];
    const startMs = Math.max(0, Math.round(startAt.current * 1000));
    setBuffering(true);
    api
      .post<Started>(`/api/v1/items/${item.id}/playback`, {
        versionId: version.id,
        fileId: file.id,
        audioStreamId: audioId,
        subtitleStreamId: subId,
        startMs,
        profile: browserProfile(),
        quality: q.id,
      })
      .then(async (s) => {
        if (cancelled) {
          stopStream(s, startMs);
          return;
        }
        current.current = s;
        setStarted(s);
        const v = videoRef.current!;
        hlsRef.current?.destroy();
        hlsRef.current = null;
        if (!s.hls || preferNativeHLS()) {
          v.src = s.url;
          v.addEventListener("loadedmetadata", () => {
            if (startAt.current > 0) v.currentTime = startAt.current;
          }, { once: true });
        } else {
          const { default: Hls } = await import("hls.js");
          if (cancelled) return;
          const hls = new Hls({ startPosition: startAt.current, maxBufferLength: 60, backBufferLength: 60, fragLoadingMaxRetry: 4 });
          hls.on(Hls.Events.ERROR, (_e, data) => {
            if (!data.fatal) return;
            const status = data.response?.code;
            // The server forgot an idle session: start again from here.
            if (status === 404 && !retried.current) {
              retried.current = true;
              startAt.current = v.currentTime;
              setStarted(null);
              setGen((n) => n + 1);
              return;
            }
            setError(t("Playback failed ({details}).", { details: data.details }));
          });
          hls.loadSource(s.url);
          hls.attachMedia(v);
          hlsRef.current = hls;
        }
        void v.play().catch(() => setPaused(true));
      })
      .catch((e) => {
        if (cancelled) return;
        if (e instanceof ApiError && e.code === "busy") setError(t("The server is busy converting other videos. Try again in a minute, or pick “Original” quality."));
        else setError(String(e.message ?? e));
      });
    return () => {
      cancelled = true;
      const v = videoRef.current;
      const pos = v ? Math.round(offsets[part] + v.currentTime * 1000) : 0;
      stopStream(current.current, pos);
      current.current = null;
      hlsRef.current?.destroy();
      hlsRef.current = null;
    };
  }, [item, version, file, audioId, subId, quality, gen, offsets, part, stopStream]);

  async function startCast() {
    if (!item || !version || !file) return;
    setCastError("");
    const device = await pickDevice();
    if (!device) return;
    const pos = position();
    try {
      const s = await api.post<CastStart>(`/api/v1/items/${item.id}/cast`, {
        versionId: version.id,
        fileId: file.id,
        audioStreamId: audioId,
        subtitleStreamId: subId,
        startMs: Math.max(0, pos - offsets[part]),
      });
      await loadMedia(castBase, s, displayTitle(item.title), Math.max(0, (pos - offsets[part]) / 1000));
      videoRef.current?.pause();
      setCasting({ device, start: s });
    } catch (e) {
      setCastError(e instanceof Error ? e.message : String(e));
    }
  }

  // While casting: follow the Chromecast, save progress, and come back here
  // where it left off when casting ends.
  useEffect(() => {
    if (!casting) return;
    const r = remote();
    let last = 0;
    let lastTime = 0;
    const off = r.onChange(() => {
      if (r.player.isConnected) {
        lastTime = r.player.currentTime;
        setRemoteState({ time: r.player.currentTime, paused: r.player.isPaused });
        if (Date.now() - last > REPORT_EVERY_MS && lastTime > 0) {
          last = Date.now();
          report(Math.round(offsets[part] + lastTime * 1000));
        }
        return;
      }
      const posMs = Math.round(offsets[part] + lastTime * 1000);
      const s = casting.start;
      void api.post("/api/v1/playback/stop", { playId: s.playId, sessionId: s.sessionId ?? "", positionMs: posMs }).catch(() => undefined);
      if (lastTime > 0) {
        report(posMs);
        seekTo(posMs);
      }
      setCasting(null);
    });
    return off;
  }, [casting, offsets, part, report, seekTo]);

  // Leaving the page or closing the tab.
  useEffect(() => {
    const onHide = () => {
      if (!finished.current) report(position(), true);
      stopStream(current.current, position(), true);
      current.current = null;
    };
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      if (!finished.current) report(position());
    };
  }, [report, position, stopStream]);

  // Up-next countdown.
  useEffect(() => {
    if (!upNext) return;
    if (countdown <= 0) {
      // Nobody pressed anything: this episode starts by itself.
      autoplayRun++;
      autoplayTarget = upNext.id;
      navigate(`/play/${upNext.id}`, true);
      return;
    }
    const timer = setTimeout(() => setCountdown((c) => c - 1), 1000);
    return () => clearTimeout(timer);
  }, [upNext, countdown]);

  // A key press or touch means someone is there: the episodes-in-a-row count
  // starts again. Arriving any way but the countdown does too.
  useEffect(() => {
    if (autoplayTarget !== itemId) autoplayRun = 0;
    const reset = () => {
      autoplayRun = 0;
    };
    const events = ["keydown", "pointerdown", "touchstart", "wheel"] as const;
    events.forEach((e) => window.addEventListener(e, reset, { passive: true }));
    return () => events.forEach((e) => window.removeEventListener(e, reset));
  }, [itemId]);

  // Levels above the admin's ceiling for this connection are not offered (the
  // server holds the ceiling anyway).
  const ceilingIndex = qualityIndex(prefs.current?.homeNetwork === false ? prefs.current.maxQualityAway : prefs.current?.maxQualityHome);

  // Skip lengths, per person (5 to 60 s).
  const skipBack = () => prefs.current?.skipBackSeconds ?? 10;
  const skipForward = () => prefs.current?.skipForwardSeconds ?? 10;
  function skipBy(seconds: number) {
    const v = videoRef.current;
    if (v) v.currentTime = Math.min(v.duration || Infinity, Math.max(0, v.currentTime + seconds));
  }

  // Controls fade out while watching.
  const idleTimer = useRef<number>(0);
  const wake = useCallback(() => {
    setIdle(false);
    window.clearTimeout(idleTimer.current);
    idleTimer.current = window.setTimeout(() => setIdle(true), 3000);
  }, []);
  useEffect(() => () => window.clearTimeout(idleTimer.current), []);


  async function onEnded() {
    if (part + 1 < parts.length) {
      startAt.current = 0;
      setPart(part + 1);
      return;
    }
    await finish();
  }

  /** Marks the title watched and moves on: the end, or credits skipped. */
  async function finish() {
    if (finished.current) return;
    finished.current = true;
    const end = totalMs || position();
    await api.post(`/api/v1/items/${item!.id}/progress`, { positionMs: end, durationMs: end }).catch(() => undefined);
    await goNext();
  }

  async function goNext() {
    if (item?.kind === "episode" && item.show) {
      const show = await api.get<ItemDetail>(`/api/v1/items/${item.show.id}`).catch(() => null);
      if (show?.nextUp && show.nextUp.id !== item.id) {
        // After N episodes in a row with no input, ask instead of counting down.
        const limit = prefs.current?.stillWatchingAfter ?? 3;
        if (limit > 0 && autoplayRun + 1 >= limit) {
          videoRef.current?.pause();
          setStillWatching(show.nextUp);
          return;
        }
        setCountdown(10);
        setUpNext(show.nextUp);
        return;
      }
    }
    back(item);
  }

  function onVideoError() {
    const v = videoRef.current;
    if (hlsRef.current) return; // hls.js reports its own errors
    const code = v?.error?.code;
    if ((code === 3 || code === 4) && started?.method === "direct") {
      // The browser said it could play this but could not: convert instead.
      startAt.current = v?.currentTime ?? startAt.current;
      setQuality((q) => (q === 0 ? Math.max(1, ceilingIndex) : q));
      return;
    }
    setError(t("Playback failed. The file may have been moved or the server is unreachable."));
  }

  async function toggleFullscreen() {
    // Inside the Jellyfin phone app: the app's own full screen (its web
    // view has none).
    if (hasNativeFullscreen()) {
      nativeFullscreen.current = !nativeFullscreen.current;
      setNativeFullscreen(nativeFullscreen.current);
      return;
    }
    const el = document.querySelector(".player");
    if (document.fullscreenElement) await document.exitFullscreen().catch(() => undefined);
    else if (el?.requestFullscreen) await el.requestFullscreen().catch(() => undefined);
    else {
      // iPhone Safari: only the video itself goes full screen.
      const v = videoRef.current as (HTMLVideoElement & { webkitEnterFullscreen?: () => void }) | null;
      v?.webkitEnterFullscreen?.();
    }
  }

  function changeTrack(kind: "audio" | "sub" | "quality", value: string | number) {
    startAt.current = videoRef.current?.currentTime ?? startAt.current;
    retried.current = false;
    if (kind === "audio") setAudioId(String(value));
    else if (kind === "sub") setSubId(String(value));
    else setQuality(Number(value));
  }

  // Subtitle timing (seconds; later is positive), remembered per file and
  // track, and showing or hiding them without restarting the stream.
  const [delay, setDelay] = useState(0);
  const [subsHidden, setSubsHidden] = useState(false);
  const [flash, setFlash] = useState("");
  const flashTimer = useRef(0);
  const delayRef = useRef(0);
  delayRef.current = delay;
  const delayKey = file && subId ? `muncher.subDelay.${file.id}.${subId}` : "";
  useEffect(() => {
    setDelay(delayKey ? Number(localStorage.getItem(delayKey)) || 0 : 0);
  }, [delayKey]);
  const say = useCallback((text: string) => {
    setFlash(text);
    window.clearTimeout(flashTimer.current);
    flashTimer.current = window.setTimeout(() => setFlash(""), 1500);
  }, []);
  useEffect(() => () => window.clearTimeout(flashTimer.current), []);
  const changeDelay = useCallback(
    (to: number) => {
      const d = Math.round(Math.max(-600, Math.min(600, to)) * 10) / 10;
      delayRef.current = d; // presses faster than the screen updates add up
      setDelay(d);
      if (delayKey) {
        if (d === 0) localStorage.removeItem(delayKey);
        else localStorage.setItem(delayKey, String(d));
      }
      say(t("Subtitles: {delay} s", { delay: delayText(d) }));
    },
    [delayKey, say],
  );
  // Plain (WebVTT) subtitles: the browser reads and times the cues (kept
  // hidden: browsers cannot be told reliably where to put them), shifted by
  // the delay; Muncher draws the current ones over the picture, at the
  // chosen height and in the chosen look.
  const trackRef = useRef<HTMLTrackElement>(null);
  const cueBox = useRef<HTMLDivElement>(null);
  const cueBase = useRef(new WeakMap<TextTrackCue, { start: number; end: number }>());
  const drawCues = useCallback(() => {
    const box = cueBox.current;
    const track = trackRef.current?.track;
    if (!box) return;
    box.replaceChildren();
    if (!track?.activeCues) return;
    const cues = (Array.from(track.activeCues) as VTTCue[]).sort((a, b) => a.startTime - b.startTime);
    for (const c of cues) {
      const line = document.createElement("div");
      const text = document.createElement("span");
      // The cue's own markup (italics, bold), as the browser parsed it: no
      // HTML from the file reaches the page.
      text.append(c.getCueAsHTML());
      line.append(text);
      box.append(line);
    }
  }, []);
  const applyCues = useCallback(() => {
    const track = trackRef.current?.track;
    if (!track) return;
    track.mode = "hidden";
    for (const c of Array.from(track.cues ?? [])) {
      let b = cueBase.current.get(c);
      if (!b) {
        b = { start: c.startTime, end: c.endTime };
        cueBase.current.set(c, b);
      }
      c.startTime = Math.max(0, b.start + delay);
      c.endTime = Math.max(0, b.end + delay);
    }
    drawCues();
  }, [delay, drawCues]);
  // Where the picture lies inside the player (black bars left out).
  const [picture, setPicture] = useState({ x: 0, y: 0, w: 0, h: 0, ch: 0, bar: 0 });
  useEffect(() => {
    const v = videoRef.current;
    if (!v) return;
    const measure = () => {
      const cw = v.clientWidth;
      const ch = v.clientHeight;
      const ratio = v.videoWidth && v.videoHeight ? v.videoWidth / v.videoHeight : cw / (ch || 1);
      const w = Math.min(cw, ch * ratio);
      const h = w / ratio;
      // The control bar's height: subtitles move above it while it shows.
      const bar = (v.parentElement?.querySelector(".controls") as HTMLElement | null)?.offsetHeight ?? 0;
      setPicture({ x: v.offsetLeft + (cw - w) / 2, y: v.offsetTop + (ch - h) / 2, w, h, ch, bar });
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(v);
    v.addEventListener("loadedmetadata", measure);
    return () => {
      ro.disconnect();
      v.removeEventListener("loadedmetadata", measure);
    };
  }, [item]);

  // Styled subtitles (ASS: anime signs, positions, karaoke, the file's own
  // fonts) are drawn by libass over the video; plain WebVTT when that fails.
  const assCanvas = useRef<HTMLCanvasElement>(null);
  const assRenderer = useRef<{ timeOffset: number; resize(force?: boolean): Promise<void> } | null>(null);
  const [assFailed, setAssFailed] = useState("");
  const sub = started?.subtitle;
  const assUrl = sub?.mode === "vtt" && sub.assUrl && assFailed !== sub.assUrl ? sub.assUrl : "";
  const fontsUrl = sub?.fontsUrl ?? "";
  const playId = started?.playId ?? "";
  useEffect(() => {
    const video = videoRef.current;
    const canvas = assCanvas.current;
    if (!assUrl || !video || !canvas) return;
    let gone = false;
    let renderer: { destroy(): Promise<void> } | null = null;
    (async () => {
      try {
        const [{ default: JASSUB }, fonts] = await Promise.all([
          import("jassub"),
          fontsUrl ? api.get<{ fonts: string[] }>(fontsUrl).then((r) => r.fonts).catch(() => []) : Promise.resolve([]),
        ]);
        if (gone) return;
        // Fonts come only from the file and the built-in default: never
        // looked up on the viewer's computer or online.
        const r = new JASSUB({ video, canvas, subUrl: assUrl, fonts, queryFonts: false, timeOffset: -delayRef.current });
        renderer = r;
        assRenderer.current = r;
        await r.ready;
      } catch (e) {
        console.warn("styled subtitles failed, showing plain ones", e);
        if (!gone) setAssFailed(assUrl);
      }
    })();
    return () => {
      gone = true;
      assRenderer.current = null;
      void renderer?.destroy();
    };
  }, [assUrl, fontsUrl, playId]);
  useEffect(() => {
    const r = assRenderer.current;
    if (!r) return;
    // libass draws at the picture's time plus this offset.
    r.timeOffset = -delay;
    void r.resize(true).catch(() => undefined);
  }, [delay]);
  useEffect(() => {
    applyCues();
    const el = trackRef.current;
    const track = el?.track;
    el?.addEventListener("load", applyCues);
    track?.addEventListener("cuechange", drawCues);
    return () => {
      el?.removeEventListener("load", applyCues);
      track?.removeEventListener("cuechange", drawCues);
    };
  }, [applyCues, drawCues, started, assUrl]);

  // Keyboard.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const v = videoRef.current;
      const el = e.target as HTMLElement | null;
      // Menus and text fields (the Together link) keep their own keys, Ctrl+C included.
      if (!v || el?.tagName === "SELECT" || el?.tagName === "TEXTAREA" || (el instanceof HTMLInputElement && el.type === "text")) return;
      wake();
      switch (e.key) {
        case " ":
        case "k":
          e.preventDefault();
          if (v.paused) void v.play();
          else v.pause();
          break;
        case "ArrowRight":
          skipBy(skipForward());
          break;
        case "ArrowLeft":
          skipBy(-skipBack());
          break;
        case "f":
          void toggleFullscreen();
          break;
        case "m":
          v.muted = !v.muted;
          break;
        // Subtitle timing: Z earlier, X later (0.1 s; with Shift 1 s); V hides them.
        case "z":
        case "Z":
        case "x":
        case "X":
          if (!subId) break;
          e.preventDefault();
          changeDelay(delayRef.current + (e.key.toLowerCase() === "z" ? -1 : 1) * (e.shiftKey ? 1 : 0.1));
          break;
        case "v":
          if (!subId) break;
          setSubsHidden((h) => {
            say(h ? t("Subtitles shown") : t("Subtitles hidden"));
            return !h;
          });
          break;
        case "Escape":
          if (menu) setMenu(false);
          else if (!document.fullscreenElement) back(item);
          break;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [item, menu, wake, subId, changeDelay, say]);

  // Seek bar.
  const barRef = useRef<HTMLDivElement>(null);
  const timeAt = (clientX: number) => {
    const r = barRef.current!.getBoundingClientRect();
    return Math.max(0, Math.min(1, (clientX - r.left) / r.width)) * duration;
  };
  function onBarPointer(e: RPointerEvent<HTMLDivElement>) {
    const at = timeAt(e.clientX);
    setHover({ x: e.clientX - barRef.current!.getBoundingClientRect().left, t: at });
    if (e.type === "pointerdown" || (e.buttons & 1) === 1) {
      const v = videoRef.current;
      if (v) v.currentTime = at;
    }
  }

  // Intros, recaps, credits and previews: a button, or skipped by themselves
  // when the viewer chose so and detection is sure. Only when playback runs
  // into a segment, never when the viewer seeks or resumes into it, and once.
  const absMs = (offsets[part] ?? 0) + time * 1000;
  const skipAction = (k: SegmentKind): SkipAction => prefs.current?.segmentSkip?.[k] ?? "ask";
  const endMs = totalMs || duration * 1000;
  const toEnd = (m: Marker) => m.kind === "credits" && m.endMs >= endMs - CREDITS_TO_END_MS;
  const segment = started?.markers.find((m) => absMs >= m.startMs && absMs < m.endMs - 1000 && skipAction(m.kind) !== "off");
  const lastMs = useRef(-1);
  const autoSkipped = useRef(new Set<string>());
  useEffect(() => {
    const prev = lastMs.current;
    lastMs.current = absMs;
    if (!segment || paused || casting || skipAction(segment.kind) !== "auto" || (segment.confidence ?? 1) < AUTO_SKIP_CONFIDENCE) return;
    const key = `${segment.kind}:${segment.startMs}`;
    const ranInto = absMs - segment.startMs < 1500 && (prev < 0 || (absMs >= prev && absMs - prev < 2000));
    if (!ranInto || autoSkipped.current.has(key)) return;
    autoSkipped.current.add(key);
    say(t(SKIPPED[segment.kind]));
    if (toEnd(segment)) void finish();
    else seekTo(segment.endMs);
  }, [absMs]);

  // Admins correct segments in the player: pause where one starts or ends
  // and take the time.
  const [segEdit, setSegEdit] = useState(false);
  const [segDraft, setSegDraft] = useState<Partial<Record<SegmentKind, { startMs?: number; endMs?: number }>>>({});
  const segSet = (k: SegmentKind, edge: "startMs" | "endMs") =>
    setSegDraft((d) => {
      const cur = d[k] ?? started?.markers.find((m) => m.kind === k) ?? {};
      return { ...d, [k]: { startMs: cur.startMs, endMs: cur.endMs, [edge]: Math.round(position()) } };
    });
  async function segSave(k: SegmentKind) {
    const d = segDraft[k];
    if (!version || d?.startMs === undefined || d.endMs === undefined) return;
    try {
      await api.put(`/api/v1/admin/versions/${version.id}/segments/${k}`, { startMs: d.startMs, endMs: d.endMs });
      const m: Marker = { kind: k, startMs: d.startMs, endMs: d.endMs, source: "manual", confidence: 1 };
      setStarted((s) => s && { ...s, markers: [...s.markers.filter((x) => x.kind !== k), m].sort((a, b) => a.startMs - b.startMs) });
      setSegDraft(({ [k]: _, ...rest }) => rest);
      say(t("Saved"));
    } catch (e) {
      say(e instanceof Error ? e.message : String(e));
    }
  }
  async function segRemove(k: SegmentKind) {
    if (!version) return;
    try {
      await api.del(`/api/v1/admin/versions/${version.id}/segments/${k}`);
      setStarted((s) => s && { ...s, markers: s.markers.filter((x) => x.kind !== k) });
      setSegDraft(({ [k]: _, ...rest }) => rest);
    } catch (e) {
      say(e instanceof Error ? e.message : String(e));
    }
  }
  async function segAnalyse() {
    try {
      await api.post("/api/v1/admin/segments/analyse", { itemId, force: true });
      say(t("Analysing again: the new times apply the next time it plays"));
    } catch (e) {
      say(e instanceof Error ? e.message : String(e));
    }
  }

  if (error) {
    return (
      <div className="player-message">
        <p>{error}</p>
        <button onClick={() => back(item)}>{t("Back")}</button>
      </div>
    );
  }
  if (!item || !version) return <div className="player-message muted">{t("Loading…")}</div>;
  if (!file) {
    return (
      <div className="player-message">
        <p>{t("The file for this title is missing.")}</p>
        <button onClick={() => back(item)}>{t("Back")}</button>
      </div>
    );
  }

  const audios = file.streams.filter((s) => s.kind === "audio");
  const subs = file.streams.filter((s) => s.kind === "subtitle");
  const title =
    item.kind === "episode"
      ? `${item.show?.title ?? ""} · ${episodeCode(item.parentIndexNumber, item.indexNumber)} ${displayTitle(item.title)}`
      : displayTitle(item.title);
  // Credits of an episode that run to the end offer the next one instead.
  const nextInstead = !!segment && toEnd(segment) && item.kind === "episode";
  const tp = started?.trickplay;

  return (
    <div className={idle && !paused && !menu ? "player idle" : "player"} onPointerMove={wake} onClick={wake}>
      <AnnouncementBanner />
      <video
        ref={videoRef}
        playsInline
        preload="auto"
        muted={muted}
        onClick={() => {
          const v = videoRef.current!;
          if (v.paused) void v.play();
          else v.pause();
        }}
        onLoadedMetadata={(e) => setDuration(e.currentTarget.duration || (started?.durationMs ?? 0) / 1000)}
        onDurationChange={(e) => Number.isFinite(e.currentTarget.duration) && setDuration(e.currentTarget.duration)}
        onTimeUpdate={(e) => {
          setTime(e.currentTarget.currentTime);
          if (Date.now() - lastReport.current > REPORT_EVERY_MS) report(position());
        }}
        onPlay={() => setPaused(false)}
        onPause={() => {
          setPaused(true);
          report(position());
        }}
        onWaiting={() => setBuffering(true)}
        onPlaying={() => setBuffering(false)}
        onCanPlay={() => setBuffering(false)}
        onEnded={() => void onEnded()}
        onError={onVideoError}
      >
        {started?.subtitle?.mode === "vtt" && started.subtitle.url && !assUrl && (
          <track ref={trackRef} key={started.subtitle.id} kind="subtitles" src={started.subtitle.url} default label={t("Subtitles")} />
        )}
      </video>
      {/* A canvas can be handed to the renderer only once: a new one per stream. */}
      {assUrl && (
        <canvas key={`${playId}-${assUrl}`} ref={assCanvas} className="ass-subtitles" style={subsHidden ? { visibility: "hidden" } : undefined} aria-hidden />
      )}
      {started?.subtitle?.mode === "vtt" && !assUrl && (
        <div
          ref={cueBox}
          className="subs-overlay"
          aria-live="off"
          style={{
            left: picture.x,
            width: picture.w,
            bottom: Math.max(
              picture.ch - (picture.y + picture.h) + (picture.h * subStyle.position) / 100,
              idle && !paused && !menu ? 0 : picture.bar + 8,
            ),
            visibility: subsHidden ? "hidden" : undefined,
            ...textCSS(subStyle, picture.h),
            // The box goes behind each line, not the whole block.
            backgroundColor: undefined,
            ["--sub-bg" as string]: `rgb(0 0 0 / ${subStyle.background / 100})`,
          }}
        />
      )}
      {flash && (
        <div className="player-flash" role="status">
          {flash}
        </div>
      )}

      {buffering && !paused && <div className="spinner" aria-label={t("Loading")} />}

      <div className="player-top">
        <button onClick={() => back(item)} aria-label={t("Back")}>
          <ArrowLeftIcon aria-hidden />
        </button>
        <span className="player-title">{title}</span>
        {parts.length > 1 && <span className="muted small">{t("part {n} of {total}", { n: part + 1, total: parts.length })}</span>}
      </div>
      {together.group && <TogetherBar group={together.group} memberId={together.memberId} onLeave={together.leave} />}
      {casting && (
        <div className="cast-overlay" role="status">
          <div className="muted small">{t("Playing on")}</div>
          <strong>{casting.device}</strong>
          <div className="actions">
            <button className="icon" onClick={() => remote().playOrPause()} aria-label={remoteState.paused ? t("Play") : t("Pause")}>
              {remoteState.paused ? <PlayIcon weight="fill" aria-hidden /> : <PauseIcon weight="fill" aria-hidden />}
            </button>
            <button onClick={() => remote().seek(Math.max(0, remoteState.time - skipBack()))}>{t("−{n} s", { n: skipBack() })}</button>
            <span className="small">{clock(remoteState.time * 1000)}</span>
            <button onClick={() => remote().seek(remoteState.time + skipForward())}>{t("+{n} s", { n: skipForward() })}</button>
            <button onClick={() => remote().stop()}>{t("Stop casting")}</button>
          </div>
        </div>
      )}
      {castError && <div className="together-bar error">{castError}</div>}
      {together.error && <div className="together-bar error">{together.error}</div>}

      {segment && !nextInstead && (
        <button
          className="skip-button"
          onClick={() => {
            if (toEnd(segment)) void finish();
            else seekTo(segment.endMs);
          }}
        >
          {t(SKIP_LABEL[segment.kind])}
        </button>
      )}
      {nextInstead && !upNext && (
        <button className="skip-button" onClick={() => void finish()}>
          {t("Next episode")}
        </button>
      )}

      <div className="controls">
        <div
          className="seekbar"
          ref={barRef}
          onPointerDown={onBarPointer}
          onPointerMove={onBarPointer}
          onPointerLeave={() => setHover(null)}
          role="slider"
          aria-label={t("Position")}
          aria-valuemin={0}
          aria-valuemax={Math.round(duration)}
          aria-valuenow={Math.round(time)}
          tabIndex={0}
        >
          <div className="seek-fill" style={{ width: `${duration ? (time / duration) * 100 : 0}%` }} />
          {parts.length === 1 &&
            started?.markers.map((m) => (
              <div
                key={m.kind}
                className="seek-marker"
                title={t(SEGMENT_NAME[m.kind])}
                style={{ left: `${(m.startMs / 1000 / (duration || 1)) * 100}%`, width: `${((m.endMs - m.startMs) / 1000 / (duration || 1)) * 100}%` }}
              />
            ))}
          {hover && (
            <div className="seek-preview" style={{ left: hover.x }}>
              {tp && <Thumb tp={tp} t={hover.t} />}
              <span>{clock(hover.t * 1000)}</span>
            </div>
          )}
        </div>
        <div className="control-row">
          <button
            className="icon"
            onClick={() => {
              const v = videoRef.current!;
              if (v.paused) void v.play();
              else v.pause();
            }}
            aria-label={paused ? t("Play") : t("Pause")}
          >
            {paused ? <PlayIcon weight="fill" aria-hidden /> : <PauseIcon weight="fill" aria-hidden />}
          </button>
          <button className="icon" onClick={() => skipBy(-skipBack())} aria-label={t("Back {n} s", { n: skipBack() })} title={t("Back {n} s", { n: skipBack() })}>
            <ArrowCounterClockwiseIcon aria-hidden />
          </button>
          <button className="icon" onClick={() => skipBy(skipForward())} aria-label={t("Forward {n} s", { n: skipForward() })} title={t("Forward {n} s", { n: skipForward() })}>
            <ArrowClockwiseIcon aria-hidden />
          </button>
          <button className="icon" onClick={() => setMuted(!muted)} aria-label={muted ? t("Unmute") : t("Mute")}>
            {muted ? <SpeakerSlashIcon aria-hidden /> : <SpeakerHighIcon aria-hidden />}
          </button>
          <span className="small">
            {clock(time * 1000)} / {clock(duration * 1000)}
          </span>
          <span className="spacer" />
          {castBase && !casting && (
            <button className="icon" onClick={() => void startCast()} aria-label={t("Cast to a Chromecast")} title={t("Cast to a Chromecast")}>
              <ScreencastIcon aria-hidden />
            </button>
          )}
          <button className="icon" onClick={() => setMenu(!menu)} aria-label={t("Settings")} aria-expanded={menu}>
            <GearSixIcon aria-hidden />
          </button>
          <button className="icon" onClick={() => void toggleFullscreen()} aria-label={t("Full screen")}>
            <CornersOutIcon aria-hidden />
          </button>
        </div>
      </div>

      {menu && (
        <div className="player-menu" role="dialog" aria-label={t("Playback settings")}>
          {audios.length > 1 && (
            <label>
              <span className="muted small">{t("Audio")}</span>
              <select aria-label={t("Audio track")} value={audioId || (audios.find((a) => a.default) ?? audios[0]).id} onChange={(e) => changeTrack("audio", e.target.value)}>
                {audios.map((a) => (
                  <option key={a.id} value={a.id}>
                    {streamLabel(a)}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label>
            <span className="muted small">{t("Subtitles")}</span>
            <select aria-label={t("Subtitles")} value={subId} onChange={(e) => changeTrack("sub", e.target.value)}>
              <option value="">{t("Off")}</option>
              {subs.map((s) => (
                <option key={s.id} value={s.id}>
                  {streamLabel(s)}
                </option>
              ))}
            </select>
          </label>
          {subId && (
            <div>
              <span className="muted small">{t("Subtitle timing")}</span>
              <div className="sub-delay">
                <button type="button" className="small" aria-label={t("Show subtitles earlier")} onClick={() => changeDelay(delayRef.current - 0.1)}>
                  {delayText(-0.1)}
                </button>
                <output aria-live="polite">{delayText(delay)} s</output>
                <button type="button" className="small" aria-label={t("Show subtitles later")} onClick={() => changeDelay(delayRef.current + 0.1)}>
                  {delayText(0.1)}
                </button>
                {delay !== 0 && (
                  <button type="button" className="small link" onClick={() => changeDelay(0)}>
                    {t("Reset")}
                  </button>
                )}
              </div>
              <span className="muted small keys-hint">{t("Keys: Z earlier, X later (with Shift by 1 s), V hides them.")}</span>
            </div>
          )}
          <label>
            <span className="muted small">{t("Quality")}</span>
            <select aria-label={t("Quality")} value={quality} onChange={(e) => changeTrack("quality", Number(e.target.value))}>
              {QUALITIES.map((q, i) =>
                i < ceilingIndex ? null : (
                  <option key={q.id} value={i}>
                    {t(q.label)}
                  </option>
                ),
              )}
            </select>
          </label>
          {!together.group && (
            <button className="small" onClick={() => void together.start()}>
              {t("Watch together…")}
            </button>
          )}
          {isAdmin && (
            <button className="small" aria-expanded={segEdit} onClick={() => setSegEdit(!segEdit)}>
              {t("Intros and credits…")}
            </button>
          )}
          {isAdmin && segEdit && (
            <div className="segment-editor">
              <span className="muted small">{t("Pause where a part starts or ends, then press its start or end to take that time.")}</span>
              {SEGMENT_KINDS.map((k) => {
                const m = started?.markers.find((x) => x.kind === k);
                const d = segDraft[k];
                const start = d?.startMs ?? m?.startMs;
                const end = d?.endMs ?? m?.endMs;
                const ok = start !== undefined && end !== undefined && end > start;
                return (
                  <div key={k} className="segment-row">
                    <strong className="small">{t(SEGMENT_NAME[k])}</strong>
                    <button type="button" className="small" aria-label={t("Start of {segment}: now", { segment: t(SEGMENT_NAME[k]) })} onClick={() => segSet(k, "startMs")}>
                      {start !== undefined ? clock(start) : t("start")}
                    </button>
                    <span aria-hidden>–</span>
                    <button type="button" className="small" aria-label={t("End of {segment}: now", { segment: t(SEGMENT_NAME[k]) })} onClick={() => segSet(k, "endMs")}>
                      {end !== undefined ? clock(end) : t("end")}
                    </button>
                    {d && (
                      <button type="button" className="small primary" disabled={!ok} onClick={() => void segSave(k)}>
                        {t("Save")}
                      </button>
                    )}
                    {m && !d && (
                      <button type="button" className="small link" onClick={() => void segRemove(k)}>
                        {t("Remove")}
                      </button>
                    )}
                    {m && !d && <span className="muted small">{segmentSource(m)}</span>}
                  </div>
                );
              })}
              <button type="button" className="small" onClick={() => void segAnalyse()}>
                {t("Analyse again")}
              </button>
            </div>
          )}
          {started && (
            <p className="muted small method">
              {methodLabel(started)}
              {started.video ? ` · ${started.video.width}×${started.video.height}${started.video.toneMap ? `, ${t("HDR to SDR")}` : ""}` : ""}
            </p>
          )}
        </div>
      )}

      {upNext && (
        <div className="up-next" role="dialog" aria-label={t("Next episode")}>
          <div className="muted small">{t("Up next in {n} s", { n: countdown })}</div>
          <strong>
            {episodeCode(upNext.parentIndexNumber, upNext.indexNumber)} · {displayTitle(upNext.title)}
          </strong>
          <div className="actions">
            <button className="primary" onClick={() => navigate(`/play/${upNext.id}`, true)}>
              {t("Play now")}
            </button>
            <button onClick={() => back(item)}>{t("Stop")}</button>
          </div>
        </div>
      )}

      {stillWatching && (
        <div className="up-next" role="alertdialog" aria-label={t("Are you still watching?")}>
          <strong>{t("Are you still watching?")}</strong>
          <div className="muted small">
            {t("Up next: {title}", { title: `${episodeCode(stillWatching.parentIndexNumber, stillWatching.indexNumber)} · ${displayTitle(stillWatching.title)}` })}
          </div>
          <div className="actions">
            <button
              className="primary"
              autoFocus
              onClick={() => {
                autoplayRun = 0;
                navigate(`/play/${stillWatching.id}`, true);
              }}
            >
              {t("Yes, keep playing")}
            </button>
            <button onClick={() => back(item)}>{t("Stop")}</button>
          </div>
        </div>
      )}
    </div>
  );
}

/** One thumbnail cut out of a trickplay sheet. */
function Thumb({ tp, t }: { tp: Trickplay; t: number }) {
  const idx = Math.min(tp.count - 1, Math.max(0, Math.floor((t * 1000) / tp.intervalMs)));
  const per = tp.cols * tp.rows;
  const sheet = Math.floor(idx / per);
  const inSheet = idx % per;
  const col = inSheet % tp.cols;
  const row = Math.floor(inSheet / tp.cols);
  const scale = 200 / tp.width;
  return (
    <div
      className="thumb"
      style={{
        width: tp.width * scale,
        height: tp.height * scale,
        backgroundImage: `url(${tp.url.replace("{n}", String(sheet))})`,
        backgroundSize: `${tp.cols * tp.width * scale}px ${tp.rows * tp.height * scale}px`,
        backgroundPosition: `-${col * tp.width * scale}px -${row * tp.height * scale}px`,
      }}
    />
  );
}
