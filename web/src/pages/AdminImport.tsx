import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Job } from "../api";
import { Alert, Field, ask } from "../components";
import { useLiveEvent } from "../events";
import { count, relative } from "../format";
import { N_, t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Source = "jellyfin" | "emby" | "plex";
type Rewrite = { from: string; to: string };
type Found = {
  played: number;
  inProgress: number;
  favorites: number;
  ratings: number;
  playlists: number;
  playlistEntries: number;
  matched: number;
  unmatched: number;
};
type Applied = {
  played: number;
  playCounts: number;
  positions: number;
  favorites: number;
  ratings: number;
  unchanged: number;
  notVisible: number;
  playlistsCreated: number;
  playlistsUpdated: number;
  entriesAdded: number;
  entriesSkipped: number;
  playlistsSkipped: number;
};
type Person = { sourceId: string; name: string; disabled?: boolean; suggestedUserId?: string; userId?: string; found: Found; applied?: Applied };
type Unmatched = { kind: string; title: string; show?: string; year?: number; season?: number; episode?: number; reason: string };
type Report = {
  source: Source;
  label: string;
  types: Record<string, { total: number; matched: number }>;
  rules: Record<string, number>;
  users: Person[];
  unmatched: Unmatched[];
  unmatchedTotal: number;
};
type Run = {
  id: string;
  source: Source;
  label: string;
  state: "previewing" | "previewed" | "applying" | "applied" | "failed";
  error?: string;
  settings: { address?: string; path?: string; rewrites?: Rewrite[]; users?: Record<string, string> };
  report: Report | null;
  jobId?: string;
  progress: number;
  createdBy?: { id: string; username: string };
  createdAt: string;
  updatedAt: string;
  finishedAt?: string;
};
type Account = { id: string; username: string; displayName: string; disabled: boolean };

const SOURCE: Record<Source, string> = { jellyfin: "Jellyfin", emby: "Emby", plex: "Plex" };
const STATE: Record<Run["state"], string> = {
  previewing: N_("Reading the other server…"),
  previewed: N_("Ready to import"),
  applying: N_("Importing…"),
  applied: N_("Imported"),
  failed: N_("Failed"),
};
const KIND: Record<string, string> = { movie: N_("Movies"), show: N_("Shows"), episode: N_("Episodes"), track: N_("Songs") };
const RULE: Record<string, string> = { id: N_("by id"), path: N_("by file"), title: N_("by title and year") };
const REASON: Record<string, string> = {
  no_match: N_("not in the library"),
  ambiguous: N_("more than one title fits"),
  unsupported: N_("a kind Muncher does not import"),
  no_show: N_("its show is not in the library"),
};
const busy = (r: Run) => r.state === "previewing" || r.state === "applying";

/** Imports from Plex, Jellyfin and Emby: the owner previews what another
 *  server holds, then imports each person's watching into a Muncher account.
 *  The API key is kept only in this page's memory, never stored. */
export function ImportPanel() {
  const [runs, setRuns] = useState<Run[] | null>(null);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [open, setOpen] = useState("");
  const [error, setError] = useState("");
  // API keys typed on this page, by run, so applying need not ask again.
  const keys = useRef(new Map<string, string>());

  const load = useCallback(() => {
    api
      .get<{ runs: Run[] }>("/api/v1/admin/import/runs")
      .then((r) => setRuns(r.runs))
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useEffect(() => {
    api
      .get<{ users: Account[] }>("/api/v1/admin/users")
      .then((r) => setAccounts(r.users))
      .catch((e) => setError(message(e)));
  }, []);
  useLiveEvent("resync", load);
  useLiveEvent<Job>("job.updated", (j) => {
    if (j.kind.startsWith("import.")) load();
  });

  async function remove(r: Run) {
    if (!(await ask(t("Delete this import from the list? What it imported stays.")))) return;
    try {
      await api.del(`/api/v1/admin/import/runs/${encodeURIComponent(r.id)}`);
      keys.current.delete(r.id);
      if (open === r.id) setOpen("");
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <>
      <NewImport
        onStarted={(run, key) => {
          if (key) keys.current.set(run.id, key);
          setOpen(run.id);
          load();
        }}
      />
      <section className="panel">
        <h2>
          {t("Imports")} <span className="live" title={t("Updates live")} />
        </h2>
        <Alert>{error}</Alert>
        {runs === null ? (
          <p className="muted">{t("Loading…")}</p>
        ) : runs.length === 0 ? (
          <p className="muted">{t("Nothing imported yet.")}</p>
        ) : (
          <ul className="list">
            {runs.map((r) => (
              <li key={r.id} className="stack">
                <div className="inline-form">
                  <div className="grow">
                    <strong>
                      {SOURCE[r.source]} · {r.label}
                    </strong>{" "}
                    <span className={r.state === "failed" ? "badge warn-badge" : r.state === "applied" ? "badge ok-badge" : "badge muted-badge"}>
                      {t(STATE[r.state])}
                    </span>
                    {busy(r) && (
                      <div className="progress" aria-label={`${Math.round(r.progress * 100)}%`}>
                        <div style={{ width: `${Math.max(4, r.progress * 100)}%` }} />
                      </div>
                    )}
                    <div className="muted small">
                      {[
                        r.finishedAt ? t("finished {when}", { when: relative(r.finishedAt) }) : t("started {when}", { when: relative(r.createdAt) }),
                        r.createdBy ? t("by {name}", { name: r.createdBy.username }) : "",
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </div>
                    {r.error && <div className="error small">{r.error}</div>}
                  </div>
                  {r.report && (
                    <button className="small" onClick={() => setOpen(open === r.id ? "" : r.id)} aria-expanded={open === r.id}>
                      {open === r.id ? t("Hide") : r.state === "previewed" ? t("Review and import") : t("Show the report")}
                    </button>
                  )}
                  {!busy(r) && (
                    <button className="small" onClick={() => void remove(r)}>
                      {t("Delete")}
                    </button>
                  )}
                </div>
                {open === r.id && r.report && (
                  <RunReport run={r} report={r.report} accounts={accounts} apiKey={keys.current.get(r.id) ?? ""} onApplied={load} />
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  );
}

/** The form that starts a preview. */
function NewImport({ onStarted }: { onStarted: (run: Run, key: string) => void }) {
  const [source, setSource] = useState<Source>("jellyfin");
  const [address, setAddress] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [path, setPath] = useState("");
  const [rewrites, setRewrites] = useState<Rewrite[]>([]);
  const [error, setError] = useState("");
  const [sending, setSending] = useState(false);
  const plex = source === "plex";

  async function submit(e: FormEvent) {
    e.preventDefault();
    setSending(true);
    setError("");
    try {
      const run = await api.post<Run>("/api/v1/admin/import/runs", {
        source,
        address: plex ? "" : address.trim(),
        apiKey: plex ? "" : apiKey.trim(),
        path: plex ? path.trim() : "",
        rewrites: rewrites.filter((r) => r.from.trim() !== ""),
      });
      onStarted(run, plex ? "" : apiKey.trim());
      setApiKey("");
    } catch (err) {
      setError(message(err));
    } finally {
      setSending(false);
    }
  }

  const setRewrite = (i: number, r: Rewrite) => setRewrites(rewrites.map((x, n) => (n === i ? r : x)));
  return (
    <section className="panel">
      <h2>{t("Import from another media server")}</h2>
      <p className="muted small">
        {t(
          "Brings watched titles, play counts, resume positions, favourites, thumbs and playlists into existing accounts. First Muncher reads the other server and shows what it found; nothing changes until you import. Muncher's own progress is never lowered, and files are not touched.",
        )}
      </p>
      <form className="stack" onSubmit={submit}>
        <div className="grid2">
          <Field label={t("Import from")}>
            <select value={source} onChange={(e) => setSource(e.target.value as Source)}>
              <option value="jellyfin">Jellyfin</option>
              <option value="emby">Emby</option>
              <option value="plex">Plex</option>
            </select>
          </Field>
          {plex ? (
            <Field
              label={t("Copy of the Plex database")}
              hint={t(
                "The full path on this server of a copy of com.plexapp.plugins.library.db, made while Plex was stopped. Muncher only reads it.",
              )}
            >
              <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="/srv/import/com.plexapp.plugins.library.db" required />
            </Field>
          ) : (
            <Field label={t("Server address")} hint={t("For example http://192.168.1.10:8096")}>
              <input type="url" value={address} onChange={(e) => setAddress(e.target.value)} placeholder="http://" required />
            </Field>
          )}
          {!plex && (
            <Field
              label={t("API key")}
              hint={t("Make one in the other server's dashboard under API keys. Muncher keeps it only until the import has read the server.")}
            >
              <input type="password" autoComplete="off" value={apiKey} onChange={(e) => setApiKey(e.target.value)} required />
            </Field>
          )}
        </div>
        <details className="report">
          <summary>
            <strong>{t("Different folders")}</strong>{" "}
            <span className="muted small">{t("When the other server sees the media under other paths, say how they map to this server's.")}</span>
          </summary>
          <div className="stack">
            {rewrites.map((r, i) => (
              <div key={i} className="inline-form">
                <input value={r.from} onChange={(e) => setRewrite(i, { ...r, from: e.target.value })} placeholder="/data/movies" aria-label={t("Path there")} />
                <span aria-hidden>→</span>
                <input value={r.to} onChange={(e) => setRewrite(i, { ...r, to: e.target.value })} placeholder="/mnt/media/movies" aria-label={t("Path here")} />
                <button type="button" className="small" onClick={() => setRewrites(rewrites.filter((_, n) => n !== i))}>
                  {t("Remove")}
                </button>
              </div>
            ))}
            {rewrites.length < 20 && (
              <div>
                <button type="button" className="small" onClick={() => setRewrites([...rewrites, { from: "", to: "" }])}>
                  {t("Add a folder")}
                </button>
              </div>
            )}
          </div>
        </details>
        <Alert>{error}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={sending}>
            {sending ? t("Starting…") : t("Preview")}
          </button>
        </div>
      </form>
    </section>
  );
}

/** What a run found, and choosing accounts to import into. */
function RunReport(props: { run: Run; report: Report; accounts: Account[]; apiKey: string; onApplied: () => void }) {
  const { run, report } = props;
  const [chosen, setChosen] = useState<Record<string, string>>(() => {
    const out: Record<string, string> = {};
    for (const p of report.users) {
      const id = run.settings.users?.[p.sourceId] ?? p.userId ?? (p.disabled ? "" : p.suggestedUserId);
      if (id) out[p.sourceId] = id;
    }
    return out;
  });
  const [apiKey, setApiKey] = useState(props.apiKey);
  const [error, setError] = useState("");
  const [sending, setSending] = useState(false);
  const plex = run.source === "plex";
  const picked = Object.values(chosen).filter(Boolean).length;
  const name = (id: string) => {
    const a = props.accounts.find((x) => x.id === id);
    return a ? a.displayName || a.username : "?";
  };

  async function apply(e: FormEvent) {
    e.preventDefault();
    const users = Object.fromEntries(Object.entries(chosen).filter(([, v]) => v));
    if (
      !(await ask(
        t("Import into {accounts}? Watched titles, positions, favourites, thumbs and playlists are added; nothing already in Muncher is lowered or removed.", {
          accounts: count(Object.keys(users).length, "account"),
        }),
      ))
    )
      return;
    setSending(true);
    setError("");
    try {
      await api.post(`/api/v1/admin/import/runs/${encodeURIComponent(run.id)}/apply`, { apiKey: plex ? "" : apiKey.trim(), users });
      props.onApplied();
    } catch (err) {
      setError(message(err));
    } finally {
      setSending(false);
    }
  }

  const kinds = Object.keys(KIND).filter((k) => report.types[k]);
  const rules = Object.entries(report.rules ?? {}).filter(([, n]) => n > 0);
  return (
    <div className="stack">
      {kinds.length > 0 && (
        <div className="table-wrap">
          <table className="ops">
            <thead>
              <tr>
                <th>{t("Kind")}</th>
                <th>{t("On the other server")}</th>
                <th>{t("Found here")}</th>
              </tr>
            </thead>
            <tbody>
              {kinds.map((k) => (
                <tr key={k}>
                  <td>{t(KIND[k])}</td>
                  <td>{report.types[k].total.toLocaleString()}</td>
                  <td>{report.types[k].matched.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {rules.length > 0 && (
        <p className="muted small">
          {t("Matched {how}", { how: rules.map(([r, n]) => `${RULE[r] ? t(RULE[r]) : r}: ${n.toLocaleString()}`).join(", ") })}
        </p>
      )}
      <form className="stack" onSubmit={apply}>
        <h3 className="subhead">{t("People")}</h3>
        {report.users.length === 0 && <p className="muted">{t("The other server has no people with anything to import.")}</p>}
        <div className="table-wrap">
          <table className="ops">
            <thead>
              <tr>
                <th>{t("There")}</th>
                <th>{t("Found")}</th>
                <th>{t("Import into")}</th>
              </tr>
            </thead>
            <tbody>
              {report.users.map((p) => (
                <tr key={p.sourceId}>
                  <td>
                    {p.name} {p.disabled && <span className="badge muted-badge">{t("disabled there")}</span>}
                  </td>
                  <td className="small">
                    {[
                      count(p.found.played, "watched title"),
                      count(p.found.inProgress, "title in progress", "titles in progress"),
                      count(p.found.favorites, "favourite"),
                      count(p.found.ratings, "thumb"),
                      count(p.found.playlists, "playlist"),
                      t("{matched} of {total} titles found here", { matched: p.found.matched, total: p.found.matched + p.found.unmatched }),
                    ].join(" · ")}
                    {p.applied && (
                      <div className="muted">
                        {t("Imported into {account}: {played} watched, {positions} positions, {favorites} favourites, {ratings} thumbs, {playlists} playlists, {hidden} not visible to the account", {
                          account: p.userId ? name(p.userId) : "?",
                          played: p.applied.played,
                          positions: p.applied.positions,
                          favorites: p.applied.favorites,
                          ratings: p.applied.ratings,
                          playlists: p.applied.playlistsCreated + p.applied.playlistsUpdated,
                          hidden: p.applied.notVisible,
                        })}
                      </div>
                    )}
                  </td>
                  <td>
                    <select
                      value={chosen[p.sourceId] ?? ""}
                      onChange={(e) => setChosen({ ...chosen, [p.sourceId]: e.target.value })}
                      aria-label={t("Import {name} into", { name: p.name })}
                    >
                      <option value="">{t("Skip")}</option>
                      {props.accounts.map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.displayName || a.username}
                          {a.id === p.suggestedUserId ? ` (${t("same name")})` : ""}
                        </option>
                      ))}
                    </select>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {!plex && (
          <Field label={t("API key")} hint={t("Needed again: Muncher does not keep it.")}>
            <input type="password" autoComplete="off" value={apiKey} onChange={(e) => setApiKey(e.target.value)} required />
          </Field>
        )}
        <Alert>{error}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={sending || picked === 0 || busy(run)}>
            {sending ? t("Starting…") : t("Import")}
          </button>
          {picked === 0 && <span className="muted small">{t("Choose an account for at least one person.")}</span>}
        </div>
      </form>
      {report.unmatchedTotal > 0 && (
        <details className="report">
          <summary>
            <strong>{t("Not found here")}</strong> <span className="badge warn-badge">{report.unmatchedTotal.toLocaleString()}</span>{" "}
            <span className="muted small">
              {report.unmatchedTotal > report.unmatched.length ? t("The first {n} are listed.", { n: report.unmatched.length }) : ""}
            </span>
          </summary>
          <ul className="plain-list small">
            {report.unmatched.map((u, i) => (
              <li key={i}>
                {u.show ? `${u.show} · ` : ""}
                {u.season !== undefined && u.episode !== undefined ? `S${u.season}E${u.episode} · ` : ""}
                {u.title}
                {u.year ? ` (${u.year})` : ""} <span className="muted">: {REASON[u.reason] ? t(REASON[u.reason]) : u.reason}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}
