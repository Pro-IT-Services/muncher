import { useState, type FormEvent } from "react";
import { api, ApiError, type DatabaseConfig, type DbTestResult, type MetadataChoice, type SystemInfo } from "../api";
import { Alert, Field, Logo, Needs, needs } from "../components";
import { LANGUAGES, METADATA_TAGS, browserLanguage, languageLabel, t } from "../i18n";

type Step = "token" | "database" | "metadata" | "owner" | "done";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function Setup({ info, onDone }: { info: SystemInfo; onDone: () => void }) {
  const needsDatabase = info.setup?.needsDatabase ?? true;
  // From this computer or the local network the server needs no setup token.
  const steps = (["token", "database", "metadata", "owner"] as Step[]).filter(
    (s) => (s !== "token" || info.needsToken !== false) && (s !== "database" || needsDatabase),
  );
  const [step, setStep] = useState<Step>(steps[0]);
  const [token, setToken] = useState("");
  const [database, setDatabase] = useState<DatabaseConfig>({ driver: "sqlite" });
  const builtIn = info.builtInKeys ?? { tmdb: false, fanart: false };
  const [metadata, setMetadata] = useState<MetadataChoice>(() => ({ ...browserLocale(), useBuiltIn: builtIn.tmdb || builtIn.fanart }));

  const next = (s: Step) => setStep(s);
  const index = steps.indexOf(step);
  // The step before this one; the first step has nothing to go back to.
  const back = index > 0 ? () => next(steps[index - 1]) : undefined;

  return (
    <div className="center">
      <div className="card setup">
        <Logo />
        <h1>{t("Set up your server")}</h1>
        {step !== "done" && (
          <ol className="steps">
            {steps.map((s, i) => (
              <li key={s} className={i === index ? "active" : i < index ? "complete" : ""}>
                {s === "token" ? t("Setup token") : s === "database" ? t("Database") : s === "metadata" ? t("Metadata") : t("Owner account")}
              </li>
            ))}
          </ol>
        )}
        {step === "token" && (
          <TokenStep token={token} setToken={setToken} onNext={() => next(needsDatabase ? "database" : "metadata")} />
        )}
        {step === "database" && (
          <DatabaseStep
            token={token}
            database={database}
            setDatabase={setDatabase}
            onBack={back}
            onNext={() => next("metadata")}
          />
        )}
        {step === "metadata" && (
          <MetadataStep
            token={token}
            builtIn={builtIn}
            choice={metadata}
            setChoice={setMetadata}
            onBack={back}
            onNext={() => next("owner")}
          />
        )}
        {step === "owner" && (
          <OwnerStep
            token={token}
            database={needsDatabase ? database : undefined}
            metadata={metadata}
            onBack={() => next("metadata")}
            onDone={() => next("done")}
          />
        )}
        {step === "done" && (
          <>
            <Alert kind="ok">{t("Muncher is set up.")}</Alert>
            <button className="primary" onClick={onDone}>
              {t("Continue to sign in")}
            </button>
          </>
        )}
      </div>
    </div>
  );
}

function TokenStep(props: { token: string; setToken: (t: string) => void; onNext: () => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/api/v1/setup/token", { token: props.token.trim() });
      props.setToken(props.token.trim());
      props.onNext();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit}>
      <p className="muted">
        {t("The server printed a setup token to its console and log when it started. Enter it here to prove you control this server.")}
      </p>
      <Field label={t("Setup token")}>
        <input
          autoFocus
          value={props.token}
          onChange={(e) => props.setToken(e.target.value)}
          placeholder="xxxxxxxx-xxxxxxxx-xxxxxxxx"
          autoComplete="off"
          spellCheck={false}
          required
        />
      </Field>
      <Alert>{error}</Alert>
      <Needs list={needs(!props.token.trim() && t("Enter the setup token."))} />
      <div className="actions">
        <button className="primary" disabled={busy || !props.token.trim()}>
          {t("Continue")}
        </button>
      </div>
    </form>
  );
}

function DatabaseStep(props: {
  token: string;
  database: DatabaseConfig;
  setDatabase: (d: DatabaseConfig) => void;
  onBack?: () => void;
  onNext: () => void;
}) {
  const db = props.database;
  const [result, setResult] = useState<DbTestResult | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const pg =
    db.driver === "postgres"
      ? db.postgres
      : { host: "localhost", port: 5432, database: "muncher", user: "muncher", password: "", sslmode: "prefer" };
  const sqlitePath = db.driver === "sqlite" ? (db.sqlite?.path ?? "") : "";

  function setDriver(driver: "sqlite" | "postgres") {
    setResult(null);
    props.setDatabase(driver === "sqlite" ? { driver: "sqlite" } : { driver: "postgres", postgres: pg });
  }
  function setPg(patch: Partial<typeof pg>) {
    setResult(null);
    props.setDatabase({ driver: "postgres", postgres: { ...pg, ...patch } });
  }

  async function test(): Promise<DbTestResult | null> {
    setBusy(true);
    setError("");
    try {
      const r = await api.post<DbTestResult>("/api/v1/setup/database/test", {
        token: props.token,
        database: props.database,
      });
      setResult(r);
      return r;
    } catch (e) {
      setError(e instanceof ApiError ? e.message : message(e));
      return null;
    } finally {
      setBusy(false);
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    const r = result ?? (await test());
    if (r?.ok) props.onNext();
  }

  return (
    <form onSubmit={submit}>
      <div className="choice">
        <button
          type="button"
          className={db.driver === "sqlite" ? "choice-item selected" : "choice-item"}
          onClick={() => setDriver("sqlite")}
        >
          <strong>SQLite</strong>
          <span>{t("Built in, nothing to install. Right for almost every home server.")}</span>
        </button>
        <button
          type="button"
          className={db.driver === "postgres" ? "choice-item selected" : "choice-item"}
          onClick={() => setDriver("postgres")}
        >
          <strong>PostgreSQL</strong>
          <span>{t("Use your own PostgreSQL 15+ server. For very large libraries.")}</span>
        </button>
      </div>

      {db.driver === "sqlite" ? (
        <Field label={t("Database file (optional)")} hint={t("Leave empty to keep it in the server's data folder.")}>
          <input
            value={sqlitePath}
            placeholder={t("Default location")}
            onChange={(e) => {
              setResult(null);
              props.setDatabase({ driver: "sqlite", sqlite: e.target.value ? { path: e.target.value } : undefined });
            }}
          />
        </Field>
      ) : (
        <div className="grid2">
          <Field label={t("Host")}>
            <input value={pg.host} onChange={(e) => setPg({ host: e.target.value })} required />
          </Field>
          <Field label={t("Port")}>
            <input
              type="number"
              value={pg.port ?? ""}
              onChange={(e) => setPg({ port: e.target.value ? Number(e.target.value) : undefined })}
            />
          </Field>
          <Field label={t("Database")}>
            <input value={pg.database} onChange={(e) => setPg({ database: e.target.value })} required />
          </Field>
          <Field label={t("User")}>
            <input value={pg.user} onChange={(e) => setPg({ user: e.target.value })} required />
          </Field>
          <Field label={t("Password")}>
            <input
              type="password"
              value={pg.password ?? ""}
              onChange={(e) => setPg({ password: e.target.value })}
              autoComplete="off"
            />
          </Field>
          <Field label={t("TLS")}>
            <select value={pg.sslmode ?? "prefer"} onChange={(e) => setPg({ sslmode: e.target.value })}>
              <option value="disable">{t("Off")}</option>
              <option value="prefer">{t("Prefer")}</option>
              <option value="require">{t("Require")}</option>
              <option value="verify-full">{t("Require and verify certificate")}</option>
            </select>
          </Field>
        </div>
      )}

      {result && (
        <Alert kind={result.ok ? "ok" : "error"}>
          {result.version && <strong>{result.version}. </strong>}
          {result.message}
        </Alert>
      )}
      <Alert>{error}</Alert>
      <div className="actions">
        {props.onBack && <button type="button" onClick={props.onBack}>
          {t("Back")}
        </button>}
        <span className="spacer" />
        <button type="button" onClick={() => void test()} disabled={busy}>
          {t("Test connection")}
        </button>
        <button className="primary" disabled={busy || (result !== null && !result.ok)} title={result !== null && !result.ok ? t("Fix the connection and test it again.") : undefined}>
          {t("Continue")}
        </button>
      </div>
    </form>
  );
}

/** The browser's language and country as a starting point, e.g. sk-SK, SK. */
function browserLocale(): { language: string; country: string } {
  const code = browserLanguage() || "en";
  for (const l of navigator.languages ?? [navigator.language]) {
    const m = /^([a-z]{2})-([A-Z]{2})$/.exec(l);
    if (m && m[1] === code) return { language: METADATA_TAGS[code], country: m[2] };
  }
  return { language: METADATA_TAGS[code], country: METADATA_TAGS[code].split("-")[1] };
}

/** How titles get their details: Muncher's own keys, or the owner's. */
function MetadataStep(props: {
  token: string;
  builtIn: { tmdb: boolean; fanart: boolean };
  choice: MetadataChoice;
  setChoice: (c: MetadataChoice) => void;
  onBack?: () => void;
  onNext: () => void;
}) {
  const { choice, setChoice } = props;
  const hasBuiltIn = props.builtIn.tmdb || props.builtIn.fanart;
  const own = !hasBuiltIn || !choice.useBuiltIn;
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<MetadataChoice>) => setChoice({ ...choice, ...patch });

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    // Keys only count when the owner chose to use their own.
    const sent: MetadataChoice = own
      ? { ...choice, useBuiltIn: false }
      : { language: choice.language, country: choice.country, useBuiltIn: true };
    try {
      await api.post("/api/v1/setup/metadata/check", { token: props.token, metadata: sent });
      setChoice(sent);
      props.onNext();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit}>
      <p className="muted">{t("Muncher looks up titles, descriptions, cast and artwork online, in the language you choose.")}</p>
      {hasBuiltIn ? (
        <div className="choice">
          <button type="button" className={!own ? "choice-item selected" : "choice-item"} onClick={() => set({ useBuiltIn: true })}>
            <strong>{t("Use Muncher's keys")}</strong>
            <span>{t("Nothing to set up. Recommended.")}</span>
          </button>
          <button type="button" className={own ? "choice-item selected" : "choice-item"} onClick={() => set({ useBuiltIn: false })}>
            <strong>{t("Use my own keys")}</strong>
            <span>{t("Paste keys from your own TMDb and fanart.tv accounts.")}</span>
          </button>
        </div>
      ) : (
        <p className="muted small">
          {t("This copy of Muncher has no built-in keys. Add your own below, or leave them empty: titles then get only what their files and NFO files say. Keys can be added later under Server, Metadata.")}
        </p>
      )}
      <div className="grid2">
        <Field label={t("Language")} hint={t("The server's default: for menus, titles and descriptions. Each person can choose their own.")}>
          <select value={choice.language} onChange={(e) => set({ language: e.target.value })} required>
            {!Object.values(METADATA_TAGS).includes(choice.language) && <option value={choice.language}>{choice.language}</option>}
            {LANGUAGES.map((l) => (
              <option key={l.code} value={METADATA_TAGS[l.code]} lang={l.code}>
                {languageLabel(l)}
              </option>
            ))}
          </select>
        </Field>
        <Field label={t("Country")} hint={t("For age ratings and release dates, e.g. US, SK")}>
          <input
            value={choice.country}
            onChange={(e) => set({ country: e.target.value.trim().toUpperCase() })}
            required
            pattern="[A-Za-z]{2}"
            maxLength={2}
          />
        </Field>
      </div>
      {own && (
        <>
          <Field
            label={hasBuiltIn ? t("TMDb API key") : t("TMDb API key (optional)")}
            hint={
              <>
                {t("Free for personal use: create an account at")}{" "}
                <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noopener noreferrer">
                  themoviedb.org
                </a>
                {t(", then Settings, API. Paste the API key or the read access token.")}
              </>
            }
          >
            <input
              type="password"
              value={choice.tmdbKey ?? ""}
              onChange={(e) => set({ tmdbKey: e.target.value })}
              autoComplete="off"
              spellCheck={false}
              required={hasBuiltIn}
            />
          </Field>
          <div className="grid2">
            <Field label={t("fanart.tv key (optional)")} hint={t("Logos, banners and landscape art.")}>
              <input type="password" value={choice.fanartKey ?? ""} onChange={(e) => set({ fanartKey: e.target.value })} autoComplete="off" spellCheck={false} />
            </Field>
            <Field label={t("OMDb key (optional)")} hint={t("IMDb and Rotten Tomatoes ratings.")}>
              <input type="password" value={choice.omdbKey ?? ""} onChange={(e) => set({ omdbKey: e.target.value })} autoComplete="off" spellCheck={false} />
            </Field>
          </div>
        </>
      )}
      {!own && (
        <p className="muted small">{t("IMDb and Rotten Tomatoes ratings need an OMDb key of your own; it can be added later under Server, Metadata.")}</p>
      )}
      <Alert>{error}</Alert>
      <div className="actions">
        {props.onBack && <button type="button" onClick={props.onBack} disabled={busy}>
          {t("Back")}
        </button>}
        <span className="spacer" />
        <button className="primary" disabled={busy}>
          {busy ? t("Checking…") : t("Continue")}
        </button>
      </div>
    </form>
  );
}

function OwnerStep(props: {
  token: string;
  database?: DatabaseConfig;
  metadata: MetadataChoice;
  onBack: () => void;
  onDone: () => void;
}) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const mismatch = confirm.length > 0 && confirm !== password;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (password !== confirm) return setError(t("The passwords do not match."));
    setBusy(true);
    setError("");
    try {
      await api.post("/api/v1/setup/complete", {
        token: props.token,
        ...(props.database ? { database: props.database } : {}),
        metadata: props.metadata,
        owner: { username: username.trim(), password },
      });
      props.onDone();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit}>
      <p className="muted">{t("The owner has full control of the server. You can add more people later.")}</p>
      <Field label={t("Username")}>
        <input
          autoFocus
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          autoComplete="username"
          required
        />
      </Field>
      <Field label={t("Password")} hint={t("At least 8 characters. A short sentence works well.")}>
        <input
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          autoComplete="new-password"
          minLength={8}
          required
        />
      </Field>
      <Field label={t("Confirm password")} hint={mismatch ? t("Does not match.") : undefined}>
        <input
          type="password"
          value={confirm}
          onChange={(e) => setConfirm(e.target.value)}
          autoComplete="new-password"
          required
        />
      </Field>
      <Alert>{error}</Alert>
      <div className="actions">
        <button type="button" onClick={props.onBack} disabled={busy}>
          {t("Back")}
        </button>
        <span className="spacer" />
        <button className="primary" disabled={busy || mismatch} title={mismatch ? t("The passwords do not match.") : undefined}>
          {busy ? t("Setting up…") : t("Finish setup")}
        </button>
      </div>
    </form>
  );
}
