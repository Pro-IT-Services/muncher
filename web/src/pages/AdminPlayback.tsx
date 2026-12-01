import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "../api";
import { Alert, Field } from "../components";
import { relative } from "../format";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Settings = { hwaccel: string; device: string; maxTranscodes: number; trickplay: boolean; markers: boolean };
type Backend = { backend: string; encode: boolean; decode: Record<string, boolean>; error?: string };
type View = {
  settings: Settings;
  current: string;
  fingerprinting: boolean;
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
  auto: "Automatic (best that works)",
  none: "Off (processor only)",
  nvenc: "NVIDIA NVENC",
  qsv: "Intel Quick Sync",
  vaapi: "VA-API (Intel, AMD)",
  videotoolbox: "Apple VideoToolbox",
  software: "Processor",
  copy: "Copy",
};

export function PlaybackPanels() {
  return (
    <>
      <h2 className="section-title">Playback</h2>
      <div className="columns">
        <PlaybackSettings />
        <div className="stack">
          <Streams />
          <History />
        </div>
      </div>
    </>
  );
}

function PlaybackSettings() {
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
      setNote("Saved. New streams use these settings.");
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
        <h2>Transcoding</h2>
        <span className="badge muted-badge">Now: {NAMES[view.current] ?? view.current}</span>
      </div>
      <p className="muted small">
        Files a device cannot play as they are get converted on the fly. A graphics card does this far faster than the processor.
      </p>
      <form onSubmit={save}>
        <Field label="Hardware acceleration">
          <select value={draft.hwaccel} onChange={(e) => setDraft({ ...draft, hwaccel: e.target.value })}>
            {["auto", "none", "nvenc", "qsv", "vaapi", "videotoolbox"].map((k) => (
              <option key={k} value={k}>
                {NAMES[k]}
              </option>
            ))}
          </select>
        </Field>
        <div className="grid2">
          <Field label="Graphics device" hint="For Quick Sync and VA-API on Linux">
            <input value={draft.device} onChange={(e) => setDraft({ ...draft, device: e.target.value })} />
          </Field>
          <Field label="Simultaneous conversions" hint="0 means no limit">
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
          <input type="checkbox" checked={draft.trickplay} onChange={(e) => setDraft({ ...draft, trickplay: e.target.checked })} /> Make seek
          preview thumbnails
        </label>
        <label className="check">
          <input type="checkbox" checked={draft.markers} onChange={(e) => setDraft({ ...draft, markers: e.target.checked })} /> Find intros and
          credits {view.fingerprinting ? "" : "(chapter names only: this FFmpeg has no Chromaprint)"}
        </label>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy !== ""}>
            {busy === "save" ? "Saving…" : "Save"}
          </button>
          <button type="button" disabled={busy !== ""} onClick={() => void test()}>
            {busy === "test" ? "Testing…" : "Test hardware again"}
          </button>
        </div>
      </form>
      <h3 className="subhead">What works on this server</h3>
      {!d ? (
        <p className="muted small">Not tested yet. The test runs at startup and takes a few seconds.</p>
      ) : (
        <>
          <ul className="list compact">
            <li>
              <span className="grow">{NAMES.software}</span>
              <span className="badge ok-badge">works</span>
            </li>
            {d.backends.map((b) => (
              <li key={b.backend}>
                <span className="grow">
                  {NAMES[b.backend] ?? b.backend}
                  {b.encode && (
                    <span className="muted small">
                      {" "}
                      · decodes {Object.keys(b.decode).filter((k) => b.decode[k]).map((k) => k.replace("hevc10", "HEVC 10-bit").toUpperCase()).join(", ") || "nothing"}
                    </span>
                  )}
                  {!b.encode && b.error && <div className="muted small path">{b.error}</div>}
                </span>
                {b.encode ? <span className="badge ok-badge">works</span> : <span className="badge muted-badge">not available</span>}
              </li>
            ))}
          </ul>
          <p className="muted small">
            {d.version} · tested {relative(d.testedAt)}
          </p>
        </>
      )}
    </section>
  );
}

function Streams() {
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
    const t = window.setInterval(load, 3000);
    return () => window.clearInterval(t);
  }, [load]);

  async function stop(s: Session) {
    if (!confirm(`Stop ${s.username}'s stream of ${s.itemTitle}?`)) return;
    await api.del(`/api/v1/admin/playback/sessions/${s.id}`).catch((e) => setError(message(e)));
    load();
  }

  return (
    <section className="panel">
      <h2>
        Streams now <span className="live" title="Updates every few seconds" />
      </h2>
      <Alert>{error}</Alert>
      {list.length === 0 && <p className="muted small">Nothing is being converted. Direct play does not appear here.</p>}
      <ul className="list">
        {list.map((s) => (
          <li key={s.id}>
            <div className="grow">
              <Link to={`/item/${s.itemId}`}>
                <strong>{s.itemTitle}</strong>
              </Link>{" "}
              <span className="muted small">· {s.username}</span>
              <div className="small">
                {s.method === "remux" ? "Direct stream" : `Converting on ${NAMES[s.backend] ?? s.backend}`} · {s.reasons.join(", ")}
              </div>
              <div className="muted small">
                at {Math.round(s.positionSeconds)} s, ready to {Math.round(s.encodedSeconds)} s{s.paused ? " · waiting for the viewer" : ""}
                {!s.running ? " · idle" : ""}
              </div>
              {s.fellBack && <div className="small error">Hardware failed, using the processor: {s.fellBack}</div>}
              {s.lastError && <div className="small error">{s.lastError}</div>}
            </div>
            <button className="small danger" onClick={() => void stop(s)}>
              Stop
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

function History() {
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
      <h2>Recently played</h2>
      <ul className="list compact">
        {list.map((p) => (
          <li key={p.id}>
            <span className="grow">
              <Link to={`/item/${p.itemId}`}>{p.itemTitle}</Link> <span className="muted small">· {p.username}</span>
              <div className="muted small">
                {p.method === "direct" ? "Direct play" : p.method === "remux" ? "Direct stream" : `Converted (${NAMES[p.backend] ?? p.backend})`}
                {p.reasons.length > 0 ? ` · ${p.reasons.join(", ")}` : ""}
              </div>
            </span>
            <span className="muted small">{relative(p.startedAt)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
