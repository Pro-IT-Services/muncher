import { useState, type FormEvent } from "react";
import { api } from "../api";
import { Alert, Field } from "../components";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Device = { name: string; client: string; platform: string };

/** Approve a TV (or another device without a keyboard) that shows a code. */
export function LinkPage() {
  const [code, setCode] = useState("");
  const [device, setDevice] = useState<Device | null>(null);
  const [done, setDone] = useState<"" | "approved" | "declined">("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function lookup(e: FormEvent) {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      const r = await api.post<{ device: Device }>("/api/v1/auth/device/decide", { userCode: code });
      setDevice(r.device);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function decide(approve: boolean) {
    setBusy(true);
    try {
      await api.post("/api/v1/auth/device/decide", { userCode: code, approve });
      setDone(approve ? "approved" : "declined");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="center-page">
      <section className="panel narrow-panel">
        <h1>Link a device</h1>
        {done === "approved" ? (
          <>
            <Alert kind="ok">{device?.name || "The device"} is signed in as you. It continues on its own in a few seconds.</Alert>
            <Link to="/account" className="button">
              Back to your account
            </Link>
          </>
        ) : done === "declined" ? (
          <Alert kind="info">Declined. The device was not signed in.</Alert>
        ) : device ? (
          <>
            <p>
              Sign in <strong>{device.name || "this device"}</strong>
              {device.client ? ` (${device.client}${device.platform ? `, ${device.platform}` : ""})` : ""} as you?
            </p>
            <p className="muted small">Only approve a device you are looking at. It will see what your account sees.</p>
            <Alert>{error}</Alert>
            <div className="actions">
              <button className="primary" disabled={busy} onClick={() => void decide(true)}>
                Sign it in
              </button>
              <button disabled={busy} onClick={() => void decide(false)}>
                Decline
              </button>
            </div>
          </>
        ) : (
          <form onSubmit={lookup}>
            <p className="muted">Enter the code shown on the TV.</p>
            <Field label="Code">
              <input
                className="code-input"
                value={code}
                onChange={(e) => setCode(e.target.value.toUpperCase())}
                placeholder="BDFG-HJKL"
                autoComplete="off"
                autoCapitalize="characters"
                spellCheck={false}
                maxLength={12}
                required
                autoFocus
              />
            </Field>
            <Alert>{error}</Alert>
            <button type="submit" className="primary" disabled={busy}>
              Continue
            </button>
          </form>
        )}
      </section>
    </div>
  );
}
