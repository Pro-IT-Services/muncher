import { useEffect, useState, type FormEvent } from "react";
import { api, type RequestSettings, type RequestSettingsView, type Target, type TargetInfo, type TargetOptions } from "../api";
import { copyText } from "../clipboard";
import { Alert, Backdrop, Field, Needs, needs, ask } from "../components";
import { N_, t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const KIND_NAMES: Record<Target["kind"], string> = { radarr: N_("Radarr"), sonarr: N_("Sonarr"), webhook: N_("Webhook") };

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
      setNote(t("Saved."));
    } catch (err) {
      setError(message(err));
    }
  }

  async function newPassword() {
    if (!(await ask(t("Make a new password? Radarr and Sonarr then need it before they can report imports again.")))) return;
    try {
      setView(await api.post<RequestSettingsView>("/api/v1/admin/settings/requests/hook-password"));
      setShowPass(true);
    } catch (err) {
      setError(message(err));
    }
  }

  async function remove(target: Target) {
    if (!(await ask(t("Remove {name}? Requests sent to it keep their history.", { name: target.name })))) return;
    try {
      await api.del(`/api/v1/admin/request-targets/${target.id}`);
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
        <h2>{t("Requests")}</h2>
        {form.enabled ? <span className="badge ok-badge">{t("On")}</span> : <span className="badge muted-badge">{t("Off")}</span>}
      </div>
      <p className="muted small">
        {t(
          "People can browse what TMDb knows and ask for titles the server does not have. Approved requests go to Radarr (movies), Sonarr (shows) or a webhook; Muncher never downloads anything itself. When a requested title turns up in a library, the request closes and the person who asked is told. Admins can always request, also in 4K, without waiting for approval.",
        )}
      </p>
      <form onSubmit={save}>
        <label className="check">
          <input type="checkbox" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} />{" "}
          {t("Let people request titles")}
        </label>
        <div className="grid2">
          <Field label={t("Movies per person")} hint={t("0 is unlimited")}>
            <input type="number" min={0} max={1000} value={form.movieQuota} onChange={(e) => setForm({ ...form, movieQuota: num(e.target.value) })} />
          </Field>
          <Field label={t("… every so many days")}>
            <input type="number" min={1} max={365} value={form.movieDays} onChange={(e) => setForm({ ...form, movieDays: num(e.target.value) })} />
          </Field>
          <Field label={t("Seasons per person")} hint={t("0 is unlimited")}>
            <input type="number" min={0} max={1000} value={form.showQuota} onChange={(e) => setForm({ ...form, showQuota: num(e.target.value) })} />
          </Field>
          <Field label={t("… every so many days")}>
            <input type="number" min={1} max={365} value={form.showDays} onChange={(e) => setForm({ ...form, showDays: num(e.target.value) })} />
          </Field>
        </div>
        <label className="check">
          <input type="checkbox" checked={form.autoApproveUsers} onChange={(e) => setForm({ ...form, autoApproveUsers: e.target.checked })} />{" "}
          {t("Approve requests at once, without an admin")}
        </label>
        <label className="check">
          <input type="checkbox" checked={form.usersCan4k} onChange={(e) => setForm({ ...form, usersCan4k: e.target.checked })} />{" "}
          {t("Everyone may request 4K copies (needs a 4K Radarr or Sonarr)")}
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={form.childrenCanRequest}
            onChange={(e) => setForm({ ...form, childrenCanRequest: e.target.checked })}
          />{" "}
          {t("Child accounts may request too (TMDb lists are not filtered by age)")}
        </label>
        <p className="muted small">{t("Each person's own rules can be changed under People.")}</p>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">{t("Save")}</button>
        </div>
      </form>

      <h3 className="small-head">{t("Where approved requests go")}</h3>
      {targets.length === 0 ? (
        <p className="muted small">
          {t("Nothing yet: approved requests wait for an admin to add the title by hand, then close by themselves when it turns up.")}
        </p>
      ) : (
        <ul className="list">
          {targets.map((x) => (
            <li key={x.id}>
              <div className="grow">
                <strong>{x.name}</strong>{" "}
                <span className="badge muted-badge">{t(KIND_NAMES[x.kind])}</span> {x.is4k && <span className="badge">4K</span>}{" "}
                {x.isDefault && <span className="badge ok-badge">{t("Default")}</span>} {!x.enabled && <span className="badge warn-badge">{t("Off")}</span>}
                <div className="muted small path">{x.baseUrl}</div>
              </div>
              <button className="small" onClick={() => setEditing(x)}>
                {t("Edit")}
              </button>
              <button className="small danger" onClick={() => void remove(x)}>
                {t("Remove")}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="actions">
        <button onClick={() => setEditing("new")}>{t("Add Radarr, Sonarr or a webhook")}</button>
      </div>

      <h3 className="small-head">{t("Imports from Radarr and Sonarr")}</h3>
      <p className="muted small">
        {t(
          "So new files are picked up at once (also on network folders), add a webhook in Radarr and Sonarr: Settings → Connect → + → Webhook, with \"On Import\" and \"On Upgrade\" ticked, method POST, and these details.",
        )}
      </p>
      <dl className="tech">
        <dt>{t("URL")}</dt>
        <dd className="path">{hookUrl}</dd>
        <dt>{t("Username")}</dt>
        <dd className="path">{view.hook.username}</dd>
        <dt>{t("Password")}</dt>
        <dd className="path">
          {showPass ? view.hook.password : "••••••••••••"}{" "}
          <button type="button" className="link small" onClick={() => setShowPass(!showPass)}>
            {showPass ? t("Hide password") : t("Show password")}
          </button>{" "}
          <button type="button" className="link small" onClick={() => void copyText(view.hook.password).then((ok) => ok || setShowPass(true))}>
            {t("Copy")}
          </button>{" "}
          <button type="button" className="link small" onClick={() => void newPassword()}>
            {t("New password")}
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
  const missing = needs(!baseUrl.trim() && t("Enter the address."), arr && !info && !target && t("Test the connection first: it loads the quality profiles and folders."));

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
    <Backdrop onClose={onClose}>
      <form className="card modal modal-wide" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={t("Request target")}>
        <h2>{target ? t("Edit {name}", { name: target.name }) : t("Where approved requests go")}</h2>
        {!target && (
          <Field label={t("Kind")}>
            <select
              value={kind}
              onChange={(e) => {
                setKind(e.target.value as Target["kind"]);
                setInfo(null);
                setOpts({});
              }}
            >
              <option value="radarr">{t("Radarr (movies)")}</option>
              <option value="sonarr">{t("Sonarr (shows)")}</option>
              <option value="webhook">{t("Webhook (anything else)")}</option>
            </select>
          </Field>
        )}
        <div className="grid2">
          <Field label={t("Name")}>
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder={KIND_NAMES[kind]} maxLength={100} />
          </Field>
          <Field
            label={arr ? t("Address") : t("URL")}
            hint={arr ? t("e.g. {example}", { example: `http://192.168.1.10:${kind === "radarr" ? 7878 : 8989}` }) : t("Receives a JSON POST per approved request")}
          >
            <input value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} required spellCheck={false} />
          </Field>
        </div>
        <Field
          label={arr ? (target?.hasKey ? t("Replace the API key") : t("API key")) : t("Signing secret (optional)")}
          hint={
            arr
              ? t("In {app}: Settings → General → Security. Stored encrypted, never shown again.", { app: KIND_NAMES[kind] })
              : t("With a secret, each body is signed: X-Muncher-Signature is sha256= and the HMAC-SHA256 of the body.")
          }
        >
          <input
            type="password"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            autoComplete="off"
            spellCheck={false}
            placeholder={target?.hasKey ? t("••••••••  (leave empty to keep)") : ""}
          />
        </Field>
        <div className="actions">
          <button type="button" disabled={busy || !baseUrl.trim()} title={baseUrl.trim() ? undefined : t("Enter the address.")} onClick={() => void test()}>
            {busy ? t("Connecting…") : arr ? t("Test and load profiles") : t("Send a test")}
          </button>
          {info && <span className="badge ok-badge">{t("{version} reached", { version: info.version })}</span>}
        </div>
        {arr && info && (
          <>
            <div className="grid2">
              <Field label={t("Quality profile")}>
                <select value={opts.qualityProfileId ?? ""} onChange={(e) => setOpts({ ...opts, qualityProfileId: Number(e.target.value) })}>
                  {info.qualityProfiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={t("Root folder")}>
                <select value={opts.rootFolder ?? ""} onChange={(e) => setOpts({ ...opts, rootFolder: e.target.value })}>
                  {info.rootFolders.map((r) => (
                    <option key={r.id} value={r.name}>
                      {r.name} {r.extra ? `(${r.extra})` : ""}
                    </option>
                  ))}
                </select>
              </Field>
              {kind === "radarr" && (
                <Field label={t("Add when the movie is")} hint={t("Radarr's minimum availability")}>
                  <select value={opts.minimumAvailability ?? "released"} onChange={(e) => setOpts({ ...opts, minimumAvailability: e.target.value })}>
                    <option value="announced">{t("Announced")}</option>
                    <option value="inCinemas">{t("In cinemas")}</option>
                    <option value="released">{t("Released")}</option>
                  </select>
                </Field>
              )}
              {kind === "sonarr" && (
                <Field label={t("Series type")}>
                  <select value={opts.seriesType ?? "standard"} onChange={(e) => setOpts({ ...opts, seriesType: e.target.value })}>
                    <option value="standard">{t("Standard")}</option>
                    <option value="daily">{t("Daily")}</option>
                    <option value="anime">{t("Anime")}</option>
                  </select>
                </Field>
              )}
              {(info.languageProfiles?.length ?? 0) > 0 && (
                <Field label={t("Language profile")} hint="Sonarr 3">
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
                <span className="field-label">{t("Tags")}</span>
                <div className="inline-form">
                  {info.tags.map((tag) => (
                    <label key={tag.id} className="check">
                      <input
                        type="checkbox"
                        checked={tags.includes(tag.id)}
                        onChange={(e) => setOpts({ ...opts, tags: e.target.checked ? [...tags, tag.id] : tags.filter((x) => x !== tag.id) })}
                      />{" "}
                      {tag.name}
                    </label>
                  ))}
                </div>
              </div>
            )}
            {kind === "sonarr" && (
              <label className="check">
                <input type="checkbox" checked={opts.seasonFolders ?? true} onChange={(e) => setOpts({ ...opts, seasonFolders: e.target.checked })} />{" "}
                {t("Season folders")}
              </label>
            )}
            <label className="check">
              <input type="checkbox" checked={opts.search ?? true} onChange={(e) => setOpts({ ...opts, search: e.target.checked })} />{" "}
              {t("Start searching as soon as a title is added")}
            </label>
          </>
        )}
        {arr && (
          <label className="check">
            <input type="checkbox" checked={is4k} onChange={(e) => setIs4k(e.target.checked)} /> {t("This server gets 4K requests")}
          </label>
        )}
        <label className="check">
          <input type="checkbox" checked={isDefault} onChange={(e) => setIsDefault(e.target.checked)} />{" "}
          {!arr
            ? t("Default when no Radarr or Sonarr fits")
            : kind === "radarr"
              ? is4k
                ? t("Default for movie requests in 4K")
                : t("Default for movie requests")
              : is4k
                ? t("Default for show requests in 4K")
                : t("Default for show requests")}
        </label>
        <label className="check">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> {t("Switched on")}
        </label>
        <Alert>{error}</Alert>
        <Needs list={missing} />
        <div className="actions">
          <button className="primary" disabled={busy || missing.length > 0}>
            {t("Save")}
          </button>
          <button type="button" onClick={onClose}>
            {t("Cancel")}
          </button>
          {arr && !info && !target && <span className="muted small">{t("Test the connection first, to choose a profile and folder.")}</span>}
        </div>
      </form>
    </Backdrop>
  );
}
