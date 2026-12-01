import { useCallback, useEffect, useState } from "react";
import { api, type Device } from "../api";
import { Alert } from "../components";
import { when } from "../format";

export function AccountPage() {
  return (
    <>
      <h1>Your account</h1>
      <div className="columns">
        <Devices />
      </div>
    </>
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
      setError(e instanceof Error ? e.message : String(e));
    }
  }

  return (
    <section className="panel">
      <h2>Your devices</h2>
      <Alert>{error}</Alert>
      {devices === null ? (
        <p className="muted">Loading…</p>
      ) : (
        <ul className="list">
          {devices.map((d) => (
            <li key={d.id}>
              <div>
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
