import { useCallback, useEffect, useRef, useState } from "react";
import type { ItemDetail, PlaybackStart, Prefs, Stream } from "../api";
import { PlayIcon, useApp } from "../app";
import { clock, defaultTracks, duration, subtitleCss, trackLabel } from "../format";
import { focusEl, restoreFocus, useKeys } from "../nav";
import { Keys, profileFor } from "../platform";
import { AvPlayEngine, cueAt, Html5Engine, parseVtt, usesAvPlay, type Cue, type Engine } from "./engine";

type Choice = { audio: string; subtitle: string };

/**
 * Plays a movie or episode. The server decides how (the file as it is, or converted to HLS)
 * from this TV's profile; subtitles are drawn by the app in the person's subtitle look.
 */
export function PlayerScreen({ id, startMs }: { id: string; startMs: number }) {
  const { api, session, back } = useApp();
  const videoRef = useRef<HTMLVideoElement>(null);
  const engine = useRef<Engine | null>(null);
  const started = useRef<PlaybackStart | null>(null);
  const cues = useRef<Cue[]>([]);
  const embeddedText = useRef<{ text: string; until: number }>({ text: "", until: 0 });
  const triedConverting = useRef(false);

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

  const streams: Stream[] = item?.versions?.[0]?.files?.[0]?.streams ?? [];

  const begin = useCallback(
    async (detail: ItemDetail, atMs: number, tracks: Choice, forceTranscode = false) => {
      const e = engine.current!;
      const previous = started.current;
      if (previous) void api.stopPlayback(previous.playId, previous.sessionId, atMs).catch(() => {});
      const list = detail.versions?.[0]?.files?.[0]?.streams ?? [];
      let s: PlaybackStart;
      try {
        s = await api.startPlayback(detail.id, {
          versionId: detail.versions?.[0]?.id,
          audioStreamId: tracks.audio || undefined,
          subtitleStreamId: tracks.subtitle || undefined,
          startMs: Math.round(atMs),
          forceTranscode: forceTranscode || undefined,
          ...profileFor(),
        });
      } catch (err) {
        setError(`Muncher can't play this: ${(err as Error).message}`);
        return;
      }
      started.current = s;
      setStart(s);
      setChoice(tracks);
      cues.current = [];
      embeddedText.current = { text: "", until: 0 };
      try {
        await e.start(api.resolve(s.url), !!s.hls, atMs);
      } catch (err) {
        // A file the TV turned down after all: ask the server to convert it, once.
        if (!triedConverting.current && s.method !== "transcode") {
          triedConverting.current = true;
          return begin(detail, atMs, tracks, true);
        }
        setError(`Playback stopped: ${(err as Error).message}`);
        return;
      }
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

  // The engine, then the title, the person's preferences and the first start.
  useEffect(() => {
    const e: Engine = usesAvPlay ? new AvPlayEngine(session!.token) : new Html5Engine(videoRef.current!, session!.token);
    engine.current = e;
    e.onEnded = () => back();
    e.onError = (m) => setError(`Playback stopped: ${m}`);
    e.onText = (t, d) => { embeddedText.current = { text: t, until: Date.now() + (d || 4000) }; };
    let live = true;
    (async () => {
      try {
        const [detail, p] = await Promise.all([api.item(id), api.prefs().catch(() => null)]);
        if (!live) return;
        setItem(detail);
        setPrefs(p);
        await begin(detail, startMs, defaultTracks(detail.versions?.[0]?.files?.[0]?.streams ?? [], p));
      } catch (err) {
        if (live) setError(`Can't load this title: ${(err as Error).message}`);
      }
    })();
    return () => {
      live = false;
      const s = started.current;
      const at = e.time();
      e.stop();
      if (s) {
        // Leaving the player: save where we are and end the server's stream.
        void api.reportProgress(id, at, s.durationMs || undefined).catch(() => {});
        void api.stopPlayback(s.playId, s.sessionId, at).catch(() => {});
      }
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  // Time for the controls and subtitles, progress to the server every 10 s, controls hide after 5 s.
  useEffect(() => {
    let lastReport = Date.now();
    const timer = window.setInterval(() => {
      const e = engine.current;
      if (!e) return;
      const t = e.time();
      setNow(t);
      setTotal(e.duration() || started.current?.durationMs || 0);
      setPlaying(e.playing());
      const emb = embeddedText.current;
      setText(cues.current.length ? cueAt(cues.current, t) : emb.until > Date.now() ? emb.text : "");
      if (e.playing() && Date.now() - lastReport > 10000 && started.current) {
        lastReport = Date.now();
        void api.reportProgress(id, t, started.current.durationMs || undefined).catch(() => {});
      }
      if (Date.now() - lastInput.current > 5000 && e.playing()) setControls((c) => (c ? false : c));
    }, 250);
    return () => clearInterval(timer);
  }, [api, id]);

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
  const seekBy = (d: number) => {
    const e = engine.current;
    if (!e) return;
    e.seek(Math.min(Math.max(0, e.time() + d), (e.duration() || Infinity) - 1000));
    touch();
  };

  const markers = start?.markers ?? [];
  const skippable = markers.find((m) => (m.kind === "intro" || m.kind === "recap") && now >= m.startMs && now < m.endMs - 1500)
    ?? markers.find((m) => m.kind === "credits" && now >= m.startMs && now < m.endMs);

  useKeys(
    useCallback(
      (code: number) => {
        lastInput.current = Date.now();
        if (code === Keys.back || code === Keys.escape || code === Keys.backspace) {
          if (panel) setPanel(false);
          else if (controls && playing) setControls(false);
          else back();
          return true;
        }
        if (code === Keys.playPause) { toggle(); return true; }
        if (code === Keys.play) { engine.current?.play(); return true; }
        if (code === Keys.pause) { engine.current?.pause(); touch(); return true; }
        if (code === Keys.stop) { back(); return true; }
        if (code === Keys.fastForward) { seekBy(30000); return true; }
        if (code === Keys.rewind) { seekBy(-10000); return true; }
        if (panel) return false;
        if (!controls) {
          // The first press shows the controls; OK skips the intro when that is offered.
          if (code === Keys.enter) {
            if (skippable) engine.current?.seek(skippable.endMs);
            else engine.current?.pause();
          }
          if (code === Keys.left) seekBy(-10000);
          if (code === Keys.right) seekBy(10000);
          touch();
          return true;
        }
        const onSeek = (document.activeElement as HTMLElement | null)?.classList.contains("seek");
        if (onSeek && code === Keys.left) { seekBy(-10000); return true; }
        if (onSeek && code === Keys.right) { seekBy(10000); return true; }
        if (onSeek && code === Keys.enter) { toggle(); return true; }
        return false;
      },
      // eslint-disable-next-line react-hooks/exhaustive-deps
      [panel, controls, playing, skippable, back],
    ),
  );

  // Focus: the progress line when the controls appear, the panel's first entry when it opens.
  useEffect(() => {
    if (panel) requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-trap]") ?? document));
    else if (controls) requestAnimationFrame(() => focusEl(document.querySelector<HTMLElement>(".player .seek")));
  }, [controls, panel]);

  const style = prefs?.subtitleStyle ?? prefs?.serverSubtitleStyle;
  const sub = streams.find((s) => s.id === choice.subtitle);
  const fraction = total > 0 ? Math.min(1, now / total) : 0;
  const how = start?.method === "direct" ? "Plays as it is" : start?.method === "remux" ? "Plays as it is, repackaged" : start?.method === "transcode" ? "Converted by Muncher" : "";

  return (
    <div className="player">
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
                <span>{clock(now)}</span>
                {total > 0 && <span>{duration(Math.max(0, total - now))} left</span>}
              </div>
              <div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={toggle}>
                  {playing ? "Pause" : <><PlayIcon />Play</>}
                </div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={() => setPanel(true)}>
                  Subtitles: {sub ? trackLabel(sub) : "Off"}
                </div>
                <div className="btn" data-focus="" tabIndex={-1} onClick={() => setPanel(true)}>
                  Audio
                </div>
              </div>
            </div>
          </>
        )
      )}
      {skippable && !panel && !error && (
        <div className={`skip${controls ? "" : " low"}`}>
          <div className="btn large" data-focus="" tabIndex={-1} onClick={() => { engine.current?.seek(skippable.endMs); touch(); }}>
            {skippable.kind === "credits" ? "Skip credits" : skippable.kind === "recap" ? "Skip recap" : "Skip intro"}
          </div>
        </div>
      )}
      {panel && item && (
        <Tracks
          streams={streams}
          choice={choice}
          onChoose={(c) => {
            setPanel(false);
            void begin(item, engine.current?.time() ?? 0, c);
          }}
        />
      )}
    </div>
  );
}

/** Subtitles and audio from the file's tracks; choosing one restarts at the same place. */
function Tracks({ streams, choice, onChoose }: { streams: Stream[]; choice: Choice; onChoose: (c: Choice) => void }) {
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
        {opt("off", "Off", !choice.subtitle, () => onChoose({ ...choice, subtitle: "" }), !choice.subtitle)}
        {subs.map((s) => opt(s.id, trackLabel(s), s.id === choice.subtitle, () => onChoose({ ...choice, subtitle: s.id }), s.id === choice.subtitle))}
      </div>
      <div className="col">
        <h2>Audio</h2>
        {audios.map((a) => opt(a.id, trackLabel(a), audioChosen(a), () => onChoose({ ...choice, audio: a.id })))}
      </div>
    </div>
  );
}
