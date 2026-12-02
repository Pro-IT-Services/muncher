import { useState, type FormEvent } from "react";
import { api, browserDevice, type SystemInfo } from "../api";
import { Alert, Field, Logo } from "../components";
import { t } from "../i18n";

export function Login(props: { info: SystemInfo; notice?: string; onSignedIn: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/api/v1/auth/login", {
        username: username.trim(),
        password,
        device: browserDevice(),
        useCookie: true,
      });
      props.onSignedIn();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  }

  return (
    <div className="center">
      <form className="card narrow" onSubmit={submit}>
        <Logo />
        <h1>{t("Sign in")}</h1>
        <Alert kind="info">{props.notice}</Alert>
        <Field label={t("Username")}>
          <input
            autoFocus
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            autoComplete="username"
            required
          />
        </Field>
        <Field label={t("Password")}>
          <input
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
            required
          />
        </Field>
        <Alert>{error}</Alert>
        <div className="actions">
          <span className="spacer" />
          <button className="primary" disabled={busy}>
            {busy ? t("Signing in…") : t("Sign in")}
          </button>
        </div>
        <p className="footnote muted">Muncher {props.info.version}</p>
      </form>
    </div>
  );
}
