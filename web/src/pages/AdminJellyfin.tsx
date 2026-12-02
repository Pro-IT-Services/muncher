import { useEffect, useState, type FormEvent } from "react";
import { api } from "../api";
import { Alert, Field } from "../components";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type JellyfinSettings = {
  enabled: boolean;
  port: number;
  running: boolean;
  address?: string;
  error?: string;
  fromEnv: boolean;
  version: string;
};

/** Apps made for Jellyfin, through the compatible API on its own port. */
export function JellyfinPanel() {
  const [st, setSt] = useState<JellyfinSettings | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [port, setPort] = useState(8096);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  const apply = (s: JellyfinSettings) => {
    setSt(s);
    setEnabled(s.enabled);
    setPort(s.port);
  };
  useEffect(() => {
    api
      .get<JellyfinSettings>("/api/v1/admin/settings/jellyfin")
      .then(apply)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNote("");
    try {
      const s = await api.put<JellyfinSettings>("/api/v1/admin/settings/jellyfin", { enabled, port });
      apply(s);
      setNote(s.running ? "Running." : s.enabled ? "" : "Switched off.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  if (!st) return <Alert>{error}</Alert>;
  const host = window.location.hostname;
  const shownPort = st.address ? st.address.split(":").pop() : String(st.port);
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Apps for Jellyfin</h2>
        {st.running ? <span className="badge ok-badge">Running</span> : <span className="badge muted-badge">Off</span>}
      </div>
      <p className="muted small">
        Phones, tablets and TVs can use apps made for Jellyfin to watch from this server: Findroid (Android), Swiftfin (iPhone,
        iPad, Apple TV), Infuse (Apple) and Jellyfin for Android TV and Fire TV. They connect to a separate port and see the same
        libraries, age limits, watch state and favourites as here. Muncher answers as Jellyfin {st.version} does, for the parts these
        apps use; live TV, music, SyncPlay and the official Jellyfin web and phone apps (which need Jellyfin's own web interface) do
        not work.
      </p>
      {st.fromEnv ? (
        <p className="muted small">Set on the server with MUNCHER_JELLYFIN_LISTEN{st.address ? ` (${st.address})` : ""}.</p>
      ) : (
        <form onSubmit={save}>
          <label className="check">
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> Let apps for Jellyfin connect
          </label>
          <div className="grid2">
            <Field label="Port" hint="8096 is what the apps try first. Open it in your firewall or reverse proxy for use outside home.">
              <input type="number" min={1} max={65535} value={port} onChange={(e) => setPort(Math.floor(Number(e.target.value) || 0))} />
            </Field>
          </div>
          <Alert>{error || st.error}</Alert>
          <Alert kind="ok">{note}</Alert>
          <div className="actions">
            <button className="primary" disabled={busy}>
              Save
            </button>
          </div>
        </form>
      )}
      {st.running && (
        <>
          <h3 className="small-head">In the app</h3>
          <dl className="tech">
            <dt>Server</dt>
            <dd className="path">
              http://{host}:{shownPort}
            </dd>
            <dt>Sign in</dt>
            <dd>
              With a Muncher user name and password, or on a TV with Quick Connect: enter the code the TV shows under Account → Link
              a TV, or in another signed-in app.
            </dd>
          </dl>
          <p className="muted small">Apps on the same network may also find the server by themselves.</p>
        </>
      )}
    </section>
  );
}

type CastSettings = { enabled: boolean; address: string };

/** Casting to Chromecast from the web player. */
export function CastPanel() {
  const [st, setSt] = useState<CastSettings | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  useEffect(() => {
    api
      .get<CastSettings>("/api/v1/admin/settings/cast")
      .then(setSt)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!st) return;
    setError("");
    setNote("");
    try {
      setSt(await api.put<CastSettings>("/api/v1/admin/settings/cast", st));
      setNote("Saved. Open the player again to see the Cast button.");
    } catch (err) {
      setError(message(err));
    }
  }

  if (!st) return <Alert>{error}</Alert>;
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Casting</h2>
        {st.enabled ? <span className="badge ok-badge">On</span> : <span className="badge muted-badge">Off</span>}
      </div>
      <p className="muted small">
        Send what plays in the web player to a Chromecast or Google TV. This loads Google's Cast script in the browsers of
        everyone who uses the player, which is why it is off until you turn it on. It works in Chrome on pages opened over
        https:// (or on localhost), and the Chromecast must be able to reach this server at the address below.
      </p>
      <form onSubmit={save}>
        <label className="check">
          <input type="checkbox" checked={st.enabled} onChange={(e) => setSt({ ...st, enabled: e.target.checked })} /> Allow casting
        </label>
        <Field label="Address for Chromecasts" hint="Optional, e.g. http://192.168.1.10:8585. Empty uses the address people open Muncher with.">
          <input value={st.address} onChange={(e) => setSt({ ...st, address: e.target.value })} spellCheck={false} />
        </Field>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">Save</button>
        </div>
      </form>
    </section>
  );
}
