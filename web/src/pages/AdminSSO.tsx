import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Library } from "../api";
import { Alert, Backdrop, Field, ask } from "../components";
import { t } from "../i18n";

// Server → Sign-in: the server's public address and the single sign-on
// (OpenID Connect) providers people may sign in with.

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Role = "admin" | "user" | "child";
type Rule = { group: string; role: Role; allLibraries: boolean; libraries: string[] };
type Mapping = {
  claim: string;
  requireGroup: boolean;
  rules: Rule[];
  defaultRole: "user" | "child";
  defaultAllLibraries: boolean;
  defaultLibraries: string[];
};
type Provider = {
  id: string;
  name: string;
  issuer: string;
  clientId: string;
  hasSecret: boolean;
  scopes: string;
  authUrl: string;
  tokenUrl: string;
  jwksUrl: string;
  algorithms: string[];
  enabled: boolean;
  allowCreate: boolean;
  allowAdmin: boolean;
  enforces2fa: boolean;
  mfaAcr: string;
  mapping: Mapping;
  ownerOnly: boolean;
};
type View = { providers: Provider[]; publicUrl: string; redirectUri: string };

export function SignInPanel({ libraries, isOwner }: { libraries: Library[]; isOwner: boolean }) {
  const [view, setView] = useState<View | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<Provider | "new" | null>(null);

  const load = useCallback(() => {
    api
      .get<View>("/api/v1/admin/oidc/providers")
      .then(setView)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);

  async function remove(p: Provider) {
    if (!(await ask(t("Remove {name}? Everyone linked to it can no longer sign in with it.", { name: p.name })))) return;
    try {
      await api.del(`/api/v1/admin/oidc/providers/${encodeURIComponent(p.id)}`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  if (!view) return <Alert>{error}</Alert>;
  return (
    <>
      <PublicAddress view={view} onSaved={load} />
      <section className="panel">
        <div className="panel-head">
          <h2>{t("Single sign-on")}</h2>
          <button className="small" disabled={!view.publicUrl} onClick={() => setEditing("new")}>
            {t("Add a provider")}
          </button>
        </div>
        <p className="muted small">
          {t(
            "People sign in with an account at an OpenID Connect provider (Authentik, Keycloak, Authelia, Google and others). An account is found by the provider's own id for the person, never by e-mail: someone new links an account with its password, or gets a new one if you allow it. Signing in with a password keeps working, and the owner can always sign in that way.",
          )}
        </p>
        {!view.publicUrl && <Alert kind="info">{t("Set the public address first: providers send people back to it.")}</Alert>}
        {view.providers.length === 0 ? (
          <p className="muted small">{t("No providers yet.")}</p>
        ) : (
          <ul className="list">
            {view.providers.map((p) => (
              <li key={p.id}>
                <div className="grow">
                  <strong>{p.name}</strong> {p.enabled ? null : <span className="badge muted-badge">{t("Off")}</span>}
                  <div className="muted small">{p.issuer}</div>
                  <div className="muted small">
                    {[
                      p.allowCreate ? t("makes new accounts") : t("links existing accounts only"),
                      p.allowAdmin && t("groups may make admins"),
                      p.enforces2fa && t("trusted for two-factor sign-in"),
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </div>
                </div>
                <div className="row-actions">
                  <button className="small" disabled={p.ownerOnly && !isOwner} onClick={() => setEditing(p)}>
                    {t("Edit")}
                  </button>
                  <button className="small" disabled={p.ownerOnly && !isOwner} onClick={() => void remove(p)}>
                    {t("Remove")}
                  </button>
                </div>
              </li>
            ))}
          </ul>
        )}
        <Alert>{error}</Alert>
      </section>
      {editing && (
        <ProviderDialog
          provider={editing === "new" ? null : editing}
          redirectUri={view.redirectUri}
          libraries={libraries}
          isOwner={isOwner}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            load();
          }}
        />
      )}
    </>
  );
}

function PublicAddress({ view, onSaved }: { view: View; onSaved: () => void }) {
  const [value, setValue] = useState(view.publicUrl || window.location.origin);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setNote("");
    try {
      await api.put("/api/v1/admin/settings/public-url", { publicUrl: value });
      setNote(t("Saved."));
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>{t("Public address")}</h2>
      <p className="muted small">{t("The address people open Muncher at, as https://media.example.com. Single sign-on works only there.")}</p>
      <form className="inline-form" onSubmit={save}>
        <input value={value} onChange={(e) => setValue(e.target.value)} placeholder="https://media.example.com" spellCheck={false} />
        <button className="primary">{t("Save")}</button>
      </form>
      {view.redirectUri && (
        <p className="small">
          {t("Redirect address to register at the provider:")} <code>{view.redirectUri}</code>
        </p>
      )}
      <Alert>{error}</Alert>
      <Alert kind="ok">{note}</Alert>
    </section>
  );
}

const emptyMapping: Mapping = { claim: "groups", requireGroup: false, rules: [], defaultRole: "user", defaultAllLibraries: true, defaultLibraries: [] };

function LibraryChoice({
  libraries,
  all,
  chosen,
  onChange,
}: {
  libraries: Library[];
  all: boolean;
  chosen: string[];
  onChange: (all: boolean, chosen: string[]) => void;
}) {
  return (
    <div className="inline-form">
      <label className="check">
        <input type="checkbox" checked={all} onChange={(e) => onChange(e.target.checked, chosen)} /> {t("All libraries")}
      </label>
      {!all &&
        libraries.map((l) => (
          <label key={l.id} className="check">
            <input
              type="checkbox"
              checked={chosen.includes(l.id)}
              onChange={(e) => onChange(false, e.target.checked ? [...chosen, l.id] : chosen.filter((x) => x !== l.id))}
            />{" "}
            {l.name}
          </label>
        ))}
    </div>
  );
}

function ProviderDialog(props: {
  provider: Provider | null;
  redirectUri: string;
  libraries: Library[];
  isOwner: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const p = props.provider;
  const [name, setName] = useState(p?.name ?? "");
  const [issuer, setIssuer] = useState(p?.issuer ?? "");
  const [clientId, setClientId] = useState(p?.clientId ?? "");
  const [secret, setSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  const [scopes, setScopes] = useState(p?.scopes ?? "openid profile email");
  const [enabled, setEnabled] = useState(p?.enabled ?? true);
  const [allowCreate, setAllowCreate] = useState(p?.allowCreate ?? false);
  const [allowAdmin, setAllowAdmin] = useState(p?.allowAdmin ?? false);
  const [enforces2fa, setEnforces2fa] = useState(p?.enforces2fa ?? false);
  const [mfaAcr, setMfaAcr] = useState(p?.mfaAcr ?? "");
  const [rediscover, setRediscover] = useState(false);
  const [m, setM] = useState<Mapping>(p?.mapping ?? emptyMapping);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const setRule = (i: number, r: Partial<Rule>) => setM({ ...m, rules: m.rules.map((x, j) => (j === i ? { ...x, ...r } : x)) });

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const body: Record<string, unknown> = { name, issuer, clientId, scopes, enabled, allowCreate, mapping: m, rediscover };
    if (secret) body.clientSecret = secret;
    if (clearSecret) body.clearSecret = true;
    // Only the owner sends what only the owner may change.
    if (props.isOwner) Object.assign(body, { allowAdmin, enforces2fa, mfaAcr: enforces2fa ? mfaAcr : "" });
    try {
      if (p) await api.put(`/api/v1/admin/oidc/providers/${encodeURIComponent(p.id)}`, body);
      else await api.post("/api/v1/admin/oidc/providers", body);
      props.onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }

  const roles: Role[] = allowAdmin ? ["user", "child", "admin"] : ["user", "child"];
  const roleName = (r: Role) => (r === "admin" ? t("Admin") : r === "child" ? t("Child") : t("Adult"));
  return (
    <Backdrop onClose={props.onClose}>
      <form className="card modal modal-wide" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={t("Sign-in provider")}>
        <h2>{p ? t("Edit {name}", { name: p.name }) : t("Add a provider")}</h2>
        <p className="muted small">
          {t("Register Muncher at the provider as a confidential web application with this redirect address:")} <code>{props.redirectUri}</code>
        </p>
        <div className="grid2">
          <Field label={t("Button label")}>
            <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={60} placeholder={t("Sign in with Authentik")} />
          </Field>
          <Field label={t("Issuer")} hint={t("Exactly as the provider names itself; https.")}>
            <input value={issuer} onChange={(e) => setIssuer(e.target.value)} required spellCheck={false} placeholder="https://auth.example.com/application/o/muncher/" />
          </Field>
          <Field label={t("Client ID")}>
            <input value={clientId} onChange={(e) => setClientId(e.target.value)} required spellCheck={false} />
          </Field>
          <Field label={p?.hasSecret ? t("Replace the client secret") : t("Client secret")} hint={t("Stored encrypted, never shown again.")}>
            <input type="password" value={secret} onChange={(e) => setSecret(e.target.value)} autoComplete="off" />
          </Field>
        </div>
        {p?.hasSecret && (
          <label className="check">
            <input type="checkbox" checked={clearSecret} onChange={(e) => setClearSecret(e.target.checked)} /> {t("Remove the stored secret (a public client)")}
          </label>
        )}
        <Field label={t("Scopes")} hint={t("Separated by spaces; openid is required. Add the scope your provider needs for groups.")}>
          <input value={scopes} onChange={(e) => setScopes(e.target.value)} spellCheck={false} />
        </Field>
        <label className="check">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> {t("Switched on")}
        </label>
        <label className="check">
          <input type="checkbox" checked={allowCreate} onChange={(e) => setAllowCreate(e.target.checked)} />{" "}
          {t("Make an account for someone new (otherwise they link an account they have, with its password)")}
        </label>
        <label className="check">
          <input type="checkbox" checked={enforces2fa} disabled={!props.isOwner} onChange={(e) => setEnforces2fa(e.target.checked)} />{" "}
          {t("The provider asks for a second factor itself: do not ask for Muncher's again (only the owner can change this)")}
        </label>
        {enforces2fa && (
          <>
            <p className="muted small">
              {t(
                "Only when the provider's answer shows a second factor was used: an amr of mfa, otp, hwk, swk, sc, fpt, face, iris or retina, or one of the acr values below. Otherwise Muncher asks for its own code, and refuses an admin who must have one and has none.",
              )}
            </p>
            <Field label={t("acr values that show a second factor")} hint={t("Separated by spaces; empty for none. Your provider's documentation names them.")}>
              <input value={mfaAcr} disabled={!props.isOwner} onChange={(e) => setMfaAcr(e.target.value)} spellCheck={false} maxLength={500} />
            </Field>
          </>
        )}

        <h3 className="small-head">{t("New accounts")}</h3>
        <p className="muted small">
          {t("Groups decide the role and libraries of an account made at someone's first sign-in. Later changes at the provider do not change the account. No group can make an owner.")}
        </p>
        <div className="grid2">
          <Field label={t("Claim with the groups")}>
            <input value={m.claim} onChange={(e) => setM({ ...m, claim: e.target.value })} spellCheck={false} />
          </Field>
          <Field label={t("Everyone else is")}>
            <select value={m.defaultRole} onChange={(e) => setM({ ...m, defaultRole: e.target.value as Mapping["defaultRole"] })}>
              <option value="user">{t("Adult")}</option>
              <option value="child">{t("Child")}</option>
            </select>
          </Field>
        </div>
        <LibraryChoice
          libraries={props.libraries}
          all={m.defaultAllLibraries}
          chosen={m.defaultLibraries}
          onChange={(all, chosen) => setM({ ...m, defaultAllLibraries: all, defaultLibraries: chosen })}
        />
        <label className="check">
          <input type="checkbox" checked={m.requireGroup} onChange={(e) => setM({ ...m, requireGroup: e.target.checked })} />{" "}
          {t("Only members of the groups below get an account")}
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={allowAdmin}
            disabled={!props.isOwner}
            onChange={(e) => {
              setAllowAdmin(e.target.checked);
              if (!e.target.checked) setM({ ...m, rules: m.rules.map((r) => (r.role === "admin" ? { ...r, role: "user" } : r)) });
            }}
          />{" "}
          {t("A group may make admins (only the owner can change this)")}
        </label>
        {m.rules.map((r, i) => (
          <div key={i} className="inline-form">
            <input value={r.group} onChange={(e) => setRule(i, { group: e.target.value })} placeholder={t("Group")} required spellCheck={false} />
            <select value={r.role} onChange={(e) => setRule(i, { role: e.target.value as Role })}>
              {roles.map((x) => (
                <option key={x} value={x}>
                  {roleName(x)}
                </option>
              ))}
            </select>
            {r.role !== "admin" && (
              <LibraryChoice libraries={props.libraries} all={r.allLibraries} chosen={r.libraries} onChange={(all, chosen) => setRule(i, { allLibraries: all, libraries: chosen })} />
            )}
            <button type="button" className="small" onClick={() => setM({ ...m, rules: m.rules.filter((_, j) => j !== i) })}>
              {t("Remove")}
            </button>
          </div>
        ))}
        <button type="button" className="small" onClick={() => setM({ ...m, rules: [...m.rules, { group: "", role: "user", allLibraries: true, libraries: [] }] })}>
          {t("Add a group")}
        </button>

        {p && (
          <>
            <h3 className="small-head">{t("From the provider's discovery document")}</h3>
            <p className="muted small">
              {t("Sign-in")}: {p.authUrl}
              <br />
              {t("Tokens")}: {p.tokenUrl}
              <br />
              {t("Keys")}: {p.jwksUrl} ({p.algorithms.join(", ")})
            </p>
            <label className="check">
              <input type="checkbox" checked={rediscover} onChange={(e) => setRediscover(e.target.checked)} /> {t("Read it again when saving")}
            </label>
          </>
        )}
        <Alert>{error}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy}>
            {t("Save")}
          </button>
          <button type="button" onClick={props.onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Backdrop>
  );
}
