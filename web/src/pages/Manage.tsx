import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Batch, type Library, type ManagerSettings, type PlanResult, type ReportItem, type Templates } from "../api";
import { Alert, Field, Needs, needs, ask } from "../components";
import { count, relative, stepState } from "../format";
import { N_, t } from "../i18n";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const TEMPLATE_FIELDS: { key: keyof Templates; label: string; kind: "movie" | "show" }[] = [
  { key: "movieFolder", label: N_("Movie folder"), kind: "movie" },
  { key: "movieFile", label: N_("Movie file"), kind: "movie" },
  { key: "showFolder", label: N_("Show folder"), kind: "show" },
  { key: "seasonFolder", label: N_("Season folder"), kind: "show" },
  { key: "episodeFile", label: N_("Episode file"), kind: "show" },
];

const STATE_LABEL: Record<Batch["state"], string> = {
  planned: N_("Planned"),
  running: N_("Applying…"),
  done: N_("Applied"),
  failed: N_("Stopped"),
  undoing: N_("Undoing…"),
  undone: N_("Undone"),
};

const KIND_LABEL: Record<Batch["kind"], string> = { rename: N_("Rename"), export: N_("Export"), subtitles: N_("Subtitles") };

const OP_LABEL: Record<string, string> = { mkdir: N_("New folder"), move: N_("Move"), write: N_("Write"), trash: N_("To trash"), rmdir: N_("Remove empty folder") };

/** The file manager of one library: naming, renaming, export and reports. */
export function ManagePage({ id, libraries }: { id: string; libraries: Library[] }) {
  const lib = libraries.find((l) => l.id === id);
  const [settings, setSettings] = useState<ManagerSettings | null>(null);
  const [batches, setBatches] = useState<Batch[]>([]);
  const [open, setOpen] = useState<{ batch: Batch; conflicts: PlanResult["conflicts"]; unchanged?: number } | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");

  const loadBatches = useCallback(() => {
    api
      .get<Batch[]>(`/api/v1/admin/libraries/${id}/manager/batches`)
      .then(setBatches)
      .catch((e) => setError(message(e)));
  }, [id]);
  useEffect(() => {
    api
      .get<ManagerSettings>(`/api/v1/admin/libraries/${id}/manager`)
      .then(setSettings)
      .catch((e) => setError(message(e)));
    loadBatches();
  }, [id, loadBatches]);

  async function plan(path: string, body?: unknown) {
    setError("");
    setNote("");
    try {
      const r = await api.post<PlanResult>(`/api/v1/admin/libraries/${id}/manager/${path}`, body);
      if (!r.batch) {
        setOpen(null);
        setNote(
          r.conflicts.length > 0
            ? t("Nothing can change: {titles} clash with others.", { titles: count(r.conflicts.length, "title") })
            : t("Everything is already in order. Nothing to change."),
        );
        if (r.conflicts.length > 0) setOpen({ batch: emptyBatch(id), conflicts: r.conflicts, unchanged: r.unchanged });
        return;
      }
      setOpen({ batch: r.batch, conflicts: r.conflicts, unchanged: r.unchanged });
      loadBatches();
    } catch (e) {
      setError(message(e));
    }
  }

  async function show(b: Batch) {
    try {
      setOpen({ batch: await api.get<Batch>(`/api/v1/admin/manager/batches/${b.id}`), conflicts: [] });
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <>
      <div className="muted">
        <Link to="/admin/libraries" className="crumb">
          {t("Libraries")}
        </Link>
      </div>
      <div className="page-head">
        <h1>{lib ? t("Manage {name}", { name: lib.name }) : t("Manage library")}</h1>
        {settings && (
          <span className={settings.writeMode === "managed" ? "badge warn-badge" : "badge muted-badge"}>
            {settings.writeMode === "managed" ? t("Managed: may change files") : t("Read-only")}
          </span>
        )}
      </div>
      <Alert>{error}</Alert>
      {settings && lib && <NamingPanel lib={lib} settings={settings} onSaved={setSettings} />}

      <section className="panel">
        <h2>{t("Organise")}</h2>
        <p className="muted small">
          {t(
            "Every change is planned first, so you can look it over. Applying it is recorded step by step: if the server stops half-way it carries on where it left off, and every batch can be undone. Nothing is deleted: replaced files go to a",
          )}{" "}
          <span className="path">.muncher-trash</span> {t("folder in the library.")}
        </p>
        <div className="actions">
          <button className="primary" onClick={() => void plan("rename")}>
            {t("Plan rename")}
          </button>
          <ExportButton onPlan={(o) => void plan("export", o)} />
        </div>
        <Alert kind="info">{note}</Alert>
      </section>

      {open && (
        <BatchView
          key={open.batch.id}
          initial={open.batch}
          conflicts={open.conflicts}
          unchanged={open.unchanged}
          managed={settings?.writeMode === "managed"}
          onChanged={loadBatches}
          onClose={() => setOpen(null)}
        />
      )}

      <section className="panel">
        <h2>{t("History")}</h2>
        {batches.length === 0 ? (
          <p className="muted small">{t("No changes planned or made yet.")}</p>
        ) : (
          <ul className="list">
            {batches.map((b) => (
              <li key={b.id}>
                <div className="grow">
                  <strong>{t(KIND_LABEL[b.kind])}</strong> <span className={`badge ${stateBadge(b.state)}`}>{t(STATE_LABEL[b.state])}</span>
                  <div className="muted small">
                    {summaryLine(b)} · {relative(b.createdAt)}
                  </div>
                  {b.error && <div className="error small">{b.error}</div>}
                </div>
                <button className="small" onClick={() => void show(b)}>
                  {t("View")}
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      <ReportsPanel id={id} kind={lib && lib.kind !== "movie" ? "show" : "movie"} />
    </>
  );
}

function emptyBatch(libraryId: string): Batch {
  return { id: "conflicts", libraryId, kind: "rename", state: "planned", summary: {}, createdAt: new Date().toISOString(), ops: [] };
}

function stateBadge(s: Batch["state"]) {
  return s === "done" ? "ok-badge" : s === "failed" ? "warn-badge" : "muted-badge";
}

function summaryLine(b: Batch) {
  const s = b.summary ?? {};
  const n = typeof s.changes === "number" ? s.changes : 0;
  if (b.kind === "subtitles") return t("{language} subtitle", { language: String(s.language ?? "").toUpperCase() });
  return count(n, "title");
}

// ── naming ───────────────────────────────────────────────────────────────

function NamingPanel(props: { lib: Library; settings: ManagerSettings; onSaved: (s: ManagerSettings) => void }) {
  const { settings } = props;
  const [managed, setManaged] = useState(settings.writeMode === "managed");
  const [tpl, setTpl] = useState<Templates>(settings.templates);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (
      managed &&
      settings.writeMode !== "managed" &&
      !(await ask(
        t("Let Muncher rename, move and write files in the folders of {name}? It only does so when you apply a plan, and each plan can be undone.", {
          name: props.lib.name,
        }),
      ))
    )
      return;
    setBusy(true);
    setError("");
    setNote("");
    try {
      const s = await api.put<ManagerSettings>(`/api/v1/admin/libraries/${props.lib.id}/manager`, {
        writeMode: managed ? "managed" : "readonly",
        templates: tpl,
      });
      props.onSaved(s);
      setTpl(s.templates);
      setNote(t("Saved."));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  // Anime and documentary libraries hold both, so they have both sets of names.
  const mixed = props.lib.kind === "anime" || props.lib.kind === "documentary";
  const fields = TEMPLATE_FIELDS.filter((f) => mixed || f.kind === props.lib.kind);
  return (
    <section className="panel">
      <h2>{t("Naming")}</h2>
      <form onSubmit={submit}>
        <label className="check">
          <input type="checkbox" checked={managed} onChange={(e) => setManaged(e.target.checked)} />
          <span>
            <strong>{t("Managed:")}</strong>{" "}
            {t("Muncher may rename and move files and write NFO files, artwork and subtitles in this library's folders.")}
          </span>
        </label>
        {!managed && <p className="muted small">{t("While the library is read-only, plans can be made and looked at, but not applied.")}</p>}
        <div className="grid2">
          {fields.map((f) => (
            <Field key={f.key} label={t(f.label)} hint={t("Default: {value}", { value: settings.defaults[f.key] })}>
              <input className="mono" value={tpl[f.key]} onChange={(e) => setTpl({ ...tpl, [f.key]: e.target.value })} spellCheck={false} />
            </Field>
          ))}
        </div>
        <p className="muted small">
          {t("Fields: {list}.", { list: settings.fields.map((f) => `{${f}}`).join(" ") })} <span className="path">{"{season:02}"}</span>{" "}
          {t("pads numbers; text in")} <span className="path">[ ]</span> {t("is left out when a field in it is empty.")}
        </p>
        <p className="small">
          {t("Example:")} <span className="path">{props.lib.kind === "movie" ? settings.examples.movie : settings.examples.episode}</span>{" "}
          <span className="muted">{t("(as saved)")}</span>
        </p>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy}>
            {t("Save")}
          </button>
          <button type="button" disabled={busy} onClick={() => setTpl(settings.defaults)}>
            {t("Use defaults")}
          </button>
        </div>
      </form>
    </section>
  );
}

function ExportButton({ onPlan }: { onPlan: (o: { nfo: boolean; artwork: boolean; overwrite: boolean }) => void }) {
  const [openForm, setOpenForm] = useState(false);
  const [nfo, setNfo] = useState(true);
  const [artwork, setArtwork] = useState(true);
  const [overwrite, setOverwrite] = useState(false);
  if (!openForm) return <button onClick={() => setOpenForm(true)}>{t("Export NFO and artwork…")}</button>;
  return (
    <div className="inline-form">
      <label className="check">
        <input type="checkbox" checked={nfo} onChange={(e) => setNfo(e.target.checked)} /> {t("NFO files")}
      </label>
      <label className="check">
        <input type="checkbox" checked={artwork} onChange={(e) => setArtwork(e.target.checked)} /> {t("Artwork")}
      </label>
      <label className="check">
        <input type="checkbox" checked={overwrite} onChange={(e) => setOverwrite(e.target.checked)} /> {t("Replace existing files")}
      </label>
      <button disabled={!nfo && !artwork} onClick={() => onPlan({ nfo, artwork, overwrite })}>
        {t("Plan export")}
      </button>
      <button className="link" onClick={() => setOpenForm(false)}>
        {t("Cancel")}
      </button>
      <Needs list={needs(!nfo && !artwork && t("Tick NFO files, artwork or both."))} />
    </div>
  );
}

// ── one batch ────────────────────────────────────────────────────────────

const SHOWN = 300;

function BatchView(props: {
  initial: Batch;
  conflicts: PlanResult["conflicts"];
  unchanged?: number;
  managed: boolean;
  onChanged: () => void;
  onClose: () => void;
}) {
  const [b, setB] = useState(props.initial);
  const [error, setError] = useState("");
  const [all, setAll] = useState(false);
  const real = b.id !== "conflicts";
  const busy = b.state === "running" || b.state === "undoing";
  const [waiting, setWaiting] = useState(false);

  // Follow a batch while it is being applied or undone.
  useEffect(() => {
    if (!real || (!busy && !waiting)) return;
    const timer = setInterval(() => {
      api
        .get<Batch>(`/api/v1/admin/manager/batches/${b.id}`)
        .then((nb) => {
          setB(nb);
          if (nb.state !== "running" && nb.state !== "undoing" && nb.state !== b.state) {
            setWaiting(false);
            props.onChanged();
          }
        })
        .catch(() => undefined);
    }, 1000);
    return () => clearInterval(timer);
  }, [real, busy, waiting, b.id, b.state, props]);

  async function run(what: "apply" | "undo") {
    setError("");
    if (what === "undo" && !(await ask(t("Put every file back where it was before this batch?")))) return;
    try {
      await api.post(`/api/v1/admin/manager/batches/${b.id}/${what}`);
      setWaiting(true);
      props.onChanged();
    } catch (e) {
      setError(message(e));
    }
  }

  async function discard() {
    try {
      await api.del(`/api/v1/admin/manager/batches/${b.id}`);
      props.onChanged();
      props.onClose();
    } catch (e) {
      setError(message(e));
    }
  }

  const ops = b.ops ?? [];
  const shown = all ? ops : ops.slice(0, SHOWN);
  const done = ops.filter((o) => o.state === "done").length;
  return (
    <section className="panel batch">
      <div className="panel-head">
        <h2>
          {real ? t(KIND_LABEL[b.kind]) : t("Clashes")} {real && <span className={`badge ${stateBadge(b.state)}`}>{t(STATE_LABEL[b.state])}</span>}
        </h2>
        <button className="small" onClick={props.onClose}>
          {t("Close")}
        </button>
      </div>
      {real && (
        <p className="muted small">
          {summaryLine(b)} · {count(ops.length, "step")}
          {props.unchanged ? ` · ${t("{n} already in order", { n: props.unchanged })}` : ""}
          {(busy || b.state === "done" || b.state === "failed") && ` · ${t("{n} done", { n: done })}`}
        </p>
      )}
      {b.error && <Alert>{b.error}</Alert>}
      {props.conflicts.length > 0 && (
        <>
          <h3 className="small-head">{t("Left alone because their new names clash")}</h3>
          <ul className="plain-list small">
            {props.conflicts.map((c) => (
              <li key={c.itemId + c.reason}>
                <Link to={`/item/${c.itemId}`}>{c.title}</Link> <span className="muted">: {c.reason}</span>
              </li>
            ))}
          </ul>
        </>
      )}
      {ops.length > 0 && (
        <div className="table-wrap">
          <table className="ops">
            <thead>
              <tr>
                <th>{t("Step")}</th>
                <th>{t("From")}</th>
                <th>{t("To")}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {shown.map((o) => (
                <tr key={o.seq} className={o.state === "failed" ? "error" : ""}>
                  <td className="nowrap">{OP_LABEL[o.op] ? t(OP_LABEL[o.op]) : o.op}</td>
                  <td className="path">{o.src}</td>
                  <td className="path">{o.dst}</td>
                  <td className="nowrap muted small" title={o.error}>
                    {o.state === "planned" ? "" : stepState(o.state)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {!all && ops.length > SHOWN && (
            <button className="link" onClick={() => setAll(true)}>
              {t("Show all {n} steps", { n: ops.length })}
            </button>
          )}
        </div>
      )}
      <Alert>{error}</Alert>
      {real && (
        <div className="actions">
          {(b.state === "planned" || b.state === "failed") && (
            <button className="primary" disabled={!props.managed || waiting} onClick={() => void run("apply")}>
              {b.state === "failed" ? t("Carry on") : t("Apply")}
            </button>
          )}
          {(b.state === "done" || b.state === "failed") && (
            <button disabled={!props.managed || waiting} onClick={() => void run("undo")}>
              {t("Undo")}
            </button>
          )}
          {b.state === "planned" && (
            <button className="danger" onClick={() => void discard()}>
              {t("Discard plan")}
            </button>
          )}
          {!props.managed && (b.state === "planned" || b.state === "done" || b.state === "failed") && (
            <span className="muted small">{t("Make the library managed to apply or undo.")}</span>
          )}
          {(busy || waiting) && <span className="muted small">{t("Working…")}</span>}
        </div>
      )}
    </section>
  );
}

// ── reports ──────────────────────────────────────────────────────────────

const REPORTS: { key: string; label: string; help: string }[] = [
  { key: "unmatched", label: N_("Not matched"), help: N_("No TMDb match yet") },
  { key: "broken", label: N_("Broken"), help: N_("Missing files, or files that could not be analysed") },
  { key: "duplicates", label: N_("Duplicates"), help: N_("The same title more than once, or several versions") },
  { key: "low_quality", label: N_("Low quality"), help: N_("Video below the height you chose") },
  { key: "missing_subtitles", label: N_("Missing subtitles"), help: N_("No subtitle in the language you chose") },
  { key: "missing_episodes", label: N_("Missing episodes"), help: N_("Aired episodes the library does not have") },
];

function ReportsPanel({ id, kind }: { id: string; kind: "movie" | "show" }) {
  const [lang, setLang] = useState(() => localStorage.getItem("muncher.reportLang") ?? "");
  const [minHeight, setMinHeight] = useState(720);
  const [episodes, setEpisodes] = useState(kind === "show");
  const [data, setData] = useState<{ reports: Record<string, ReportItem[]>; note: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function run(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    localStorage.setItem("muncher.reportLang", lang);
    const q = new URLSearchParams({ minHeight: String(minHeight) });
    if (lang) q.set("subtitleLanguage", lang);
    if (episodes && kind === "show") q.set("episodes", "true");
    try {
      setData(await api.get(`/api/v1/admin/libraries/${id}/reports?${q}`));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel">
      <h2>{t("Reports")}</h2>
      <form onSubmit={run} className="inline-form">
        <label>
          <span className="muted small">{t("Subtitle language")}</span>{" "}
          <input value={lang} onChange={(e) => setLang(e.target.value.toLowerCase())} maxLength={3} size={4} placeholder="sk" pattern="[a-z]{2,3}" />
        </label>
        <label>
          <span className="muted small">{t("Lowest height")}</span>{" "}
          <select value={minHeight} onChange={(e) => setMinHeight(Number(e.target.value))}>
            <option value={480}>480p</option>
            <option value={720}>720p</option>
            <option value={1080}>1080p</option>
            <option value={2160}>2160p</option>
          </select>
        </label>
        {kind === "show" && (
          <label className="check">
            <input type="checkbox" checked={episodes} onChange={(e) => setEpisodes(e.target.checked)} /> {t("Missing episodes (asks TMDb)")}
          </label>
        )}
        <button className="primary" disabled={busy}>
          {busy ? t("Checking…") : t("Check")}
        </button>
      </form>
      <Alert>{error}</Alert>
      {data?.note && <Alert kind="info">{data.note}</Alert>}
      {data &&
        REPORTS.filter((r) => data.reports[r.key] !== undefined && (r.key !== "missing_episodes" || kind === "show")).map((r) => {
          const list = data.reports[r.key] ?? [];
          return (
            <details key={r.key} className="report" open={list.length > 0 && list.length <= 20}>
              <summary>
                <strong>{t(r.label)}</strong> <span className={list.length ? "badge warn-badge" : "badge ok-badge"}>{list.length}</span>{" "}
                <span className="muted small">{t(r.help)}</span>
              </summary>
              <ul className="plain-list small">
                {list.map((it, i) => (
                  <li key={it.itemId + i}>
                    <Link to={`/item/${it.itemId}`}>{it.title}</Link> {it.detail && <span className="muted">: {it.detail}</span>}
                  </li>
                ))}
              </ul>
            </details>
          );
        })}
    </section>
  );
}
