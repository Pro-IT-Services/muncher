import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "../api";
import { Alert, Field } from "../components";
import { relative, reasonName } from "../format";
import { Link } from "../router";
import { N_, t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Settings = { hwaccel: string; device: string; maxTranscodes: number; trickplay: boolean; markers: boolean };
type Backend = { backend: string; encode: boolean; decode: Record<string, boolean>; error?: string };
type View = {
  settings: Settings;
  current: string;
  fingerprinting: boolean;
  ffmpegBundled?: boolean; // the FFmpeg in use came with Muncher
  detection?: { ffmpeg: string; version: string; testedAt: string; backends: Backend[] };
};
type Session = {
  id: string;
  username: string;
  itemId: string;
  itemTitle: string;
  method: string;
  reasons: string[];
  backend: string;
  fellBack?: string;
  running: boolean;
  paused: boolean;
  positionSeconds: number;
  encodedSeconds: number;
  lastError?: string;
};
type Play = {
  id: string;
  itemId: string;
  itemTitle: string;
  username: string;
  startedAt: string;
  method: string;
  reasons: string[];
  backend: string;
};

const NAMES: Record<string, string> = {
  auto: N_("Automatic (best that works)"),
  none: N_("Off (processor only)"),
  nvenc: N_("NVIDIA NVENC"),
  qsv: N_("Intel Quick Sync"),
  vaapi: N_("VA-API (Intel, AMD)"),
  videotoolbox: N_("Apple VideoToolbox"),
  software: N_("Processor"),
  copy: N_("Video unchanged"),
};

/** A backend's name in the viewer's language. */
const backendName = (k: string) => (NAMES[k] ? t(NAMES[k]) : k);


export function PlaybackSettings() {
  const [view, setView] = useState<View | null>(null);
  const [draft, setDraft] = useState<Settings | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState<"" | "save" | "test">("");

  const apply = (v: View) => {
    setView(v);
    setDraft(v.settings);
  };
  useEffect(() => {
    api
      .get<View>("/api/v1/admin/settings/playback")
      .then(apply)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy("save");
    setError("");
    setNote("");
    try {
      apply(await api.put<View>("/api/v1/admin/settings/playback", draft));
      setNote(t("Saved. New streams use these settings."));
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
    }
  }

  async function test() {
    setBusy("test");
    setError("");
    try {
      apply(await api.post<View>("/api/v1/admin/playback/detect"));
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy("");
    }
  }

  if (!view || !draft) return <Alert>{error}</Alert>;
  const d = view.detection;
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Transcoding")}</h2>
        <span className="badge muted-badge">{t("Now: {name}", { name: backendName(view.current) })}</span>
      </div>
      <p className="muted small">
        {t("Files a device cannot play as they are get converted on the fly. A graphics card does this far faster than the processor.")}
      </p>
      <form onSubmit={save}>
        <Field label={t("Hardware acceleration")}>
          <select value={draft.hwaccel} onChange={(e) => setDraft({ ...draft, hwaccel: e.target.value })}>
            {["auto", "none", "nvenc", "qsv", "vaapi", "videotoolbox"].map((k) => (
              <option key={k} value={k}>
                {backendName(k)}
              </option>
            ))}
          </select>
        </Field>
        <div className="grid2">
          <Field label={t("Graphics device")} hint={t("For Quick Sync and VA-API on Linux")}>
            <input value={draft.device} onChange={(e) => setDraft({ ...draft, device: e.target.value })} />
          </Field>
          <Field label={t("Simultaneous conversions")} hint={t("0 means no limit")}>
            <input
              type="number"
              min={0}
              max={64}
              value={draft.maxTranscodes}
              onChange={(e) => setDraft({ ...draft, maxTranscodes: Number(e.target.value) })}
            />
          </Field>
        </div>
        <label className="check">
          <input type="checkbox" checked={draft.trickplay} onChange={(e) => setDraft({ ...draft, trickplay: e.target.checked })} />{" "}
          {t("Make seek preview thumbnails")}
        </label>
        <label className="check">
          <input type="checkbox" checked={draft.markers} onChange={(e) => setDraft({ ...draft, markers: e.target.checked })} />{" "}
          {t("Find intros and credits")} {view.fingerprinting ? "" : t("(chapter names only: this FFmpeg has no Chromaprint)")}
        </label>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy !== ""}>
            {busy === "save" ? t("Saving…") : t("Save")}
          </button>
          <button type="button" disabled={busy !== ""} onClick={() => void test()}>
            {busy === "test" ? t("Testing…") : t("Test hardware again")}
          </button>
        </div>
      </form>
      <h3 className="subhead">{t("What works on this server")}</h3>
      {!d ? (
        <p className="muted small">{t("Not tested yet. The test runs at startup and takes a few seconds.")}</p>
      ) : (
        <>
          <ul className="list compact">
            <li>
              <span className="grow">{backendName("software")}</span>
              <span className="badge ok-badge">{t("works")}</span>
            </li>
            {d.backends.map((b) => (
              <li key={b.backend}>
                <span className="grow">
                  {backendName(b.backend)}
                  {b.encode && (
                    <span className="muted small">
                      {" "}
                      ·{" "}
                      {t("decodes {codecs}", {
                        codecs:
                          Object.keys(b.decode)
                            .filter((k) => b.decode[k])
                            .map((k) => k.replace("hevc10", "HEVC 10-bit").toUpperCase())
                            .join(", ") || t("nothing"),
                      })}
                    </span>
                  )}
                  {!b.encode && b.error && <div className="muted small path">{b.error}</div>}
                </span>
                {b.encode ? <span className="badge ok-badge">{t("works")}</span> : <span className="badge muted-badge">{t("not available")}</span>}
              </li>
            ))}
          </ul>
          <p className="muted small">
            {d.version},{" "}
            {view.ffmpegBundled ? (
              t("the copy that came with Muncher")
            ) : (
              <>
                {t("from")} <span className="path">{d.ffmpeg}</span>
              </>
            )}
            . {t("Tested {when}.", { when: relative(d.testedAt) })}
          </p>
        </>
      )}
    </section>
  );
}

export function Streams() {
  const [list, setList] = useState<Session[]>([]);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api
      .get<Session[]>("/api/v1/admin/playback/sessions")
      .then(setList)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    load();
    const timer = window.setInterval(load, 3000);
    return () => window.clearInterval(timer);
  }, [load]);

  async function stop(s: Session) {
    if (!confirm(t("Stop {user}'s stream of {title}?", { user: s.username, title: s.itemTitle }))) return;
    await api.del(`/api/v1/admin/playback/sessions/${s.id}`).catch((e) => setError(message(e)));
    load();
  }

  return (
    <section className="panel">
      <h2>
        {t("Streams now")} <span className="live" title={t("Updates every few seconds")} />
      </h2>
      <Alert>{error}</Alert>
      {list.length === 0 && <p className="muted small">{t("Nothing is being converted. Direct play does not appear here.")}</p>}
      <ul className="list">
        {list.map((s) => (
          <li key={s.id}>
            <div className="grow">
              <Link to={`/item/${s.itemId}`}>
                <strong>{s.itemTitle}</strong>
              </Link>{" "}
              <span className="muted small">· {s.username}</span>
              <div className="small">
                {s.method === "remux" ? t("Direct stream") : t("Converting on {name}", { name: backendName(s.backend) })} · {s.reasons.map(reasonName).join(", ")}
              </div>
              <div className="muted small">
                {t("at {position} s, ready to {encoded} s", { position: Math.round(s.positionSeconds), encoded: Math.round(s.encodedSeconds) })}
                {s.paused ? ` · ${t("waiting for the viewer")}` : ""}
                {!s.running ? ` · ${t("idle")}` : ""}
              </div>
              {s.fellBack && <div className="small error">{t("Hardware failed, using the processor: {error}", { error: s.fellBack })}</div>}
              {s.lastError && <div className="small error">{s.lastError}</div>}
            </div>
            <button className="small danger" onClick={() => void stop(s)}>
              {t("Stop")}
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

export function History() {
  const [list, setList] = useState<Play[]>([]);
  useEffect(() => {
    api
      .get<Play[]>("/api/v1/admin/playback/history?limit=10")
      .then(setList)
      .catch(() => undefined);
  }, []);
  if (list.length === 0) return null;
  return (
    <section className="panel">
      <h2>{t("Recently played")}</h2>
      <ul className="list compact">
        {list.map((p) => (
          <li key={p.id}>
            <span className="grow">
              <Link to={`/item/${p.itemId}`}>{p.itemTitle}</Link> <span className="muted small">· {p.username}</span>
              <div className="muted small">
                {p.method === "direct" ? t("Direct play") : p.method === "remux" ? t("Direct stream") : t("Converted ({name})", { name: backendName(p.backend) })}
                {p.reasons.length > 0 ? ` · ${p.reasons.map(reasonName).join(", ")}` : ""}
              </div>
            </span>
            <span className="muted small">{relative(p.startedAt)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
