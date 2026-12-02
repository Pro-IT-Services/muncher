import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Batch, type Library, type ManagerSettings, type PlanResult, type ReportItem, type Templates } from "../api";
import { Alert, Field } from "../components";
import { relative } from "../format";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const TEMPLATE_FIELDS: { key: keyof Templates; label: string; kind: "movie" | "show" }[] = [
  { key: "movieFolder", label: "Movie folder", kind: "movie" },
  { key: "movieFile", label: "Movie file", kind: "movie" },
  { key: "showFolder", label: "Show folder", kind: "show" },
  { key: "seasonFolder", label: "Season folder", kind: "show" },
  { key: "episodeFile", label: "Episode file", kind: "show" },
];

const STATE_LABEL: Record<Batch["state"], string> = {
  planned: "Planned",
  running: "Applying…",
  done: "Applied",
  failed: "Stopped",
  undoing: "Undoing…",
  undone: "Undone",
};

const KIND_LABEL: Record<Batch["kind"], string> = { rename: "Rename", export: "Export", subtitles: "Subtitles" };

const OP_LABEL: Record<string, string> = { mkdir: "New folder", move: "Move", write: "Write", trash: "To trash", rmdir: "Remove empty folder" };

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
            ? `Nothing can change: ${r.conflicts.length} title(s) clash with others.`
            : "Everything is already in order. Nothing to change.",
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
          Libraries
        </Link>
      </div>
      <div className="page-head">
        <h1>Manage {lib?.name ?? "library"}</h1>
        {settings && (
          <span className={settings.writeMode === "managed" ? "badge warn-badge" : "badge muted-badge"}>
            {settings.writeMode === "managed" ? "Managed: may change files" : "Read-only"}
          </span>
        )}
      </div>
      <Alert>{error}</Alert>
      {settings && lib && <NamingPanel lib={lib} settings={settings} onSaved={setSettings} />}

      <section className="panel">
        <h2>Organise</h2>
        <p className="muted small">
          Every change is planned first, so you can look it over. Applying it is recorded step by step: if the server stops
          half-way it carries on where it left off, and every batch can be undone. Nothing is deleted: replaced files go to a{" "}
          <span className="path">.muncher-trash</span> folder in the library.
        </p>
        <div className="actions">
          <button className="primary" onClick={() => void plan("rename")}>
            Plan rename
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
        <h2>History</h2>
        {batches.length === 0 ? (
          <p className="muted small">No changes planned or made yet.</p>
        ) : (
          <ul className="list">
            {batches.map((b) => (
              <li key={b.id}>
                <div className="grow">
                  <strong>{KIND_LABEL[b.kind]}</strong> <span className={`badge ${stateBadge(b.state)}`}>{STATE_LABEL[b.state]}</span>
                  <div className="muted small">
                    {summaryLine(b)} · {relative(b.createdAt)}
                  </div>
                  {b.error && <div className="error small">{b.error}</div>}
                </div>
                <button className="small" onClick={() => void show(b)}>
                  Open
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
  if (b.kind === "subtitles") return `${String(s.language ?? "").toUpperCase()} subtitle`;
  return `${n} title(s)`;
}

// ── naming ───────────────────────────────────────────────────────────────

function NamingPanel(props: { lib: Library; settings: ManagerSettings; onSaved: (s: ManagerSettings) => void }) {
  const { settings } = props;
  const [managed, setManaged] = useState(settings.writeMode === "managed");
  const [t, setT] = useState<Templates>(settings.templates);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (
      managed &&
      settings.writeMode !== "managed" &&
      !confirm(
        `Let Muncher rename, move and write files in the folders of ${props.lib.name}? It only does so when you apply a plan, and each plan can be undone.`,
      )
    )
      return;
    setBusy(true);
    setError("");
    setNote("");
    try {
      const s = await api.put<ManagerSettings>(`/api/v1/admin/libraries/${props.lib.id}/manager`, {
        writeMode: managed ? "managed" : "readonly",
        templates: t,
      });
      props.onSaved(s);
      setT(s.templates);
      setNote("Saved.");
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
      <h2>Naming</h2>
      <form onSubmit={submit}>
        <label className="check">
          <input type="checkbox" checked={managed} onChange={(e) => setManaged(e.target.checked)} />
          <span>
            <strong>Managed:</strong> Muncher may rename and move files and write NFO files, artwork and subtitles in this
            library's folders.
          </span>
        </label>
        {!managed && <p className="muted small">While the library is read-only, plans can be made and looked at, but not applied.</p>}
        <div className="grid2">
          {fields.map((f) => (
            <Field key={f.key} label={f.label} hint={`Default: ${settings.defaults[f.key]}`}>
              <input className="mono" value={t[f.key]} onChange={(e) => setT({ ...t, [f.key]: e.target.value })} spellCheck={false} />
            </Field>
          ))}
        </div>
        <p className="muted small">
          Fields: {settings.fields.map((f) => `{${f}}`).join(" ")}. <span className="path">{"{season:02}"}</span> pads numbers;
          text in <span className="path">[ ]</span> is left out when a field in it is empty.
        </p>
        <p className="small">
          Example: <span className="path">{props.lib.kind === "movie" ? settings.examples.movie : settings.examples.episode}</span>{" "}
          <span className="muted">(as saved)</span>
        </p>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy}>
            Save
          </button>
          <button type="button" disabled={busy} onClick={() => setT(settings.defaults)}>
            Use defaults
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
  if (!openForm) return <button onClick={() => setOpenForm(true)}>Export NFO and artwork…</button>;
  return (
    <div className="inline-form">
      <label className="check">
        <input type="checkbox" checked={nfo} onChange={(e) => setNfo(e.target.checked)} /> NFO files
      </label>
      <label className="check">
        <input type="checkbox" checked={artwork} onChange={(e) => setArtwork(e.target.checked)} /> Artwork
      </label>
      <label className="check">
        <input type="checkbox" checked={overwrite} onChange={(e) => setOverwrite(e.target.checked)} /> Replace existing files
      </label>
      <button disabled={!nfo && !artwork} onClick={() => onPlan({ nfo, artwork, overwrite })}>
        Plan export
      </button>
      <button className="link" onClick={() => setOpenForm(false)}>
        Cancel
      </button>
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
    const t = setInterval(() => {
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
    return () => clearInterval(t);
  }, [real, busy, waiting, b.id, b.state, props]);

  async function run(what: "apply" | "undo") {
    setError("");
    if (what === "undo" && !confirm("Put every file back where it was before this batch?")) return;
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
          {real ? KIND_LABEL[b.kind] : "Clashes"} {real && <span className={`badge ${stateBadge(b.state)}`}>{STATE_LABEL[b.state]}</span>}
        </h2>
        <button className="small" onClick={props.onClose}>
          Close
        </button>
      </div>
      {real && (
        <p className="muted small">
          {summaryLine(b)} · {ops.length} step(s)
          {props.unchanged ? ` · ${props.unchanged} already in order` : ""}
          {(busy || b.state === "done" || b.state === "failed") && ` · ${done} done`}
        </p>
      )}
      {b.error && <Alert>{b.error}</Alert>}
      {props.conflicts.length > 0 && (
        <>
          <h3 className="small-head">Left alone because their new names clash</h3>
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
                <th>Step</th>
                <th>From</th>
                <th>To</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {shown.map((o) => (
                <tr key={o.seq} className={o.state === "failed" ? "error" : ""}>
                  <td className="nowrap">{OP_LABEL[o.op] ?? o.op}</td>
                  <td className="path">{o.src}</td>
                  <td className="path">{o.dst}</td>
                  <td className="nowrap muted small" title={o.error}>
                    {o.state === "planned" ? "" : o.state}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {!all && ops.length > SHOWN && (
            <button className="link" onClick={() => setAll(true)}>
              Show all {ops.length} steps
            </button>
          )}
        </div>
      )}
      <Alert>{error}</Alert>
      {real && (
        <div className="actions">
          {(b.state === "planned" || b.state === "failed") && (
            <button className="primary" disabled={!props.managed || waiting} onClick={() => void run("apply")}>
              {b.state === "failed" ? "Carry on" : "Apply"}
            </button>
          )}
          {(b.state === "done" || b.state === "failed") && (
            <button disabled={!props.managed || waiting} onClick={() => void run("undo")}>
              Undo
            </button>
          )}
          {b.state === "planned" && (
            <button className="danger" onClick={() => void discard()}>
              Discard plan
            </button>
          )}
          {!props.managed && (b.state === "planned" || b.state === "done" || b.state === "failed") && (
            <span className="muted small">Make the library managed to apply or undo.</span>
          )}
          {(busy || waiting) && <span className="muted small">Working…</span>}
        </div>
      )}
    </section>
  );
}

// ── reports ──────────────────────────────────────────────────────────────

const REPORTS: { key: string; label: string; help: string }[] = [
  { key: "unmatched", label: "Not matched", help: "No TMDb match yet" },
  { key: "broken", label: "Broken", help: "Missing files, or files that could not be analysed" },
  { key: "duplicates", label: "Duplicates", help: "The same title more than once, or several versions" },
  { key: "low_quality", label: "Low quality", help: "Video below the height you chose" },
  { key: "missing_subtitles", label: "Missing subtitles", help: "No subtitle in the language you chose" },
  { key: "missing_episodes", label: "Missing episodes", help: "Aired episodes the library does not have" },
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
      <h2>Reports</h2>
      <form onSubmit={run} className="inline-form">
        <label>
          <span className="muted small">Subtitle language</span>{" "}
          <input value={lang} onChange={(e) => setLang(e.target.value.toLowerCase())} maxLength={3} size={4} placeholder="sk" pattern="[a-z]{2,3}" />
        </label>
        <label>
          <span className="muted small">Lowest height</span>{" "}
          <select value={minHeight} onChange={(e) => setMinHeight(Number(e.target.value))}>
            <option value={480}>480p</option>
            <option value={720}>720p</option>
            <option value={1080}>1080p</option>
            <option value={2160}>2160p</option>
          </select>
        </label>
        {kind === "show" && (
          <label className="check">
            <input type="checkbox" checked={episodes} onChange={(e) => setEpisodes(e.target.checked)} /> Missing episodes (asks TMDb)
          </label>
        )}
        <button className="primary" disabled={busy}>
          {busy ? "Checking…" : "Check"}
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
                <strong>{r.label}</strong> <span className={list.length ? "badge warn-badge" : "badge ok-badge"}>{list.length}</span>{" "}
                <span className="muted small">{r.help}</span>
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
