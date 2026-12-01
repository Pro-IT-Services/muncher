import { useState, type FormEvent } from "react";
import { api, ApiError, type DatabaseConfig, type DbTestResult, type SystemInfo } from "../api";
import { Alert, Field, Logo } from "../components";

type Step = "token" | "database" | "owner" | "done";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function Setup({ info, onDone }: { info: SystemInfo; onDone: () => void }) {
  const needsDatabase = info.setup?.needsDatabase ?? true;
  const steps: Step[] = needsDatabase ? ["token", "database", "owner"] : ["token", "owner"];
  const [step, setStep] = useState<Step>("token");
  const [token, setToken] = useState("");
  const [database, setDatabase] = useState<DatabaseConfig>({ driver: "sqlite" });

  const next = (s: Step) => setStep(s);
  const index = steps.indexOf(step);

  return (
    <div className="center">
      <div className="card setup">
        <Logo />
        <h1>Set up your server</h1>
        {step !== "done" && (
          <ol className="steps">
            {steps.map((s, i) => (
              <li key={s} className={i === index ? "active" : i < index ? "complete" : ""}>
                {s === "token" ? "Setup token" : s === "database" ? "Database" : "Owner account"}
              </li>
            ))}
          </ol>
        )}
        {step === "token" && (
          <TokenStep token={token} setToken={setToken} onNext={() => next(needsDatabase ? "database" : "owner")} />
        )}
        {step === "database" && (
          <DatabaseStep
            token={token}
            database={database}
            setDatabase={setDatabase}
            onBack={() => next("token")}
            onNext={() => next("owner")}
          />
        )}
        {step === "owner" && (
          <OwnerStep
            token={token}
            database={needsDatabase ? database : undefined}
            onBack={() => next(needsDatabase ? "database" : "token")}
            onDone={() => next("done")}
          />
        )}
        {step === "done" && (
          <>
            <Alert kind="ok">Muncher is set up.</Alert>
            <button className="primary" onClick={onDone}>
              Continue to sign in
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
        The server printed a setup token to its console and log when it started. Enter it here to prove you
        control this server.
      </p>
      <Field label="Setup token">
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
      <div className="actions">
        <button className="primary" disabled={busy || !props.token.trim()}>
          Continue
        </button>
      </div>
    </form>
  );
}

function DatabaseStep(props: {
  token: string;
  database: DatabaseConfig;
  setDatabase: (d: DatabaseConfig) => void;
  onBack: () => void;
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
          <span>Built in, nothing to install. Right for almost every home server.</span>
        </button>
        <button
          type="button"
          className={db.driver === "postgres" ? "choice-item selected" : "choice-item"}
          onClick={() => setDriver("postgres")}
        >
          <strong>PostgreSQL</strong>
          <span>Use your own PostgreSQL 15+ server. For very large libraries.</span>
        </button>
      </div>

      {db.driver === "sqlite" ? (
        <Field label="Database file (optional)" hint="Leave empty to keep it in the server's data folder.">
          <input
            value={sqlitePath}
            placeholder="Default location"
            onChange={(e) => {
              setResult(null);
              props.setDatabase({ driver: "sqlite", sqlite: e.target.value ? { path: e.target.value } : undefined });
            }}
          />
        </Field>
      ) : (
        <div className="grid2">
          <Field label="Host">
            <input value={pg.host} onChange={(e) => setPg({ host: e.target.value })} required />
          </Field>
          <Field label="Port">
            <input
              type="number"
              value={pg.port ?? ""}
              onChange={(e) => setPg({ port: e.target.value ? Number(e.target.value) : undefined })}
            />
          </Field>
          <Field label="Database">
            <input value={pg.database} onChange={(e) => setPg({ database: e.target.value })} required />
          </Field>
          <Field label="User">
            <input value={pg.user} onChange={(e) => setPg({ user: e.target.value })} required />
          </Field>
          <Field label="Password">
            <input
              type="password"
              value={pg.password ?? ""}
              onChange={(e) => setPg({ password: e.target.value })}
              autoComplete="off"
            />
          </Field>
          <Field label="TLS">
            <select value={pg.sslmode ?? "prefer"} onChange={(e) => setPg({ sslmode: e.target.value })}>
              <option value="disable">Off</option>
              <option value="prefer">Prefer</option>
              <option value="require">Require</option>
              <option value="verify-full">Require and verify certificate</option>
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
        <button type="button" onClick={props.onBack}>
          Back
        </button>
        <span className="spacer" />
        <button type="button" onClick={() => void test()} disabled={busy}>
          Test connection
        </button>
        <button className="primary" disabled={busy || (result !== null && !result.ok)}>
          Continue
        </button>
      </div>
    </form>
  );
}

function OwnerStep(props: {
  token: string;
  database?: DatabaseConfig;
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
    if (password !== confirm) return setError("The passwords do not match.");
    setBusy(true);
    setError("");
    try {
      await api.post("/api/v1/setup/complete", {
        token: props.token,
        ...(props.database ? { database: props.database } : {}),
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
      <p className="muted">The owner has full control of the server. You can add more people later.</p>
      <Field label="Username">
        <input
          autoFocus
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          autoComplete="username"
          required
        />
      </Field>
      <Field label="Password" hint="At least 8 characters. A short sentence works well.">
        <input
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          autoComplete="new-password"
          minLength={8}
          required
        />
      </Field>
      <Field label="Confirm password" hint={mismatch ? "Does not match." : undefined}>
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
          Back
        </button>
        <span className="spacer" />
        <button className="primary" disabled={busy || mismatch}>
          {busy ? "Setting up…" : "Finish setup"}
        </button>
      </div>
    </form>
  );
}
