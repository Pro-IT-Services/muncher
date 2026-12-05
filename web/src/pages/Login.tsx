import { useState, type FormEvent } from "react";
import { api, ApiError, browserDevice, type SystemInfo } from "../api";
import { Alert, Field, Logo } from "../components";
import { t } from "../i18n";
import { SSOSignIn } from "./SSO";

export function Login(props: { info: SystemInfo; notice?: string; onSignedIn: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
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
        code: needsCode ? code.trim() : undefined,
        device: browserDevice(),
        useCookie: true,
      });
      props.onSignedIn();
    } catch (e) {
      // An account with two-factor sign-in: ask for the code, then try again.
      if (e instanceof ApiError && e.code === "totp_required" && !needsCode) {
        setNeedsCode(true);
        setBusy(false);
        return;
      }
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
        {needsCode && (
          <Field label={t("Code from the app, or a recovery code")}>
            <input
              autoFocus
              value={code}
              onChange={(e) => setCode(e.target.value)}
              autoComplete="one-time-code"
              inputMode="text"
              required
            />
          </Field>
        )}
        <Alert>{error}</Alert>
        <div className="actions">
          <span className="spacer" />
          <button className="primary" disabled={busy}>
            {busy ? t("Signing in…") : t("Sign in")}
          </button>
        </div>
        <SSOSignIn onSignedIn={props.onSignedIn} />
        <p className="footnote muted">Muncher {props.info.version}</p>
      </form>
    </div>
  );
}
