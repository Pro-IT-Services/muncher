import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type ItemDetail } from "../api";
import { Alert, Field } from "../components";
import { useLiveEvent } from "../events";
import { bytes } from "../format";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export type DownloadCopy = {
  id: string;
  itemId: string;
  title: string;
  quality: string;
  state: "queued" | "converting" | "ready" | "failed" | "expired";
  progress: number;
  size?: number;
  error?: string;
  fileName: string;
  createdAt: string;
  expiresAt?: string;
};

export type MyDownloads = { files: boolean; copies: boolean; keepDays: number; qualities: string[]; items: DownloadCopy[] };

export function useMyDownloads() {
  const [d, setD] = useState<MyDownloads | null>(null);
  const load = useCallback(() => {
    api
      .get<MyDownloads>("/api/v1/me/downloads")
      .then(setD)
      .catch(() => undefined);
  }, []);
  useEffect(load, [load]);
  useLiveEvent("download", load);
  return { downloads: d, reload: load };
}

const QUALITY_HINT: Record<string, string> = { "1080p": "best", "720p": "phones and tablets", "480p": "smallest" };

/** Take a title along: the file as it is, or a smaller copy made on the server. */
export function DownloadDialog({ item, versionIndex, onClose }: { item: ItemDetail; versionIndex: number; onClose: () => void }) {
  const { downloads } = useMyDownloads();
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const version = item.versions?.[versionIndex];
  const file = version?.files.find((f) => !f.missing);

  async function copy(quality: string) {
    setBusy(true);
    setError("");
    try {
      await api.post(`/api/v1/items/${item.id}/downloads`, { versionId: version?.id ?? "", quality });
      setNote(`Making a ${quality} copy. It appears under Your account → Downloads when it is ready.`);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="card modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-label="Download">
        <h2>Download {item.title}</h2>
        {!downloads ? (
          <p className="muted">Loading…</p>
        ) : !downloads.files ? (
          <p className="muted">Your account may not download.</p>
        ) : (
          <>
            {file && (
              <div className="field">
                <span className="field-label">As it is</span>
                <div className="actions">
                  <a className="button" href={`/api/v1/files/${file.id}/download`} download>
                    Original file ({file.container.toUpperCase()}, {bytes(file.size)})
                  </a>
                </div>
              </div>
            )}
            {downloads.copies && (
              <div className="field">
                <span className="field-label">A smaller copy</span>
                <span className="field-hint">
                  Plays on almost anything (H.264, stereo). Made on the server first, then kept for {downloads.keepDays} days.
                </span>
                <div className="actions">
                  {downloads.qualities.map((q) => (
                    <button key={q} disabled={busy} onClick={() => void copy(q)}>
                      {q} <span className="muted small">({QUALITY_HINT[q] ?? ""})</span>
                    </button>
                  ))}
                </div>
              </div>
            )}
          </>
        )}
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <span className="spacer" />
          <button onClick={onClose}>Close</button>
        </div>
      </div>
    </div>
  );
}

/** The signed-in user's copies, on the account page. */
export function DownloadsPanel() {
  const { downloads, reload } = useMyDownloads();
  const [error, setError] = useState("");
  if (!downloads || (!downloads.files && downloads.items.length === 0)) return null;

  async function remove(d: DownloadCopy) {
    try {
      await api.del(`/api/v1/downloads/${d.id}`);
      reload();
    } catch (e) {
      setError(message(e));
    }
  }

  const label = (d: DownloadCopy) => {
    switch (d.state) {
      case "queued":
        return "Waiting";
      case "converting":
        return `Making… ${Math.round(d.progress * 100)}%`;
      case "ready":
        return d.size ? bytes(d.size) : "Ready";
      case "failed":
        return "Failed";
      case "expired":
        return "Removed after its time";
    }
  };
  return (
    <section className="panel">
      <h2>Downloads</h2>
      {downloads.items.length === 0 ? (
        <p className="muted small">
          Nothing yet. Use Download on a movie or episode to take the file, or a smaller copy, with you.
        </p>
      ) : (
        <ul className="list compact">
          {downloads.items.map((d) => (
            <li key={d.id}>
              <span className="grow">
                <Link to={`/item/${d.itemId}`}>{d.title}</Link>{" "}
                <span className={d.state === "failed" ? "small error" : "muted small"} title={d.error}>
                  · {label(d)}
                </span>
                {d.state === "converting" && (
                  <div className="progress small-bar">
                    <div style={{ width: `${d.progress * 100}%` }} />
                  </div>
                )}
              </span>
              {d.state === "ready" && (
                <a className="button small" href={`/api/v1/downloads/${d.id}/file`} download>
                  Save
                </a>
              )}
              <button className="small" onClick={() => void remove(d)}>
                Remove
              </button>
            </li>
          ))}
        </ul>
      )}
      <Alert>{error}</Alert>
    </section>
  );
}

type DownloadSettings = {
  enabled: boolean;
  usersCan: boolean;
  childrenCan: boolean;
  converted: boolean;
  keepDays: number;
  maxCopiesPerUser: number;
};

/** Who may download, for admins. */
export function DownloadSettingsPanel() {
  const [st, setSt] = useState<DownloadSettings | null>(null);
  const [ffmpeg, setFfmpeg] = useState(true);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  useEffect(() => {
    api
      .get<{ settings: DownloadSettings; ffmpeg: boolean }>("/api/v1/admin/settings/downloads")
      .then((r) => {
        setSt(r.settings);
        setFfmpeg(r.ffmpeg);
      })
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!st) return;
    setError("");
    setNote("");
    try {
      const r = await api.put<{ settings: DownloadSettings }>("/api/v1/admin/settings/downloads", st);
      setSt(r.settings);
      setNote("Saved.");
    } catch (err) {
      setError(message(err));
    }
  }

  if (!st) return <Alert>{error}</Alert>;
  const num = (v: string) => Math.floor(Number(v) || 0);
  return (
    <section className="panel">
      <h2>Downloads</h2>
      <p className="muted small">
        People can take titles with them: the file as it is, or a smaller copy (1080p, 720p or 480p) the server makes and keeps in
        the cache folder for a while. Admins can always download.
      </p>
      <form onSubmit={save}>
        <label className="check">
          <input type="checkbox" checked={st.enabled} onChange={(e) => setSt({ ...st, enabled: e.target.checked })} /> Allow downloads
        </label>
        <label className="check indent">
          <input type="checkbox" checked={st.usersCan} onChange={(e) => setSt({ ...st, usersCan: e.target.checked })} /> Adults
        </label>
        <label className="check indent">
          <input type="checkbox" checked={st.childrenCan} onChange={(e) => setSt({ ...st, childrenCan: e.target.checked })} /> Children
        </label>
        <label className="check">
          <input type="checkbox" checked={st.converted} onChange={(e) => setSt({ ...st, converted: e.target.checked })} /> Make smaller
          copies on request{!ffmpeg && " (needs FFmpeg, which was not found)"}
        </label>
        <div className="grid2">
          <Field label="Keep copies for (days)">
            <input type="number" min={1} max={90} value={st.keepDays} onChange={(e) => setSt({ ...st, keepDays: num(e.target.value) })} />
          </Field>
          <Field label="Copies per person">
            <input
              type="number"
              min={1}
              max={500}
              value={st.maxCopiesPerUser}
              onChange={(e) => setSt({ ...st, maxCopiesPerUser: num(e.target.value) })}
            />
          </Field>
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">Save</button>
        </div>
      </form>
    </section>
  );
}
