import { useEffect, useState, type FormEvent } from "react";
import { api } from "../api";
import { Alert, Field } from "../components";
import { t } from "../i18n";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Device = { name: string; client: string; platform: string };

/** Approve a TV (or another device without a keyboard) that shows a code. */
export function LinkPage() {
  // A TV's QR code opens /link?code=XXXX-XXXX, so the code is already filled in. A link can
  // also come from someone else (device-code phishing), so a code that came from a link is
  // shown again with a warning before it can be approved, and is taken out of the address.
  const [linked] = useState(() => new URLSearchParams(window.location.search).get("code") ?? "");
  const [code, setCode] = useState(linked);
  useEffect(() => {
    if (linked) window.history.replaceState(window.history.state, "", window.location.pathname);
  }, [linked]);
  const fromLink = linked !== "" && code === linked;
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
        <h1>{t("Link a device")}</h1>
        {done === "approved" ? (
          <>
            <Alert kind="ok">
              {t("{device} is signed in as you. It continues on its own in a few seconds.", { device: device?.name || t("The device") })}
            </Alert>
            <Link to="/account" className="button">
              {t("Back to your account")}
            </Link>
          </>
        ) : done === "declined" ? (
          <Alert kind="info">{t("Declined. The device was not signed in.")}</Alert>
        ) : device ? (
          <>
            <p>
              {t("Sign in {device} as you?", {
                device: (device.name || t("this device")) + (device.client ? ` (${device.client}${device.platform ? `, ${device.platform}` : ""})` : ""),
              })}
            </p>
            <p className="muted small">{t("Only approve a device you are looking at. It will see what your account sees.")}</p>
            {fromLink && (
              <Alert kind="info">
                {t("This code came from a link. Sign in only if {code} is the code on the screen of a TV in front of you right now.", { code })}
              </Alert>
            )}
            <Alert>{error}</Alert>
            <div className="actions">
              <button className="primary" disabled={busy} onClick={() => void decide(true)}>
                {t("Sign it in")}
              </button>
              <button disabled={busy} onClick={() => void decide(false)}>
                {t("Decline")}
              </button>
            </div>
          </>
        ) : (
          <form onSubmit={lookup}>
            <p className="muted">{t("Enter the code shown on the TV.")}</p>
            <Field label={t("Code")}>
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
              {t("Continue")}
            </button>
          </form>
        )}
      </section>
    </div>
  );
}
