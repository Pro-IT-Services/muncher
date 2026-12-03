import { useCallback, useEffect, useState, type FormEvent } from "react";
import { ArrowDownIcon, ArrowUpIcon } from "@phosphor-icons/react";
import { api } from "../api";
import { Alert, Field, ask } from "../components";
import { count, relative, reasonName } from "../format";
import { Link } from "../router";
import { N_, t } from "../i18n";
import { DEFAULT_SUBTITLE_STYLE, type SubtitleStyle } from "../subtitleStyle";
import { SubtitleStyleEditor } from "./SubtitleStyleEditor";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type DeviceSetting = { id: string; enabled: boolean; maxStreams: number };
type Settings = { hwaccel: string; maxTranscodes: number; trickplay: boolean; markers: boolean; devices: DeviceSetting[]; subtitles: SubtitleStyle };
type Result = {
  backend: string;
  encode: boolean;
  encodes: Record<string, boolean>;
  decode: Record<string, boolean>;
  toneMap: boolean;
  placebo?: boolean; // tone maps with libplacebo on Vulkan
  fps?: number;
  error?: string;
};
type Device = {
  id: string;
  name: string;
  vendor: string;
  builtIn: boolean;
  node?: string;
  results: Result[];
  enabled: boolean;
  maxStreams: number;
  streams: number;
};
type View = {
  settings: Settings;
  current: string;
  currentDevice?: string;
  fingerprinting: boolean;
  ffmpegBundled?: boolean; // the FFmpeg in use came with Muncher
  detection?: { ffmpeg: string; version: string; testedAt: string; softwareFps?: number };
  devices?: Device[]; // in the order streams try them
};
type Session = {
  id: string;
  username: string;
  itemId: string;
  itemTitle: string;
  method: string;
  reasons: string[];
  backend: string;
  gpu?: string; // the graphics device converting it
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
  amf: N_("AMD AMF"),
  v4l2m2m: N_("V4L2 (ARM boards)"),
  software: N_("Processor"),
  copy: N_("Video unchanged"),
};

/** A backend's name in the viewer's language. */
const backendName = (k: string) => (NAMES[k] ? t(NAMES[k]) : k);

const CODECS: Record<string, string> = { h264: "H.264", hevc: "HEVC", hevc10: N_("HEVC 10-bit"), av1: "AV1" };

/** "H.264, HEVC, HEVC 10-bit" for the codecs marked true. */
const codecList = (m: Record<string, boolean>) =>
  Object.keys(CODECS)
    .filter((k) => m[k])
    .map((k) => (k === "hevc10" ? t(CODECS[k]) : CODECS[k]))
    .join(", ");

export function PlaybackSettings() {
  const [view, setView] = useState<View | null>(null);
  const [draft, setDraft] = useState<Settings | null>(null);
  const [devices, setDevices] = useState<Device[]>([]);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState<"" | "save" | "test">("");

  const apply = (v: View) => {
    setView(v);
    setDraft(v.settings);
    setDevices(v.devices ?? []);
  };
  useEffect(() => {
    api
      .get<View>("/api/v1/admin/settings/playback")
      .then(apply)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!draft) return;
    setBusy("save");
    setError("");
    setNote("");
    try {
      const order = devices.map((d) => ({ id: d.id, enabled: d.enabled, maxStreams: d.maxStreams }));
      apply(await api.put<View>("/api/v1/admin/settings/playback", { ...draft, devices: order }));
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

  function change(i: number, d: Partial<Device>) {
    setDevices(devices.map((x, k) => (k === i ? { ...x, ...d } : x)));
    setNote("");
  }
  function move(i: number, by: number) {
    const next = [...devices];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    setDevices(next);
    setNote("");
  }

  if (!view || !draft) return <Alert>{error}</Alert>;
  const d = view.detection;
  const now = view.current === "software" ? backendName("software") : view.currentDevice || backendName(view.current);
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Transcoding")}</h2>
        <span className="badge muted-badge">{t("Now: {name}", { name: now })}</span>
      </div>
      <p className="muted small">
        {t("Files a device cannot play as they are get converted on the fly. A graphics card does this far faster than the processor.")}
      </p>
      <form onSubmit={save}>
        <div className="grid2">
          <Field label={t("Hardware acceleration")}>
            <select value={draft.hwaccel} onChange={(e) => setDraft({ ...draft, hwaccel: e.target.value })}>
              {["auto", "none", "nvenc", "qsv", "vaapi", "amf", "videotoolbox", "v4l2m2m"].map((k) => (
                <option key={k} value={k}>
                  {backendName(k)}
                </option>
              ))}
            </select>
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

        <h3 className="subhead">{t("Graphics devices")}</h3>
        <p className="muted small">
          {t(
            "Each stream goes to the first device in this list that can both decode and encode it and has room for another stream. If a device fails, the next one takes over; the processor is always last.",
          )}
        </p>
        {!d ? (
          <p className="muted small">{t("Not tested yet. The test runs at startup and takes a few seconds.")}</p>
        ) : (
          <ol className="gpu-list">
            {devices.map((dev, i) => {
              const works = dev.results.filter((r) => r.encode);
              const failed = dev.results.find((r) => !r.encode && r.error);
              return (
                <li key={dev.id} className={dev.enabled && works.length > 0 ? "" : "off"}>
                  <div className="gpu-head">
                    <strong>{dev.name}</strong>
                    <span className="badge muted-badge">{dev.builtIn ? t("Built-in graphics") : t("Graphics card")}</span>
                    {works.length > 0 ? (
                      <span className="badge ok-badge">{t("works")}</span>
                    ) : (
                      <span className="badge danger-badge">{t("not available")}</span>
                    )}
                    {dev.streams > 0 && <span className="badge warn-badge">{count(dev.streams, "stream")}</span>}
                    <span className="spacer" />
                    <span className="place-moves">
                      <button
                        type="button"
                        className="icon-btn"
                        disabled={i === 0}
                        onClick={() => move(i, -1)}
                        aria-label={t("Move {name} up", { name: dev.name })}
                        title={t("Move up")}
                      >
                        <ArrowUpIcon aria-hidden />
                      </button>
                      <button
                        type="button"
                        className="icon-btn"
                        disabled={i === devices.length - 1}
                        onClick={() => move(i, 1)}
                        aria-label={t("Move {name} down", { name: dev.name })}
                        title={t("Move down")}
                      >
                        <ArrowDownIcon aria-hidden />
                      </button>
                    </span>
                  </div>
                  {works.map((r) => (
                    <div key={r.backend} className="gpu-caps small">
                      <span className="muted">{backendName(r.backend)}:</span>{" "}
                      {t("decodes {codecs}", { codecs: codecList(r.decode) || t("nothing") })} ·{" "}
                      {t("encodes {codecs}", { codecs: codecList(r.encodes) })}
                      {r.toneMap ? ` · ${r.placebo ? t("HDR and Dolby Vision to SDR on the device (libplacebo)") : t("HDR to SDR on the device")}` : ""}
                      {r.fps ? ` · ${t("{fps} frames/s at 1080p", { fps: Math.round(r.fps) })}` : ""}
                    </div>
                  ))}
                  {works.length === 0 && failed && <div className="muted small path">{failed.error}</div>}
                  {works.length > 0 && (
                    <div className="gpu-controls">
                      <label className="check">
                        <input type="checkbox" checked={dev.enabled} onChange={(e) => change(i, { enabled: e.target.checked })} />{" "}
                        {t("Use for conversions")}
                      </label>
                      <label className="gpu-limit small">
                        {t("Streams at once")}{" "}
                        <input
                          type="number"
                          min={0}
                          max={64}
                          value={dev.maxStreams}
                          onChange={(e) => change(i, { maxStreams: Number(e.target.value) })}
                        />{" "}
                        <span className="muted">{t("0 means no limit")}</span>
                      </label>
                    </div>
                  )}
                </li>
              );
            })}
            <li className="gpu-cpu">
              <div className="gpu-head">
                <strong>{backendName("software")}</strong>
                <span className="badge ok-badge">{t("works")}</span>
              </div>
              <div className="muted small">
                {t("Always last: decodes and encodes everything.")}
                {d.softwareFps ? ` ${t("{fps} frames/s at 1080p", { fps: Math.round(d.softwareFps) })}` : ""}
              </div>
            </li>
          </ol>
        )}

        <label className="check">
          <input type="checkbox" checked={draft.trickplay} onChange={(e) => setDraft({ ...draft, trickplay: e.target.checked })} />{" "}
          {t("Make seek preview thumbnails")}
        </label>
        <label className="check">
          <input type="checkbox" checked={draft.markers} onChange={(e) => setDraft({ ...draft, markers: e.target.checked })} />{" "}
          {t("Find intros and credits")} {view.fingerprinting ? "" : t("(chapter names only: this FFmpeg has no Chromaprint)")}
        </label>
        <h3>{t("Subtitles")}</h3>
        <p className="muted small">{t("How subtitles look for everyone who has not chosen their own look in their account.")}</p>
        <SubtitleStyleEditor value={draft.subtitles ?? DEFAULT_SUBTITLE_STYLE} onChange={(s) => setDraft({ ...draft, subtitles: s })} />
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
      {d && (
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
    if (!(await ask(t("Stop {user}'s stream of {title}?", { user: s.username, title: s.itemTitle })))) return;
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
                {s.method === "remux"
                  ? t("Direct stream")
                  : t("Converting on {name}", { name: s.gpu ? `${s.gpu} (${backendName(s.backend)})` : backendName(s.backend) })}{" "}
                · {s.reasons.map(reasonName).join(", ")}
              </div>
              <div className="muted small">
                {t("at {position} s, ready to {encoded} s", { position: Math.round(s.positionSeconds), encoded: Math.round(s.encodedSeconds) })}
                {s.paused ? ` · ${t("waiting for the viewer")}` : ""}
                {!s.running ? ` · ${t("idle")}` : ""}
              </div>
              {s.fellBack && <div className="small error">{t("A graphics device failed and the next one took over: {error}", { error: s.fellBack })}</div>}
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
