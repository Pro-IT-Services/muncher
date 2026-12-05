import { useEffect, useState, type FormEvent } from "react";
import { api, ApiError, browserDevice, type SystemInfo, type User } from "../api";
import { Alert, Field, Logo } from "../components";
import { LANGUAGES, language, languageLabel, setLanguage, t } from "../i18n";
import { TwoFactorPanel, type TwoFactorStatus } from "./Account";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/**
 * The page an invite link opens (/invite#<code>): the guest picks a user
 * name, a password and their language, and is signed in to their new
 * account. The code goes to the server in request bodies only. An empty
 * code (none in the address) is no invite.
 */
export function Invite(props: { info: SystemInfo; code: string; signedInAs?: User; onSignedIn: () => void; onSignOut: () => void }) {
  const [state, setState] = useState<"checking" | "usable" | "unusable">(props.code ? "checking" : "unusable");
  const [needs2FA, setNeeds2FA] = useState(false);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [lang, setLang] = useState(language());
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (props.signedInAs) return;
    if (!props.code) {
      setState("unusable");
      return;
    }
    setState("checking");
    api
      .post<{ requireTwoFactor: boolean }>("/api/v1/invites/lookup", { code: props.code })
      .then((r) => {
        setNeeds2FA(r.requireTwoFactor);
        setState("usable");
      })
      .catch((e) => {
        if (e instanceof ApiError && e.code === "invite_invalid") setState("unusable");
        else {
          setState("unusable");
          setError(message(e));
        }
      });
  }, [props.code, props.signedInAs]);

  async function chooseLanguage(code: string) {
    setLang(code);
    await setLanguage(code);
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError("");
    if (password !== again) {
      setError(t("The two passwords are not the same."));
      return;
    }
    setBusy(true);
    try {
      await api.post("/api/v1/invites/accept", {
        code: props.code,
        username: username.trim(),
        password,
        language: lang,
        device: browserDevice(),
        useCookie: true,
      });
      props.onSignedIn();
    } catch (err) {
      if (err instanceof ApiError && err.code === "invite_invalid") setState("unusable");
      setError(message(err));
      setBusy(false);
    }
  }

  if (props.signedInAs) {
    return (
      <div className="center">
        <div className="card narrow">
          <Logo />
          <h1>{t("Invite link")}</h1>
          <p>{t("You are signed in as {name}. Sign out to make a new account with this invite link.", { name: props.signedInAs.username })}</p>
          <div className="actions">
            <span className="spacer" />
            <button className="primary" onClick={props.onSignOut}>
              {t("Sign out")}
            </button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="center">
      <form className="card narrow" onSubmit={submit}>
        <Logo />
        {state === "checking" && <p className="muted">{t("Loading…")}</p>}
        {state === "unusable" && (
          <>
            <h1>{t("This invite link does not work")}</h1>
            <p className="muted">{t("It may have expired, been used up or been withdrawn. Ask the person who sent it for a new one.")}</p>
            <Alert>{error}</Alert>
          </>
        )}
        {state === "usable" && (
          <>
            <h1>{t("You are invited")}</h1>
            <p className="muted">{t("You were invited to watch on this server. Choose how you sign in.")}</p>
            {needs2FA && (
              <Alert kind="info">
                {t("This account needs two-factor sign-in: right after making it, you set it up with an authenticator app.")}
              </Alert>
            )}
            <Field label={t("Language")}>
              <select value={lang} onChange={(e) => void chooseLanguage(e.target.value)}>
                {LANGUAGES.map((l) => (
                  <option key={l.code} value={l.code} lang={l.code}>
                    {languageLabel(l)}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={t("Username")} hint={t("Used to sign in")}>
              <input autoFocus value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" maxLength={64} required />
            </Field>
            <Field label={t("Password")} hint={t("At least 8 characters. A short sentence works well.")}>
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" minLength={8} required />
            </Field>
            <Field label={t("Password again")}>
              <input type="password" value={again} onChange={(e) => setAgain(e.target.value)} autoComplete="new-password" minLength={8} required />
            </Field>
            <Alert>{error}</Alert>
            <div className="actions">
              <span className="spacer" />
              <button className="primary" disabled={busy}>
                {busy ? t("Making your account…") : t("Make my account")}
              </button>
            </div>
          </>
        )}
        <p className="footnote muted">Muncher {props.info.version}</p>
      </form>
    </div>
  );
}

/**
 * Shown instead of the app to someone who must turn on two-factor sign-in
 * first (their invite, or an admin, asked for it). The panel stays until
 * they continue, so the recovery codes can be written down.
 */
export function TwoFactorGate(props: { user: User; onDone: () => void; onSignOut: () => void }) {
  const [on, setOn] = useState(false);
  const check = () =>
    void api
      .get<TwoFactorStatus>("/api/v1/me/2fa")
      .then((s) => setOn(s.enabled))
      .catch(() => undefined);
  return (
    <div className="center">
      <div className="card setup stack">
        <Logo />
        <h1>{t("Turn on two-factor sign-in")}</h1>
        <Alert kind="info">
          {t("{name}, this account needs two-factor sign-in before you can use it.", { name: props.user.displayName || props.user.username })}
        </Alert>
        <TwoFactorPanel onChanged={check} />
        <div className="actions">
          <button onClick={props.onSignOut}>{t("Sign out")}</button>
          <span className="spacer" />
          <button className="primary" disabled={!on} onClick={props.onDone}>
            {t("Continue")}
          </button>
        </div>
      </div>
    </div>
  );
}
