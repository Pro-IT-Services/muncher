import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, type Card, type ItemDetail, type MediaFile, type MediaStream } from "../api";
import { episodeCode } from "../media";
import { navigate, useLocation } from "../router";

const REPORT_EVERY_MS = 10_000;

// Audio formats browsers commonly cannot decode. Video still plays, silently,
// so we warn instead of failing. Transcoding (Phase 3) removes this limit.
const AUDIO_PROBES: Record<string, string> = {
  ac3: 'audio/mp4; codecs="ac-3"',
  eac3: 'audio/mp4; codecs="ec-3"',
  dts: 'audio/mp4; codecs="dtsc"',
  truehd: 'audio/mp4; codecs="mlpa"',
};

function back(item: ItemDetail | null) {
  if (history.length > 1) history.back();
  else navigate(item ? `/item/${item.id}` : "/");
}

export function Player({ itemId }: { itemId: string }) {
  const { search } = useLocation();
  const params = useMemo(() => new URLSearchParams(search), [search]);
  const videoRef = useRef<HTMLVideoElement>(null);
  const [item, setItem] = useState<ItemDetail | null>(null);
  const [error, setError] = useState("");
  const [part, setPart] = useState(0);
  const [warning, setWarning] = useState("");
  const [upNext, setUpNext] = useState<Card | null>(null);
  const [countdown, setCountdown] = useState(10);
  const pendingSeek = useRef<number | null>(null);
  const lastReport = useRef(0);
  const finished = useRef(false);

  useEffect(() => {
    api
      .get<ItemDetail>(`/api/v1/items/${itemId}`)
      .then(setItem)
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

  // Where to start: the resume point unless ?t=0.
  useEffect(() => {
    if (!item || parts.length === 0) return;
    const start = params.get("t") === "0" ? 0 : item.userData.positionMs;
    let p = 0;
    for (let i = 0; i < parts.length; i++) if (start >= offsets[i]) p = i;
    setPart(p);
    pendingSeek.current = (start - offsets[p]) / 1000;
    const audio = parts[0].streams.find((s) => s.kind === "audio" && s.default) ?? parts[0].streams.find((s) => s.kind === "audio");
    const probe = audio && AUDIO_PROBES[audio.codec];
    if (probe && !document.createElement("video").canPlayType(probe)) {
      setWarning(`This browser cannot play ${audio!.codec.toUpperCase()} audio, so there may be no sound. Transcoding arrives in a later version.`);
    }
  }, [item, parts, offsets, params]);

  const position = useCallback(() => {
    const v = videoRef.current;
    return v ? Math.round(offsets[part] + v.currentTime * 1000) : 0;
  }, [offsets, part]);

  const report = useCallback(
    (pos: number, beacon = false) => {
      if (!item || pos <= 0) return;
      lastReport.current = Date.now();
      const body = JSON.stringify({ positionMs: pos, durationMs: totalMs });
      const url = `/api/v1/items/${item.id}/progress`;
      if (beacon && navigator.sendBeacon) {
        navigator.sendBeacon(url, new Blob([body], { type: "application/json" }));
      } else {
        void api.post(url, JSON.parse(body)).catch(() => undefined);
      }
    },
    [item, totalMs],
  );

  // Report when leaving the page or closing the tab.
  useEffect(() => {
    const onHide = () => {
      if (!finished.current) report(position(), true);
    };
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      onHide();
    };
  }, [report, position]);

  // Escape leaves the player.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.fullscreenElement) back(item);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [item]);

  // Count down to the next episode.
  useEffect(() => {
    if (!upNext) return;
    if (countdown <= 0) {
      navigate(`/play/${upNext.id}`, true);
      return;
    }
    const t = setTimeout(() => setCountdown((c) => c - 1), 1000);
    return () => clearTimeout(t);
  }, [upNext, countdown]);

  async function onEnded() {
    if (part + 1 < parts.length) {
      pendingSeek.current = 0;
      setPart(part + 1);
      return;
    }
    finished.current = true;
    const end = totalMs || position();
    await api.post(`/api/v1/items/${item!.id}/progress`, { positionMs: end, durationMs: end }).catch(() => undefined);
    if (item?.kind === "episode" && item.show) {
      const show = await api.get<ItemDetail>(`/api/v1/items/${item.show.id}`).catch(() => null);
      if (show?.nextUp && show.nextUp.id !== item.id) {
        setCountdown(10);
        setUpNext(show.nextUp);
        return;
      }
    }
    back(item);
  }

  function onError() {
    const v = videoRef.current;
    const code = v?.error?.code;
    const video = parts[part]?.streams.find((s: MediaStream) => s.kind === "video");
    const what = [version?.container?.toUpperCase(), video?.codec?.toUpperCase(), video?.hdrFormat].filter(Boolean).join(" ");
    if (code === 4 || code === 3) {
      setError(`This browser cannot play this file directly (${what}). Transcoding, which converts it on the fly, arrives in a later version.`);
    } else {
      setError("Playback failed. The file may have been moved or the server is unreachable.");
    }
  }

  if (error) {
    return (
      <div className="player-message">
        <p>{error}</p>
        <button onClick={() => back(item)}>Back</button>
      </div>
    );
  }
  if (!item || !version) return <div className="player-message muted">Loading…</div>;
  if (parts.length === 0) {
    return (
      <div className="player-message">
        <p>The file for this title is missing.</p>
        <button onClick={() => back(item)}>Back</button>
      </div>
    );
  }

  const file = parts[part];
  const tracks = file.streams.filter((s) => s.kind === "subtitle" && s.webVtt);
  const title =
    item.kind === "episode"
      ? `${item.show?.title ?? ""} · ${episodeCode(item.parentIndexNumber, item.indexNumber)} ${item.title}`
      : item.title;

  return (
    <div className="player">
      <video
        key={file.id}
        ref={videoRef}
        src={`/api/v1/files/${file.id}/stream`}
        controls
        autoPlay
        playsInline
        preload="auto"
        onLoadedMetadata={(e) => {
          if (pendingSeek.current && pendingSeek.current > 0) e.currentTarget.currentTime = pendingSeek.current;
          pendingSeek.current = null;
        }}
        onTimeUpdate={() => {
          if (Date.now() - lastReport.current > REPORT_EVERY_MS) report(position());
        }}
        onPause={() => report(position())}
        onEnded={() => void onEnded()}
        onError={onError}
      >
        {tracks.map((t) => (
          <track
            key={t.id}
            kind="subtitles"
            src={`/api/v1/streams/${t.id}/subtitle.vtt`}
            srcLang={t.language || undefined}
            label={[t.language?.toUpperCase() || "Subtitles", t.forced ? "(forced)" : ""].join(" ").trim()}
            default={t.forced || t.default}
          />
        ))}
      </video>
      <div className="player-top">
        <button onClick={() => back(item)} aria-label="Back">
          ←
        </button>
        <span className="player-title">{title}</span>
        {parts.length > 1 && <span className="muted small">part {part + 1} of {parts.length}</span>}
      </div>
      {warning && (
        <div className="player-warning" role="status">
          {warning}
          <button className="small" onClick={() => setWarning("")} aria-label="Dismiss">
            ✕
          </button>
        </div>
      )}
      {upNext && (
        <div className="up-next" role="dialog" aria-label="Next episode">
          <div className="muted small">Up next in {countdown} s</div>
          <strong>
            {episodeCode(upNext.parentIndexNumber, upNext.indexNumber)} · {upNext.title}
          </strong>
          <div className="actions">
            <button className="primary" onClick={() => navigate(`/play/${upNext.id}`, true)}>
              Play now
            </button>
            <button onClick={() => back(item)}>Stop</button>
          </div>
        </div>
      )}
    </div>
  );
}
