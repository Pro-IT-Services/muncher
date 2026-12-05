import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, ApiError, browserDevice } from "../api";
import { Alert, Backdrop, Field, ask } from "../components";
import { when } from "../format";
import { N_, t } from "../i18n";
import { navigate } from "../router";

// Single sign-on with OpenID Connect providers an admin added: the buttons
// on the sign-in page, what follows the provider's answer (link an account
// with its password, make one, or give the second factor), and linked
// sign-ins in Account.

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Button = { id: string; name: string };

/** What the server sends back with ?sso_error=. */
const SSO_ERRORS: Record<string, string> = {
  state: N_("The sign-in expired, or was started in another browser. Try again."),
  denied: N_("The provider did not sign you in."),
  issuer: N_("The provider's answer could not be checked. Try again, or ask an admin to look at the provider."),
  token: N_("The provider's answer could not be checked. Try again, or ask an admin to look at the provider."),
  disabled: N_("This account is switched off. Ask the server's admin."),
  unavailable: N_("That sign-in provider is not available any more."),
  session: N_("Your session ended before the link was made. Sign in and try again."),
  taken: N_("That identity is already linked to another account."),
  already: N_("Your account is already linked to another identity at that provider."),
  busy: N_("Too many sign-ins are waiting. Try again in a few minutes."),
  stale: N_("The provider did not ask you to sign in again. Try again, and sign in there when asked."),
  mismatch: N_("Someone else is signed in at the provider. Sign out there, then try again."),
  mfa: N_("The provider did not show a second factor, and this account must have one. Use your authenticator app at the provider, or ask an admin."),
};

/** ?sso=, ?sso_error= (and what goes with them), read when the app loads
 *  (the server sends the browser back with them) and taken out of the
 *  address at once. sso_for names the part of the page that asked. */
let fromServer = (() => {
  const q = new URLSearchParams(location.search);
  const out = { sso: q.get("sso") ?? "", code: q.get("sso_error") ?? "", for: q.get("sso_for") ?? "", label: q.get("sso_label") ?? "" };
  if (out.sso || out.code) {
    for (const k of ["sso", "sso_error", "sso_for", "sso_label"]) q.delete(k);
    const rest = q.toString();
    history.replaceState(null, "", location.pathname + (rest ? `?${rest}` : ""));
  }
  return out;
})();

/** Hands the server's answer out once, to the part of the page it is for. */
function takeParams(kind = ""): { sso: string; error: string; label: string } {
  const { sso, code, label } = fromServer;
  if (fromServer.for !== kind) return { sso: "", error: "", label: "" };
  fromServer = { sso: "", code: "", for: "", label: "" };
  return { sso, error: code ? t(SSO_ERRORS[code] ?? SSO_ERRORS.token) : "", label };
}

/** Goes to a provider: the server answers with its address. */
async function goTo(path: string, body: Record<string, unknown>) {
  const r = await api.post<{ url: string }>(path, { ...body, device: browserDevice() });
  window.location.assign(r.url);
}

/** Sign-in buttons for the providers, under the password form. */
export function SSOSignIn({ onSignedIn }: { onSignedIn: () => void }) {
  const [buttons, setButtons] = useState<Button[]>([]);
  const [publicUrl, setPublicUrl] = useState("");
  const [error, setError] = useState("");
  const [choosing, setChoosing] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const p = takeParams();
    if (p.error) setError(p.error);
    if (p.sso === "continue") setChoosing(true);
    api
      .get<{ providers: Button[]; publicUrl: string }>("/api/v1/auth/oidc/providers")
      .then((r) => {
        setButtons(r.providers);
        setPublicUrl(r.publicUrl);
      })
      .catch(() => setButtons([]));
  }, []);

  async function start(b: Button) {
    setError("");
    setBusy(true);
    try {
      await goTo("/api/v1/auth/oidc/start", { provider: b.id, return: location.pathname + location.search });
    } catch (e) {
      setBusy(false);
      setError(e instanceof ApiError && e.code === "wrong_address" ? t("Sign in with a provider at {address}.", { address: publicUrl }) : message(e));
    }
  }

  if (buttons.length === 0 && !error && !choosing) return null;
  return (
    <div className="sso-buttons" style={{ display: "grid", gap: "0.5rem", marginTop: "1rem" }}>
      {buttons.length > 0 && (
        <p className="muted small" style={{ margin: 0, textAlign: "center" }}>
          {t("Or sign in with")}
        </p>
      )}
      {buttons.map((b) => (
        <button key={b.id} type="button" disabled={busy} onClick={() => void start(b)}>
          {b.name}
        </button>
      ))}
      <Alert>{error}</Alert>
      {choosing && <SSOChoice onDone={onSignedIn} onClose={() => setChoosing(false)} />}
    </div>
  );
}

type Choice = {
  provider: string;
  kind: "account" | "totp";
  label: string;
  name: string;
  username: string;
  allowCreate: boolean;
};

/** After the provider answered: link an account, make one, or give the
 *  second factor. */
function SSOChoice({ onDone, onClose }: { onDone: () => void; onClose: () => void }) {
  const [c, setC] = useState<Choice | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [mode, setMode] = useState<"link" | "create">("link");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
  const [newName, setNewName] = useState("");

  useEffect(() => {
    api
      .get<Choice>("/api/v1/auth/oidc/choice")
      .then((r) => {
        setC(r);
        setNewName(r.username);
      })
      .catch((e) => setError(message(e)));
  }, []);

  async function finish(path: string, body: unknown) {
    setBusy(true);
    setError("");
    try {
      const r = await api.post<{ return: string }>(path, body);
      navigate(r.return || "/", true);
      onDone();
    } catch (e) {
      if (e instanceof ApiError && e.code === "totp_required") setNeedsCode(true);
      else setError(message(e));
      setBusy(false);
    }
  }
  function submit(e: FormEvent) {
    // The sign-in form sits behind this dialog: keep its submit to itself.
    e.preventDefault();
    e.stopPropagation();
    if (!c) return;
    if (c.kind === "totp") void finish("/api/v1/auth/oidc/choice/totp", { code: code.trim() });
    else if (mode === "create") void finish("/api/v1/auth/oidc/choice/create", { username: newName.trim() });
    else void finish("/api/v1/auth/oidc/choice/link", { username: username.trim(), password, code: needsCode ? code.trim() : undefined });
  }
  async function cancel() {
    await api.del("/api/v1/auth/oidc/choice").catch(() => undefined);
    onClose();
  }

  return (
    <Backdrop onClose={() => void cancel()}>
      <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={t("Single sign-on")}>
        {!c ? (
          <>
            <Alert>{error}</Alert>
            <div className="actions">
              <button type="button" onClick={onClose}>
                {t("Close")}
              </button>
            </div>
          </>
        ) : (
          <>
            <h2>{t("Signed in at {provider}", { provider: c.provider })}</h2>
            {c.kind === "totp" ? (
              <>
                <p className="muted">{t("Your account also asks for a code from your authenticator app.")}</p>
                <Field label={t("Code from the app, or a recovery code")}>
                  <input autoFocus value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" required />
                </Field>
              </>
            ) : (
              <>
                <p className="muted">
                  {t("{who} is not linked to an account on this server yet.", { who: c.label || c.name || c.provider })}
                </p>
                {c.allowCreate && (
                  <div className="chips" role="radiogroup">
                    <label className="check">
                      <input type="radio" checked={mode === "link"} onChange={() => setMode("link")} /> {t("Link an account I have here")}
                    </label>
                    <label className="check">
                      <input type="radio" checked={mode === "create"} onChange={() => setMode("create")} /> {t("Make a new account")}
                    </label>
                  </div>
                )}
                {mode === "create" && c.allowCreate ? (
                  <Field label={t("Username")} hint={t("Plain letters (a to z), digits, '.', '_' or '-'.")}>
                    <input autoFocus value={newName} onChange={(e) => setNewName(e.target.value)} required maxLength={64} />
                  </Field>
                ) : (
                  <>
                    <p className="muted small">{t("Prove the account is yours with its password. From then on, the provider signs you in to it.")}</p>
                    <Field label={t("Username")}>
                      <input autoFocus value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
                    </Field>
                    <Field label={t("Password")}>
                      <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />
                    </Field>
                    {needsCode && (
                      <Field label={t("Code from the app, or a recovery code")}>
                        <input autoFocus value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" required />
                      </Field>
                    )}
                  </>
                )}
              </>
            )}
            <Alert>{error}</Alert>
            <div className="actions">
              <button className="primary" disabled={busy}>
                {c.kind === "totp" ? t("Sign in") : mode === "create" && c.allowCreate ? t("Make the account") : t("Link and sign in")}
              </button>
              <button type="button" onClick={() => void cancel()}>
                {t("Cancel")}
              </button>
            </div>
          </>
        )}
      </form>
    </Backdrop>
  );
}

type Identity = { id: string; providerId: string; providerName: string; label: string; createdAt: string; lastLoginAt?: string };

/** How the signed-in person signs in: linked providers, and whether the
 *  account has a password (one single sign-on made has none). */
export type SSOStatus = {
  identities: Identity[];
  providers: Button[];
  hasPassword: boolean;
  /** This session confirmed at a provider; it counts until then. */
  confirmedUntil?: string;
};

/** The signed-in person's SSOStatus (null until loaded, or when it cannot be). */
export function useSSOStatus(): { status: SSOStatus | null; reload: () => void } {
  const [status, setStatus] = useState<SSOStatus | null>(null);
  const reload = useCallback(() => {
    api
      .get<SSOStatus>("/api/v1/me/oidc")
      .then(setStatus)
      .catch(() => setStatus(null));
  }, []);
  useEffect(reload, [reload]);
  return { status, reload };
}

/** For an account without a password: confirming at a linked provider (it
 *  asks the person to sign in again) stands in for the password for a few
 *  minutes. */
export function SSOConfirm({ status }: { status: SSOStatus }) {
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const p = takeParams("confirm");
    if (p.error) setError(p.error);
    if (p.sso === "confirmed") setNote(t("Confirmed. For a few minutes you can change how you sign in."));
  }, []);

  async function confirm(b: Button) {
    setError("");
    setBusy(true);
    try {
      await goTo("/api/v1/me/oidc/confirm", { provider: b.id, return: location.pathname });
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }

  const linked = status.providers.filter((p) => status.identities.some((i) => i.providerId === p.id));
  const until = status.confirmedUntil ? new Date(status.confirmedUntil).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
  return (
    <div style={{ display: "grid", gap: "0.5rem", marginBottom: "1rem" }}>
      {until ? (
        <p className="muted small" style={{ margin: 0 }}>
          {t("You confirmed at your provider; until {time} you can change how you sign in without a password.", { time: until })}
        </p>
      ) : (
        <>
          <p className="muted small" style={{ margin: 0 }}>
            {linked.length > 0
              ? t("Your account has no password: you sign in with your provider. Confirm it is you there first.")
              : t("Your account has no password, and no provider you are linked to is available. Ask an admin to set a password for you.")}
          </p>
          {linked.length > 0 && (
            <div className="actions">
              {linked.map((b) => (
                <button key={b.id} type="button" disabled={busy} onClick={() => void confirm(b)}>
                  {t("Confirm with {provider}", { provider: b.name })}
                </button>
              ))}
            </div>
          )}
        </>
      )}
      <Alert>{error}</Alert>
      <Alert kind="ok">{note}</Alert>
    </div>
  );
}

/** Account: the providers linked to this account, linking another, unlinking. */
export function SSOAccountPanel() {
  const [data, setData] = useState<SSOStatus | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [provider, setProvider] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    api
      .get<SSOStatus>("/api/v1/me/oidc")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    const p = takeParams();
    if (p.error) setError(p.error);
    if (p.sso === "linked")
      setNote(
        p.label
          ? t("Linked to {who}. You can sign in with the provider from now on.", { who: p.label })
          : t("Linked. You can sign in with the provider from now on."),
      );
    load();
  }, [load]);

  async function link(e: FormEvent) {
    e.preventDefault();
    setError("");
    setNote("");
    setBusy(true);
    try {
      await goTo("/api/v1/me/oidc/link", { provider, password, code: code.trim(), return: "/account" });
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  async function unlink(i: Identity) {
    if (!(await ask(t("Unlink {provider}? You will no longer sign in with it.", { provider: i.providerName })))) return;
    try {
      await api.del(`/api/v1/me/oidc/${encodeURIComponent(i.id)}`);
      load();
    } catch (err) {
      setError(message(err));
    }
  }

  if (!data) return error ? <Alert>{error}</Alert> : null;
  const linkable = data.providers.filter((p) => !data.identities.some((i) => i.providerId === p.id));
  if (data.identities.length === 0 && data.providers.length === 0) return null;
  return (
    <section className="panel">
      <h2>{t("Single sign-on")}</h2>
      <p className="muted small">{t("Sign in with an account you have at an identity provider this server trusts.")}</p>
      {data.identities.length > 0 && (
        <ul className="list">
          {data.identities.map((i) => (
            <li key={i.id}>
              <div className="grow">
                <strong>{i.providerName || t("A removed provider")}</strong> · {i.label}
                <div className="muted small">
                  {i.lastLoginAt ? t("last used {when}", { when: when(i.lastLoginAt) }) : t("linked {when}", { when: when(i.createdAt) })}
                </div>
              </div>
              <button className="small" onClick={() => void unlink(i)}>
                {t("Unlink")}
              </button>
            </li>
          ))}
        </ul>
      )}
      {linkable.length > 0 && (
        <form onSubmit={link}>
          <Field label={t("Link a provider")}>
            <select value={provider} onChange={(e) => setProvider(e.target.value)} required>
              <option value="">{t("Choose…")}</option>
              {linkable.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
          {data.hasPassword ? (
            <Field label={t("Your password")}>
              <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required />
            </Field>
          ) : (
            <SSOConfirm status={data} />
          )}
          <Field label={t("Code from the app, or a recovery code")} hint={t("Only if you use two-factor sign-in.")}>
            <input value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" />
          </Field>
          <button type="submit" className="primary" disabled={busy || !provider}>
            {t("Link")}
          </button>
        </form>
      )}
      <Alert>{error}</Alert>
      <Alert kind="ok">{note}</Alert>
    </section>
  );
}
