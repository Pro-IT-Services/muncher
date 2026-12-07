import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "../api";
import { copyText, selectText } from "../clipboard";
import { Alert, Field, ask } from "../components";
import { when } from "../format";
import { t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type AppPassword = { id: string; name: string; scope: string; createdAt: string; lastUsedAt?: string; lastIp?: string };

/** App passwords for e-readers: OPDS catalogues and KOReader sync. */
export function AppPasswordsPanel() {
  const [list, setList] = useState<AppPassword[] | null>(null);
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [twoFactor, setTwoFactor] = useState(false);
  const [made, setMade] = useState<{ name: string; password: string } | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    api
      .get<AppPassword[]>("/api/v1/me/app-passwords")
      .then(setList)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useEffect(() => {
    api
      .get<{ enabled: boolean }>("/api/v1/me/2fa")
      .then((s) => setTwoFactor(s.enabled))
      .catch(() => undefined);
  }, []);

  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api.post<{ appPassword: AppPassword; password: string }>("/api/v1/me/app-passwords", {
        name: name.trim(),
        password,
        code: code.trim(),
      });
      setMade({ name: r.appPassword.name, password: r.password });
      setName("");
      setPassword("");
      setCode("");
      load();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function revoke(p: AppPassword) {
    if (!(await ask(t("Revoke \"{name}\"? Readers using it can no longer sign in.", { name: p.name })))) return;
    try {
      await api.del(`/api/v1/me/app-passwords/${encodeURIComponent(p.id)}`);
      if (made?.name === p.name) setMade(null);
      load();
    } catch (err) {
      setError(message(err));
    }
  }

  const origin = window.location.origin;
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("E-readers")}</h2>
      </div>
      <p className="muted small">
        {t(
          "Reading apps such as KOReader, Moon+ Reader, Thorium and Panels can browse your books (OPDS) and KOReader can sync where you are. They sign in with your user name and an app password made here, never your own password. An app password works only for books.",
        )}
      </p>
      <dl className="tech">
        <dt>{t("OPDS catalogue")}</dt>
        <dd className="path">{origin}/opds/</dd>
        <dt>{t("KOReader sync server")}</dt>
        <dd className="path">{origin}/kosync</dd>
      </dl>
      {made && (
        <div className="alert alert-ok" role="status">
          <p>{t("App password for \"{name}\". Copy it now: it is not shown again.", { name: made.name })}</p>
          <p className="path">
            <strong id="app-password-made">{made.password}</strong>{" "}
            <button
              type="button"
              className="link small"
              onClick={() => void copyText(made.password).then((ok) => ok || selectText(document.getElementById("app-password-made")))}
            >
              {t("Copy")}
            </button>{" "}
            <button type="button" className="link small" onClick={() => setMade(null)}>
              {t("Done")}
            </button>
          </p>
          <p className="small">
            {t("Over OPDS, capitals, spaces and dashes do not matter. KOReader sync needs it exactly as shown, dashes included.")}
          </p>
        </div>
      )}
      <Alert>{error}</Alert>
      <form onSubmit={create}>
        <div className="grid2">
          <Field label={t("Name")} hint={t("For example, the reader it is for.")}>
            <input value={name} maxLength={100} onChange={(e) => setName(e.target.value)} placeholder={t("Kobo in the living room")} />
          </Field>
          <Field label={t("Your password")} hint={t("Your account password, to confirm it is you.")}>
            <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {twoFactor && (
            <Field label={t("Code")} hint={t("From your authenticator app, or a recovery code.")}>
              <input autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} />
            </Field>
          )}
        </div>
        <p className="muted small">{t("Changing your account password revokes all your app passwords.")}</p>
        <div className="actions">
          <button className="primary" disabled={busy || !name.trim() || !password}>
            {t("Make an app password")}
          </button>
        </div>
      </form>
      {list === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : list.length === 0 ? (
        <p className="muted small">{t("No app passwords yet.")}</p>
      ) : (
        <ul className="list">
          {list.map((p) => (
            <li key={p.id}>
              <div className="grow">
                <strong>{p.name}</strong>
                <div className="muted small">
                  {t("made {when}", { when: when(p.createdAt) })} ·{" "}
                  {p.lastUsedAt ? t("last used {when} from {ip}", { when: when(p.lastUsedAt), ip: p.lastIp ?? "" }) : t("never used")}
                </div>
              </div>
              <button className="small" onClick={() => void revoke(p)}>
                {t("Revoke")}
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** Another person's app passwords, for an admin to see and revoke. */
export function UserAppPasswords({ userId }: { userId: string }) {
  const [list, setList] = useState<AppPassword[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    api
      .get<AppPassword[]>(`/api/v1/admin/users/${encodeURIComponent(userId)}/app-passwords`)
      .then(setList)
      .catch(() => setList([]));
  }, [userId]);

  async function revoke(p: AppPassword) {
    if (!(await ask(t("Revoke \"{name}\"? Readers using it can no longer sign in.", { name: p.name })))) return;
    try {
      await api.del(`/api/v1/admin/users/${encodeURIComponent(userId)}/app-passwords/${encodeURIComponent(p.id)}`);
      setList(list.filter((x) => x.id !== p.id));
    } catch (err) {
      setError(message(err));
    }
  }

  if (list.length === 0) return <Alert>{error}</Alert>;
  return (
    <>
      <h3 className="subhead">{t("App passwords")}</h3>
      <Alert>{error}</Alert>
      <ul className="list compact">
        {list.map((p) => (
          <li key={p.id}>
            <span className="grow">
              {p.name}{" "}
              <span className="muted small">
                · {p.lastUsedAt ? t("last used {when} from {ip}", { when: when(p.lastUsedAt), ip: p.lastIp ?? "" }) : t("never used")}
              </span>
            </span>
            <button type="button" className="small" onClick={() => void revoke(p)}>
              {t("Revoke")}
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}

type BookAppSettings = { allowHttp: boolean };

/** Whether e-readers may sign in over plain HTTP from outside the local network. */
export function BookAppsPanel() {
  const [st, setSt] = useState<BookAppSettings | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  useEffect(() => {
    api
      .get<BookAppSettings>("/api/v1/admin/settings/books")
      .then(setSt)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!st) return;
    setError("");
    setNote("");
    try {
      setSt(await api.put<BookAppSettings>("/api/v1/admin/settings/books", st));
      setNote(t("Saved."));
    } catch (err) {
      setError(message(err));
    }
  }

  if (!st) return <Alert>{error}</Alert>;
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("E-readers")}</h2>
      </div>
      <p className="muted small">
        {t(
          "People can browse their books from reading apps (OPDS) and sync KOReader, with app passwords they make under Account. From outside the local network this works only over HTTPS, through a reverse proxy listed in MUNCHER_TRUSTED_PROXIES.",
        )}
      </p>
      <form onSubmit={save}>
        <label className="check">
          <input type="checkbox" checked={st.allowHttp} onChange={(e) => setSt({ allowHttp: e.target.checked })} />{" "}
          {t("Allow e-readers over plain HTTP from anywhere")}
        </label>
        {st.allowHttp && (
          <Alert>
            {t(
              "Over plain HTTP, user names, app passwords and books cross the network readable by anyone on the way. Leave this off unless you cannot set up HTTPS.",
            )}
          </Alert>
        )}
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">{t("Save")}</button>
        </div>
      </form>
    </section>
  );
}
