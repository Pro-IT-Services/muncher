import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Device, type User } from "../api";
import { Alert, Field } from "../components";
import { relative, when } from "../format";
import { Link } from "../router";
import { DownloadsPanel } from "./Downloads";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export type Prefs = { audioLanguage: string; subtitleLanguage: string; subtitleMode: "off" | "forced" | "always" };

export function AccountPage({ user, onChanged }: { user: User; onChanged: () => void }) {
  return (
    <>
      <h1>Your account</h1>
      <div className="columns">
        <div className="stack">
          <Profile user={user} onChanged={onChanged} />
          <Password />
        </div>
        <div className="stack">
          <Preferences />
          <Devices />
        </div>
      </div>
      <DownloadsPanel />
      <h2 className="section-title">What you watched</h2>
      <History />
    </>
  );
}

function Profile({ user, onChanged }: { user: User; onChanged: () => void }) {
  const [name, setName] = useState(user.displayName);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      await api.patch("/api/v1/me", { displayName: name });
      setNote("Saved.");
      onChanged();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>Profile</h2>
      <form onSubmit={save}>
        <Field label="Display name" hint={`You sign in as ${user.username}.`}>
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
        </Field>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          Save
        </button>
      </form>
    </section>
  );
}

function Password() {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setNote("");
    try {
      await api.post("/api/v1/me/password", { currentPassword: current, newPassword: next });
      setCurrent("");
      setNext("");
      setNote("Password changed. Your other devices were signed out.");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>Password</h2>
      <form onSubmit={save}>
        <Field label="Current password">
          <input type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
        </Field>
        <Field label="New password" hint="At least 10 characters. Your other devices will be signed out.">
          <input type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} required minLength={10} />
        </Field>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          Change password
        </button>
      </form>
    </section>
  );
}

const LANGUAGES: [string, string][] = [
  ["", "The file's default"],
  ["en", "English"],
  ["sk", "Slovak"],
  ["cs", "Czech"],
  ["de", "German"],
  ["fr", "French"],
  ["es", "Spanish"],
  ["it", "Italian"],
  ["pl", "Polish"],
  ["hu", "Hungarian"],
  ["ja", "Japanese"],
];

function Preferences() {
  const [prefs, setPrefs] = useState<Prefs | null>(null);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    api.get<Prefs>("/api/v1/me/prefs").then(setPrefs).catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      setPrefs(await api.put<Prefs>("/api/v1/me/prefs", prefs));
      setNote("Saved. Used the next time you press play.");
    } catch (err) {
      setError(message(err));
    }
  }
  if (!prefs) return <Alert>{error}</Alert>;
  return (
    <section className="panel">
      <h2>Playback</h2>
      <form onSubmit={save}>
        <Field label="Audio language">
          <select value={prefs.audioLanguage} onChange={(e) => setPrefs({ ...prefs, audioLanguage: e.target.value })}>
            {LANGUAGES.map(([code, name]) => (
              <option key={code} value={code}>
                {name}
              </option>
            ))}
          </select>
        </Field>
        <div className="grid2">
          <Field label="Subtitles">
            <select value={prefs.subtitleMode} onChange={(e) => setPrefs({ ...prefs, subtitleMode: e.target.value as Prefs["subtitleMode"] })}>
              <option value="off">Off</option>
              <option value="forced">Only forced (signs, foreign dialogue)</option>
              <option value="always">Always</option>
            </select>
          </Field>
          <Field label="Subtitle language">
            <select value={prefs.subtitleLanguage} onChange={(e) => setPrefs({ ...prefs, subtitleLanguage: e.target.value })}>
              {LANGUAGES.map(([code, name]) => (
                <option key={code} value={code}>
                  {code === "" ? "Any" : name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          Save
        </button>
      </form>
    </section>
  );
}

function Devices() {
  const [devices, setDevices] = useState<Device[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<Device[]>("/api/v1/me/devices")
      .then(setDevices)
      .catch((e) => setError(String(e.message ?? e)));
  }, []);
  useEffect(load, [load]);

  async function remove(d: Device) {
    if (!confirm(`Sign out "${d.name}"? It will need to sign in again.`)) return;
    try {
      await api.del(`/api/v1/me/devices/${encodeURIComponent(d.id)}`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Your devices</h2>
        <Link to="/link" className="button small">
          Link a TV
        </Link>
      </div>
      <Alert>{error}</Alert>
      {devices === null ? (
        <p className="muted">Loading…</p>
      ) : (
        <ul className="list">
          {devices.map((d) => (
            <li key={d.id}>
              <div className="grow">
                <strong>{d.name}</strong>
                {d.current && <span className="badge">This device</span>}
                <div className="muted small">
                  {d.client} {d.clientVersion} · last seen {when(d.lastSeenAt)} from {d.lastIp}
                </div>
              </div>
              {!d.current && (
                <button className="small" onClick={() => void remove(d)}>
                  Sign out
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

type Play = { id: string; itemId: string; itemTitle: string; showTitle?: string; startedAt: string; method: string };

function History() {
  const [plays, setPlays] = useState<Play[] | null>(null);
  useEffect(() => {
    api
      .get<Play[]>("/api/v1/me/history?limit=50")
      .then(setPlays)
      .catch(() => setPlays([]));
  }, []);
  if (plays === null) return <p className="muted">Loading…</p>;
  if (plays.length === 0) return <p className="muted">Nothing yet.</p>;
  return (
    <section className="panel">
      <ul className="list compact">
        {plays.map((p) => (
          <li key={p.id}>
            <span className="grow">
              <Link to={`/item/${p.itemId}`}>{p.showTitle ? `${p.showTitle} · ${p.itemTitle}` : p.itemTitle}</Link>
            </span>
            <span className="muted small">{relative(p.startedAt)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
