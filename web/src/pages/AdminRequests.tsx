import { useEffect, useState, type FormEvent } from "react";
import { api, type RequestSettings, type RequestSettingsView, type Target, type TargetInfo, type TargetOptions } from "../api";
import { Alert, Field } from "../components";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const KIND_NAMES: Record<Target["kind"], string> = { radarr: "Radarr", sonarr: "Sonarr", webhook: "Webhook" };

/** Request rules, where approved requests go, and Radarr's and Sonarr's way back in. */
export function RequestsPanel() {
  const [view, setView] = useState<RequestSettingsView | null>(null);
  const [form, setForm] = useState<RequestSettings | null>(null);
  const [targets, setTargets] = useState<Target[]>([]);
  const [editing, setEditing] = useState<Target | "new" | null>(null);
  const [showPass, setShowPass] = useState(false);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");

  const loadTargets = () =>
    api
      .get<Target[]>("/api/v1/admin/request-targets")
      .then(setTargets)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    api
      .get<RequestSettingsView>("/api/v1/admin/settings/requests")
      .then((v) => {
        setView(v);
        setForm(v.settings);
      })
      .catch((e) => setError(message(e)));
    void loadTargets();
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!form) return;
    setError("");
    setNote("");
    try {
      const v = await api.put<RequestSettingsView>("/api/v1/admin/settings/requests", form);
      setView(v);
      setForm(v.settings);
      setNote("Saved.");
    } catch (err) {
      setError(message(err));
    }
  }

  async function newPassword() {
    if (!confirm("Make a new password? Radarr and Sonarr then need it before they can report imports again.")) return;
    try {
      setView(await api.post<RequestSettingsView>("/api/v1/admin/settings/requests/hook-password"));
      setShowPass(true);
    } catch (err) {
      setError(message(err));
    }
  }

  async function remove(t: Target) {
    if (!confirm(`Remove ${t.name}? Requests sent to it keep their history.`)) return;
    try {
      await api.del(`/api/v1/admin/request-targets/${t.id}`);
      void loadTargets();
    } catch (err) {
      setError(message(err));
    }
  }

  if (!view || !form) return <Alert>{error}</Alert>;
  const num = (v: string) => Math.max(0, Math.floor(Number(v) || 0));
  const hookUrl = window.location.origin + view.hook.path;
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Requests</h2>
        {form.enabled ? <span className="badge ok-badge">On</span> : <span className="badge muted-badge">Off</span>}
      </div>
      <p className="muted small">
        People can browse what TMDb knows and ask for titles the server does not have. Approved requests go to Radarr (movies),
        Sonarr (shows) or a webhook; Muncher never downloads anything itself. When a requested title turns up in a library, the
        request closes and the person who asked is told. Admins can always request, also in 4K, without waiting for approval.
      </p>
      <form onSubmit={save}>
        <label className="check">
          <input type="checkbox" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} /> Let
          people request titles
        </label>
        <div className="grid2">
          <Field label="Movies per person" hint="0 is unlimited">
            <input type="number" min={0} max={1000} value={form.movieQuota} onChange={(e) => setForm({ ...form, movieQuota: num(e.target.value) })} />
          </Field>
          <Field label="… every so many days">
            <input type="number" min={1} max={365} value={form.movieDays} onChange={(e) => setForm({ ...form, movieDays: num(e.target.value) })} />
          </Field>
          <Field label="Seasons per person" hint="0 is unlimited">
            <input type="number" min={0} max={1000} value={form.showQuota} onChange={(e) => setForm({ ...form, showQuota: num(e.target.value) })} />
          </Field>
          <Field label="… every so many days">
            <input type="number" min={1} max={365} value={form.showDays} onChange={(e) => setForm({ ...form, showDays: num(e.target.value) })} />
          </Field>
        </div>
        <label className="check">
          <input type="checkbox" checked={form.autoApproveUsers} onChange={(e) => setForm({ ...form, autoApproveUsers: e.target.checked })} />{" "}
          Approve requests at once, without an admin
        </label>
        <label className="check">
          <input type="checkbox" checked={form.usersCan4k} onChange={(e) => setForm({ ...form, usersCan4k: e.target.checked })} /> Everyone
          may request 4K copies (needs a 4K Radarr or Sonarr)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={form.childrenCanRequest}
            onChange={(e) => setForm({ ...form, childrenCanRequest: e.target.checked })}
          />{" "}
          Child accounts may request too (TMDb lists are not filtered by age)
        </label>
        <p className="muted small">Each person's own rules can be changed under People.</p>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">Save</button>
        </div>
      </form>

      <h3 className="small-head">Where approved requests go</h3>
      {targets.length === 0 ? (
        <p className="muted small">
          Nothing yet: approved requests wait for an admin to add the title by hand, then close by themselves when it turns up.
        </p>
      ) : (
        <ul className="list">
          {targets.map((t) => (
            <li key={t.id}>
              <div className="grow">
                <strong>{t.name}</strong>{" "}
                <span className="badge muted-badge">{KIND_NAMES[t.kind]}</span> {t.is4k && <span className="badge">4K</span>}{" "}
                {t.isDefault && <span className="badge ok-badge">Default</span>} {!t.enabled && <span className="badge warn-badge">Off</span>}
                <div className="muted small path">{t.baseUrl}</div>
              </div>
              <button className="small" onClick={() => setEditing(t)}>
                Edit
              </button>
              <button className="small danger" onClick={() => void remove(t)}>
                Remove
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="actions">
        <button onClick={() => setEditing("new")}>Add Radarr, Sonarr or a webhook</button>
      </div>

      <h3 className="small-head">Imports from Radarr and Sonarr</h3>
      <p className="muted small">
        So new files are picked up at once (also on network folders), add a webhook in Radarr and Sonarr: Settings → Connect → + →
        Webhook, with "On Import" and "On Upgrade" ticked, method POST, and these details.
      </p>
      <dl className="tech">
        <dt>URL</dt>
        <dd className="path">{hookUrl}</dd>
        <dt>Username</dt>
        <dd className="path">{view.hook.username}</dd>
        <dt>Password</dt>
        <dd className="path">
          {showPass ? view.hook.password : "••••••••••••"}{" "}
          <button type="button" className="link small" onClick={() => setShowPass(!showPass)}>
            {showPass ? "Hide" : "Show"}
          </button>{" "}
          <button type="button" className="link small" onClick={() => void navigator.clipboard?.writeText(view.hook.password)}>
            Copy
          </button>{" "}
          <button type="button" className="link small" onClick={() => void newPassword()}>
            New password
          </button>
        </dd>
      </dl>
      {editing && (
        <TargetDialog
          target={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void loadTargets();
          }}
        />
      )}
    </section>
  );
}

function TargetDialog({ target, onClose, onSaved }: { target: Target | null; onClose: () => void; onSaved: () => void }) {
  const [kind, setKind] = useState<Target["kind"]>(target?.kind ?? "radarr");
  const [name, setName] = useState(target?.name ?? "");
  const [baseUrl, setBaseUrl] = useState(target?.baseUrl ?? "");
  const [key, setKey] = useState("");
  const [is4k, setIs4k] = useState(target?.is4k ?? false);
  const [isDefault, setIsDefault] = useState(target?.isDefault ?? true);
  const [enabled, setEnabled] = useState(target?.enabled ?? true);
  const [opts, setOpts] = useState<TargetOptions>(target?.options ?? {});
  const [info, setInfo] = useState<TargetInfo | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const arr = kind !== "webhook";

  const body = () => {
    const b: Record<string, unknown> = { kind, name: name.trim() || KIND_NAMES[kind], baseUrl: baseUrl.trim(), is4k: arr && is4k, isDefault, enabled, options: opts };
    if (key.trim()) b.apiKey = key.trim();
    return b;
  };

  async function test(quiet = false) {
    setBusy(true);
    if (!quiet) setError("");
    try {
      const i = await api.post<TargetInfo>("/api/v1/admin/request-targets/test", { ...body(), id: target?.id });
      setInfo(i);
      // Sensible first choices on a new connection.
      setOpts((o) => ({
        ...o,
        qualityProfileId: o.qualityProfileId ?? i.qualityProfiles[0]?.id,
        rootFolder: o.rootFolder ?? i.rootFolders[0]?.name,
        languageProfileId: o.languageProfileId ?? i.languageProfiles?.[0]?.id,
      }));
    } catch (e) {
      if (!quiet) setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  // An existing Radarr or Sonarr: load its profiles and folders straight away.
  useEffect(() => {
    if (target && target.kind !== "webhook") void test(true);
  }, []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      if (target) await api.put(`/api/v1/admin/request-targets/${target.id}`, body());
      else await api.post("/api/v1/admin/request-targets", body());
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  const tags = opts.tags ?? [];
  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="card modal modal-wide" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label="Request target">
        <h2>{target ? `Edit ${target.name}` : "Where approved requests go"}</h2>
        {!target && (
          <Field label="Kind">
            <select
              value={kind}
              onChange={(e) => {
                setKind(e.target.value as Target["kind"]);
                setInfo(null);
                setOpts({});
              }}
            >
              <option value="radarr">Radarr (movies)</option>
              <option value="sonarr">Sonarr (shows)</option>
              <option value="webhook">Webhook (anything else)</option>
            </select>
          </Field>
        )}
        <div className="grid2">
          <Field label="Name">
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder={KIND_NAMES[kind]} maxLength={100} />
          </Field>
          <Field label={arr ? "Address" : "URL"} hint={arr ? `e.g. http://192.168.1.10:${kind === "radarr" ? 7878 : 8989}` : "Receives a JSON POST per approved request"}>
            <input value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} required spellCheck={false} />
          </Field>
        </div>
        <Field
          label={arr ? (target?.hasKey ? "Replace the API key" : "API key") : "Signing secret (optional)"}
          hint={
            arr
              ? `In ${KIND_NAMES[kind]}: Settings → General → Security. Stored encrypted, never shown again.`
              : "With a secret, each body is signed: X-Muncher-Signature is sha256= and the HMAC-SHA256 of the body."
          }
        >
          <input
            type="password"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            placeholder={target?.hasKey ? "••••••••  (leave empty to keep)" : ""}
          />
        </Field>
        <div className="actions">
          <button type="button" disabled={busy || !baseUrl.trim()} onClick={() => void test()}>
            {busy ? "Connecting…" : arr ? "Test and load profiles" : "Send a test"}
          </button>
          {info && <span className="badge ok-badge">{info.version} reached</span>}
        </div>
        {arr && info && (
          <>
            <div className="grid2">
              <Field label="Quality profile">
                <select value={opts.qualityProfileId ?? ""} onChange={(e) => setOpts({ ...opts, qualityProfileId: Number(e.target.value) })}>
                  {info.qualityProfiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Root folder">
                <select value={opts.rootFolder ?? ""} onChange={(e) => setOpts({ ...opts, rootFolder: e.target.value })}>
                  {info.rootFolders.map((r) => (
                    <option key={r.id} value={r.name}>
                      {r.name} {r.extra ? `(${r.extra})` : ""}
                    </option>
                  ))}
                </select>
              </Field>
              {kind === "radarr" && (
                <Field label="Add when the movie is" hint="Radarr's minimum availability">
                  <select value={opts.minimumAvailability ?? "released"} onChange={(e) => setOpts({ ...opts, minimumAvailability: e.target.value })}>
                    <option value="announced">Announced</option>
                    <option value="inCinemas">In cinemas</option>
                    <option value="released">Released</option>
                  </select>
                </Field>
              )}
              {kind === "sonarr" && (
                <Field label="Series type">
                  <select value={opts.seriesType ?? "standard"} onChange={(e) => setOpts({ ...opts, seriesType: e.target.value })}>
                    <option value="standard">Standard</option>
                    <option value="daily">Daily</option>
                    <option value="anime">Anime</option>
                  </select>
                </Field>
              )}
              {(info.languageProfiles?.length ?? 0) > 0 && (
                <Field label="Language profile" hint="Sonarr 3">
                  <select value={opts.languageProfileId ?? ""} onChange={(e) => setOpts({ ...opts, languageProfileId: Number(e.target.value) })}>
                    {info.languageProfiles!.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
            </div>
            {info.tags.length > 0 && (
              <div className="field">
                <span className="field-label">Tags</span>
                <div className="inline-form">
                  {info.tags.map((t) => (
                    <label key={t.id} className="check">
                      <input
                        type="checkbox"
                        checked={tags.includes(t.id)}
                        onChange={(e) => setOpts({ ...opts, tags: e.target.checked ? [...tags, t.id] : tags.filter((x) => x !== t.id) })}
                      />{" "}
                      {t.name}
                    </label>
                  ))}
                </div>
              </div>
            )}
            {kind === "sonarr" && (
              <label className="check">
                <input type="checkbox" checked={opts.seasonFolders ?? true} onChange={(e) => setOpts({ ...opts, seasonFolders: e.target.checked })} />{" "}
                Season folders
              </label>
            )}
            <label className="check">
              <input type="checkbox" checked={opts.search ?? true} onChange={(e) => setOpts({ ...opts, search: e.target.checked })} /> Start
              searching as soon as a title is added
            </label>
          </>
        )}
        {arr && (
          <label className="check">
            <input type="checkbox" checked={is4k} onChange={(e) => setIs4k(e.target.checked)} /> This server gets 4K requests
          </label>
        )}
        <label className="check">
          <input type="checkbox" checked={isDefault} onChange={(e) => setIsDefault(e.target.checked)} /> Default{" "}
          {arr ? `for ${kind === "radarr" ? "movie" : "show"} requests${is4k ? " in 4K" : ""}` : "when no Radarr or Sonarr fits"}
        </label>
        <label className="check">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> Switched on
        </label>
        <Alert>{error}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy || (arr && !info && !target)}>
            Save
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          {arr && !info && !target && <span className="muted small">Test the connection first, to choose a profile and folder.</span>}
        </div>
      </form>
    </div>
  );
}
