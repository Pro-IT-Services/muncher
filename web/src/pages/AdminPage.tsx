import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, type Activity, type Library, type MetadataSettings, type User } from "../api";
import { Alert, Field } from "../components";
import { useLiveEvent } from "../events";
import { relative, when } from "../format";
import { AdminPanels } from "./Admin";
import { PlaybackPanels } from "./AdminPlayback";
import { PeoplePanel, StatsPanel } from "./AdminUsers";
import { SubtitlesPanel } from "./Subtitles";
import { RequestsPanel } from "./AdminRequests";
import { CastPanel, JellyfinPanel } from "./AdminJellyfin";
import { DownloadSettingsPanel } from "./Downloads";
import { navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function AdminPage({ me, libraries }: { me: User; libraries: Library[] }) {
  const isOwner = me.role === "owner";
  return (
    <>
      <h1>Server</h1>
      <div className="columns">
        <PeoplePanel libraries={libraries} me={me} />
        <StatsPanel />
      </div>
      <Libraries libraries={libraries} />
      <MetadataPanel />
      <RequestsPanel />
      <JellyfinPanel />
      <CastPanel />
      <DownloadSettingsPanel />
      <SubtitlesPanel />
      <PlaybackPanels />
      <AdminPanels isOwner={isOwner} />
      <h2 className="section-title">Activity</h2>
      <ActivityLog />
    </>
  );
}

// ── libraries ────────────────────────────────────────────────────────────

function Libraries({ libraries }: { libraries: Library[] }) {
  const [editing, setEditing] = useState<Library | "new" | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");

  async function scan(l: Library) {
    setError("");
    try {
      await api.post(`/api/v1/admin/libraries/${l.id}/scan`);
      setNote(`Scanning ${l.name}…`);
    } catch (e) {
      setError(message(e));
    }
  }

  async function refreshMetadata(l: Library) {
    setError("");
    try {
      await api.post(`/api/v1/admin/libraries/${l.id}/refresh-metadata?all=true`);
      setNote(`Fetching metadata for ${l.name}…`);
    } catch (e) {
      setError(message(e));
    }
  }

  async function removeMissing(l: Library) {
    if (!confirm(`Forget ${l.counts.missingFiles} missing file(s) in ${l.name}? Titles left without any file, and their watch history, are removed from the catalogue. Files on disk are not touched.`)) return;
    try {
      const r = await api.post<{ removedItems: number }>(`/api/v1/admin/libraries/${l.id}/remove-missing`);
      setNote(`Removed ${r.removedItems} title(s) from ${l.name}.`);
    } catch (e) {
      setError(message(e));
    }
  }

  async function remove(l: Library) {
    if (!confirm(`Remove the library "${l.name}"? Its catalogue and watch history are deleted. Files on disk are not touched.`)) return;
    try {
      await api.del(`/api/v1/admin/libraries/${l.id}`);
      setEditing(null);
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Libraries</h2>
        <button className="small primary" onClick={() => setEditing("new")}>
          Add library
        </button>
      </div>
      <Alert>{error}</Alert>
      <Alert kind="info">{note}</Alert>
      {libraries.length === 0 && <p className="muted">No libraries yet.</p>}
      <ul className="list">
        {libraries.map((l) => (
          <li key={l.id}>
            <div className="grow">
              <strong>{l.name}</strong>
              <span className="badge muted-badge">{l.kind === "show" ? "TV shows" : "Movies"}</span>
              <div className="muted small">
                {l.kind === "show"
                  ? `${l.counts.shows} shows · ${l.counts.episodes} episodes`
                  : `${l.counts.movies} movies`}{" "}
                · {l.counts.files} files
                {l.lastScanAt ? ` · scanned ${relative(l.lastScanAt)}` : " · not scanned yet"}
              </div>
              {l.counts.missingFiles > 0 && (
                <div className="small error">
                  {l.counts.missingFiles} file(s) missing{" "}
                  <button className="link" onClick={() => void removeMissing(l)}>
                    forget them
                  </button>
                </div>
              )}
              <div className="muted small path">{(l.paths ?? []).join(" · ")}</div>
            </div>
            <button className="small" onClick={() => void scan(l)}>
              Scan
            </button>
            <button className="small" onClick={() => void refreshMetadata(l)} title="Fetch metadata and artwork again for every title">
              Refresh metadata
            </button>
            <button className="small" onClick={() => navigate(`/admin/library/${l.id}`)} title="Rename and organise files, export NFO files and artwork, reports">
              Manage files
            </button>
            <button className="small" onClick={() => setEditing(l)}>
              Edit
            </button>
          </li>
        ))}
      </ul>
      {editing && (
        <LibraryDialog
          library={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onDelete={editing !== "new" ? () => void remove(editing) : undefined}
        />
      )}
    </section>
  );
}

function LibraryDialog(props: { library: Library | null; onClose: () => void; onDelete?: () => void }) {
  const l = props.library;
  const [name, setName] = useState(l?.name ?? "");
  const [kind, setKind] = useState<Library["kind"]>(l?.kind ?? "movie");
  const [paths, setPaths] = useState<string[]>(l?.paths ?? []);
  const [picking, setPicking] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      if (l) await api.patch(`/api/v1/admin/libraries/${l.id}`, { name, paths });
      else await api.post("/api/v1/admin/libraries", { name, kind, paths });
      props.onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="modal-backdrop" onClick={props.onClose}>
      <form className="card modal" onSubmit={submit} onClick={(e) => e.stopPropagation()} aria-label="Library">
        <h2>{l ? `Edit ${l.name}` : "Add a library"}</h2>
        <Field label="Name">
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Movies" autoFocus required />
        </Field>
        {!l && (
          <div className="choice">
            <button type="button" className={kind === "movie" ? "choice-item selected" : "choice-item"} onClick={() => setKind("movie")}>
              <strong>Movies</strong>
              <span>One movie per file or folder: "Alien (1979)/Alien (1979).mkv"</span>
            </button>
            <button type="button" className={kind === "show" ? "choice-item selected" : "choice-item"} onClick={() => setKind("show")}>
              <strong>TV shows</strong>
              <span>A folder per show: "Lost/Season 01/Lost - S01E01.mkv"</span>
            </button>
            <button type="button" className={kind === "music" ? "choice-item selected" : "choice-item"} onClick={() => setKind("music")}>
              <strong>Music</strong>
              <span>Filed by the songs' tags; folders like "Artist/Album/01 Song.flac" fill gaps</span>
            </button>
            <button type="button" className={kind === "book" ? "choice-item selected" : "choice-item"} onClick={() => setKind("book")}>
              <strong>Books</strong>
              <span>EPUB, PDF and comics (CBZ), and audiobooks: "Author/Book/01.mp3" or one .m4b per book</span>
            </button>
            <button type="button" className={kind === "photo" ? "choice-item selected" : "choice-item"} onClick={() => setKind("photo")}>
              <strong>Photos and home videos</strong>
              <span>Each folder is an album; JPEG, PNG, WebP, GIF, HEIC and camera RAW, and your own videos</span>
            </button>
          </div>
        )}
        <div className="field">
          <span className="field-label">Folders</span>
          {paths.length === 0 && <span className="muted small">No folders yet.</span>}
          <ul className="list compact">
            {paths.map((p) => (
              <li key={p}>
                <span className="path">{p}</span>
                <button type="button" className="small" onClick={() => setPaths(paths.filter((x) => x !== p))}>
                  Remove
                </button>
              </li>
            ))}
          </ul>
          {picking ? (
            <FolderPicker
              onPick={(p) => {
                if (!paths.includes(p)) setPaths([...paths, p]);
                setPicking(false);
              }}
              onCancel={() => setPicking(false)}
            />
          ) : (
            <div>
              <button type="button" className="small" onClick={() => setPicking(true)}>
                Add folder…
              </button>
            </div>
          )}
          <span className="field-hint">
            Muncher only reads these folders, unless you make the library managed under Manage files. It never deletes your files.
          </span>
        </div>
        <Alert>{error}</Alert>
        <div className="actions">
          {props.onDelete && (
            <button type="button" className="danger" onClick={props.onDelete}>
              Remove library
            </button>
          )}
          <span className="spacer" />
          <button type="button" onClick={props.onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || paths.length === 0 || !name.trim()}>
            {l ? "Save" : "Add and scan"}
          </button>
        </div>
      </form>
    </div>
  );
}

type FolderList = { path: string; parent: string; dirs: { name: string; path: string }[] };

function FolderPicker(props: { onPick: (path: string) => void; onCancel: () => void }) {
  const [at, setAt] = useState(() => localStorage.getItem("muncher.lastFolder") ?? "/");
  const [list, setList] = useState<FolderList | null>(null);
  const [typed, setTyped] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    setError("");
    api
      .get<FolderList>(`/api/v1/admin/folders?path=${encodeURIComponent(at)}`)
      .then((l) => {
        setList(l);
        setTyped(l.path);
        localStorage.setItem("muncher.lastFolder", l.path);
      })
      .catch((e) => {
        setError(message(e));
        if (at !== "/") setAt("/");
      });
  }, [at]);

  return (
    <div className="picker">
      <div className="picker-head">
        <input
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              setAt(typed);
            }
          }}
          aria-label="Folder path"
        />
        <button type="button" className="small" onClick={() => setAt(typed)}>
          Go
        </button>
      </div>
      <Alert>{error}</Alert>
      <ul className="picker-list">
        {list?.parent && (
          <li>
            <button type="button" className="link" onClick={() => setAt(list.parent)}>
              ↑ ..
            </button>
          </li>
        )}
        {list?.dirs.map((d) => (
          <li key={d.path}>
            <button type="button" className="link" onClick={() => setAt(d.path)}>
              📁 {d.name}
            </button>
          </li>
        ))}
        {list && list.dirs.length === 0 && <li className="muted small">No sub-folders.</li>}
      </ul>
      <div className="actions">
        <span className="muted small path grow">{list?.path}</span>
        <button type="button" className="small" onClick={props.onCancel}>
          Cancel
        </button>
        <button type="button" className="small primary" disabled={!list} onClick={() => list && props.onPick(list.path)}>
          Use this folder
        </button>
      </div>
    </div>
  );
}

// ── activity ─────────────────────────────────────────────────────────────

const ACTIVITY_LIMIT = 25;

function ActivityLog() {
  const [items, setItems] = useState<Activity[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<Activity[]>(`/api/v1/admin/activity?limit=${ACTIVITY_LIMIT}`)
      .then(setItems)
      .catch((e) => setError(String(e.message ?? e)));
  }, []);
  useEffect(load, [load]);
  useLiveEvent("resync", load);
  useLiveEvent<Activity>("activity.added", (a) =>
    setItems((cur) => (cur && !cur.some((x) => x.id === a.id) ? [a, ...cur].slice(0, ACTIVITY_LIMIT) : cur)),
  );

  return (
    <section className="panel">
      <Alert>{error}</Alert>
      {items === null ? (
        <p className="muted">Loading…</p>
      ) : (
        <ul className="list">
          {items.map((a) => (
            <li key={a.id}>
              <div>
                <span className={`dot dot-${a.severity}`} />
                {a.message}
                <div className="muted small">{when(a.at)}</div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

// ── metadata ─────────────────────────────────────────────────────────────

function MetadataPanel() {
  const [settings, setSettings] = useState<MetadataSettings | null>(null);
  const [language, setLanguage] = useState("");
  const [country, setCountry] = useState("");
  const [keys, setKeys] = useState({ tmdbKey: "", omdbKey: "", fanartKey: "" });
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  const apply = (s: MetadataSettings) => {
    setSettings(s);
    setLanguage(s.language);
    setCountry(s.country);
  };
  useEffect(() => {
    api
      .get<MetadataSettings>("/api/v1/admin/settings/metadata")
      .then(apply)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(body: Record<string, unknown>, done: string) {
    setBusy(true);
    setError("");
    setNote("");
    try {
      apply(await api.put<MetadataSettings>("/api/v1/admin/settings/metadata", { language, country, ...body }));
      setKeys({ tmdbKey: "", omdbKey: "", fanartKey: "" });
      setNote(done);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    const body: Record<string, string> = {};
    for (const [k, v] of Object.entries(keys)) if (v.trim()) body[k] = v.trim();
    const any = Object.keys(body).length > 0;
    void save(body, any ? "Accepted. Metadata is being fetched again for every library." : "Saved.");
  }

  function removeKey(field: string, what: string, consequence: string) {
    if (!confirm(`Remove the ${what} key? ${consequence}`)) return;
    void save({ [field]: "" }, `${what} key removed.`);
  }

  if (!settings) return <Alert>{error}</Alert>;
  const keyField = (
    field: keyof typeof keys,
    what: string,
    has: boolean,
    fromEnv: boolean,
    env: string,
    hint: ReactNode,
  ) =>
    fromEnv ? (
      <p className="muted small">
        The {what} key is set on the server with {env}.
      </p>
    ) : (
      <Field label={has ? `Replace the ${what} key` : `${what} API key`} hint={hint}>
        <input
          type="password"
          value={keys[field]}
          onChange={(e) => setKeys({ ...keys, [field]: e.target.value })}
          autoComplete="off"
          spellCheck={false}
          placeholder={has ? "••••••••  (leave empty to keep the current key)" : ""}
        />
      </Field>
    );
  return (
    <section className="panel metadata-panel">
      <div className="panel-head">
        <h2>Metadata</h2>
        <span className="badges">
          {settings.hasKey ? <span className="badge ok-badge">TMDb connected</span> : <span className="badge warn-badge">No TMDb key</span>}
          {settings.hasOmdbKey && <span className="badge ok-badge">OMDb</span>}
          {settings.hasFanartKey && <span className="badge ok-badge">fanart.tv</span>}
        </span>
      </div>
      <p className="muted small">
        Titles, descriptions, cast and artwork come from{" "}
        <a href="https://www.themoviedb.org/" target="_blank" rel="noopener noreferrer">
          TMDb
        </a>
        , NFO files next to your media, and posters or fanart in the media folders. NFO files and local artwork win over TMDb;
        fields you edit by hand win over both. Without a key, only the files are used. Requests need a TMDb key too.
      </p>
      <form onSubmit={submit}>
        <div className="grid2">
          <Field label="Language" hint="For titles and descriptions, e.g. en-US, sk-SK, de-DE">
            <input value={language} onChange={(e) => setLanguage(e.target.value)} required pattern="[a-z]{2}(-[A-Z]{2})?" />
          </Field>
          <Field label="Country" hint="For age ratings and release dates, e.g. US, SK, DE">
            <input value={country} onChange={(e) => setCountry(e.target.value.toUpperCase())} required pattern="[A-Za-z]{2}" maxLength={2} />
          </Field>
        </div>
        {keyField(
          "tmdbKey",
          "TMDb",
          settings.hasKey,
          settings.keyFromEnv,
          "MUNCHER_TMDB_KEY",
          <>
            Free for personal use: create an account at themoviedb.org, then Settings → API. Paste the API key or the read access
            token. It is checked with TMDb, stored encrypted and never shown again.
          </>,
        )}
        <div className="grid2">
          {keyField(
            "omdbKey",
            "OMDb",
            settings.hasOmdbKey,
            settings.omdbKeyFromEnv,
            "MUNCHER_OMDB_KEY",
            <>
              Optional: IMDb, Rotten Tomatoes and Metacritic scores. Get a free key at{" "}
              <a href="https://www.omdbapi.com/apikey.aspx" target="_blank" rel="noopener noreferrer">
                omdbapi.com
              </a>{" "}
              (1000 requests a day; answers are kept for days).
            </>,
          )}
          {keyField(
            "fanartKey",
            "fanart.tv",
            settings.hasFanartKey,
            settings.fanartKeyFromEnv,
            "MUNCHER_FANART_KEY",
            <>
              Optional: logos, banners and landscape art. Get a project key from your{" "}
              <a href="https://fanart.tv/get-an-api-key/" target="_blank" rel="noopener noreferrer">
                fanart.tv account
              </a>
              . Shows need TheTVDB ids, which TMDb usually knows.
            </>,
          )}
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Checking…" : "Save"}
          </button>
          {settings.hasKey && !settings.keyFromEnv && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                removeKey("tmdbKey", "TMDb", "Titles keep their current metadata; new titles only get what their files and NFO files say.")
              }
            >
              Remove TMDb key
            </button>
          )}
          {settings.hasOmdbKey && !settings.omdbKeyFromEnv && (
            <button type="button" className="danger" disabled={busy} onClick={() => removeKey("omdbKey", "OMDb", "Scores already fetched stay until the next refresh.")}>
              Remove OMDb key
            </button>
          )}
          {settings.hasFanartKey && !settings.fanartKeyFromEnv && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => removeKey("fanartKey", "fanart.tv", "Its artwork disappears with each title's next refresh.")}
            >
              Remove fanart.tv key
            </button>
          )}
        </div>
      </form>
      <p className="muted small attribution">
        This product uses the TMDb API but is not endorsed or certified by TMDb. Ratings from OMDb, artwork from fanart.tv.
      </p>
    </section>
  );
}
