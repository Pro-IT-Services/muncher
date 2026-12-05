import { useEffect, useRef, useState } from "react";
import type { Lyrics, Track } from "../api";
import { lineAt, loadLyrics } from "../lyrics";
import { t } from "../i18n";
import { FALLBACK_RANGE, seek, setFallbackDb, setGainMode, setGapless, useMusic, type GainMode } from "../music";

// The player bar's lyrics panel and sound settings.

/** The current song's lyrics: the line being sung is highlighted and a click on a line goes there. All of it is text. */
export function LyricsPanel({ track, onClose }: { track: Track; onClose: () => void }) {
  const m = useMusic();
  const [lyrics, setLyrics] = useState<Lyrics | null | undefined>(undefined); // undefined: loading
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    setLyrics(undefined);
    setFailed(false);
    loadLyrics(track.id)
      .then((l) => live && setLyrics(l))
      .catch(() => live && (setFailed(true), setLyrics(null)));
    return () => {
      live = false;
    };
  }, [track.id]);

  const at = lyrics?.synced ? lineAt(lyrics.lines, m.positionMs) : -1;
  const now = useRef<HTMLLIElement>(null);
  useEffect(() => {
    const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    now.current?.scrollIntoView({ block: "center", behavior: reduce ? "auto" : "smooth" });
  }, [at]);

  return (
    <div className="lyrics panel" role="dialog" aria-label={t("Lyrics")}>
      <div className="panel-head">
        <h2>{t("Lyrics")}</h2>
        <button className="small" onClick={onClose}>
          {t("Close")}
        </button>
      </div>
      <p className="muted small lyrics-song">
        {track.title} · {track.artists.join(", ") || track.artistName}
      </p>
      {lyrics === undefined && <p className="muted">{t("Loading…")}</p>}
      {lyrics === null && <p className="muted">{failed ? t("Could not load the lyrics.") : t("There are no lyrics for this song.")}</p>}
      {lyrics && (
        <ol className={lyrics.synced ? "lyrics-lines synced" : "lyrics-lines"}>
          {lyrics.lines.map((l, i) =>
            lyrics.synced ? (
              <li key={i} ref={i === at ? now : undefined} className={i === at ? "current" : i < at ? "past" : ""} aria-current={i === at ? "true" : undefined}>
                {l.text === "" ? (
                  <span aria-hidden>&nbsp;</span>
                ) : (
                  <button className="link" onClick={() => seek(l.startMs ?? 0)}>
                    {l.text}
                  </button>
                )}
              </li>
            ) : (
              <li key={i}>{l.text === "" ? <span aria-hidden>&nbsp;</span> : l.text}</li>
            ),
          )}
        </ol>
      )}
    </div>
  );
}

/** ReplayGain mode, the level for untagged songs, and gapless playback. */
export function SoundPanel({ onClose }: { onClose: () => void }) {
  const m = useMusic();
  return (
    <div className="sound panel" role="dialog" aria-label={t("Sound")}>
      <div className="panel-head">
        <h2>{t("Sound")}</h2>
        <button className="small" onClick={onClose}>
          {t("Close")}
        </button>
      </div>
      <label className="field">
        <span>{t("Volume levelling (ReplayGain)")}</span>
        <select value={m.gainMode} onChange={(e) => setGainMode(e.target.value as GainMode)}>
          <option value="auto">{t("Automatic: album when an album plays in order, else song")}</option>
          <option value="track">{t("Song")}</option>
          <option value="album">{t("Album")}</option>
          <option value="off">{t("Off")}</option>
        </select>
      </label>
      <label className="field">
        <span>
          {t("Level for songs without ReplayGain tags")}: {m.fallbackDb > 0 ? "+" : ""}
          {m.fallbackDb} dB
        </span>
        <input
          type="range"
          min={FALLBACK_RANGE.min}
          max={FALLBACK_RANGE.max}
          step={1}
          value={m.fallbackDb}
          disabled={m.gainMode === "off"}
          onChange={(e) => setFallbackDb(Number(e.target.value))}
        />
      </label>
      <label className="check">
        <input type="checkbox" checked={m.gapless} onChange={(e) => setGapless(e.target.checked)} />
        <span>{t("Gapless: load the next song ahead and switch without a pause")}</span>
      </label>
    </div>
  );
}
