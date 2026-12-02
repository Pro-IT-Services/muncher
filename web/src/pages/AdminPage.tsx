import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import {
  ArrowUpIcon,
  ChartBarIcon,
  ClockCounterClockwiseIcon,
  DevicesIcon,
  FolderIcon,
  FolderOpenIcon,
  PlayCircleIcon,
  TagIcon,
  TrayArrowDownIcon,
  UsersIcon,
  WrenchIcon,
  type Icon,
} from "@phosphor-icons/react";
import { api, type Activity, type Library, type MetadataSettings, type User } from "../api";
import { Alert, Backdrop, Field } from "../components";
import { useLiveEvent } from "../events";
import { count, relative, when } from "../format";
import { Backups, Jobs, Tasks } from "./Admin";
import { History, PlaybackSettings, Streams } from "./AdminPlayback";
import { PeoplePanel, StatsPanel } from "./AdminUsers";
import { SubtitlesPanel } from "./Subtitles";
import { RequestsPanel } from "./AdminRequests";
import { CastPanel, JellyfinPanel } from "./AdminJellyfin";
import { DownloadSettingsPanel } from "./Downloads";
import { Link, navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** The Server area's sections, in menu order. Each has its own address,
 *  /admin/<id>; /admin is the overview. */
const SECTIONS: { id: string; label: string; icon: Icon; about: string }[] = [
  { id: "overview", label: "Overview", icon: ChartBarIcon, about: "What is playing now, and how the server has been used." },
  { id: "people", label: "People", icon: UsersIcon, about: "Who can sign in, what they can see, and their devices." },
  { id: "libraries", label: "Libraries", icon: FolderOpenIcon, about: "The folders Muncher reads and how they are scanned." },
  { id: "metadata", label: "Metadata", icon: TagIcon, about: "Where titles, artwork, people and ratings come from." },
  { id: "playback", label: "Playback", icon: PlayCircleIcon, about: "Converting video for devices, downloads and subtitles." },
  { id: "requests", label: "Requests", icon: TrayArrowDownIcon, about: "What people may ask for, and where approved requests go." },
  { id: "apps", label: "Apps and casting", icon: DevicesIcon, about: "Jellyfin apps on phones and TVs, and Chromecast." },
  { id: "maintenance", label: "Maintenance", icon: WrenchIcon, about: "Background tasks, backups and when things run." },
  { id: "activity", label: "Activity", icon: ClockCounterClockwiseIcon, about: "What has happened on the server, newest first." },
];

export const serverSection = (id: string) => (id === "overview" ? "/admin" : `/admin/${id}`);

export function AdminPage({ me, libraries, section }: { me: User; libraries: Library[]; section: string }) {
  const isOwner = me.role === "owner";
  const current = SECTIONS.find((s) => s.id === section) ?? SECTIONS[0];
  // On a phone the menu is a row of tabs: keep the open one in view.
  const menu = useRef<HTMLElement>(null);
  useEffect(() => {
    menu.current?.querySelector(".active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [current.id]);
  let body: ReactNode;
  switch (current.id) {
    case "people":
      body = <PeoplePanel libraries={libraries} me={me} />;
      break;
    case "libraries":
      body = <Libraries libraries={libraries} />;
      break;
    case "metadata":
      body = <MetadataPanel />;
      break;
    case "playback":
      body = (
        <>
          <PlaybackSettings />
          <DownloadSettingsPanel />
          <SubtitlesPanel />
        </>
      );
      break;
    case "requests":
      body = <RequestsPanel />;
      break;
    case "apps":
      body = (
        <>
          <JellyfinPanel />
          <CastPanel />
        </>
      );
      break;
    case "maintenance":
      body = (
        <div className="columns">
          <Jobs />
          <div className="stack">
            <Backups isOwner={isOwner} />
            <Tasks />
          </div>
        </div>
      );
      break;
    case "activity":
      body = <ActivityLog />;
      break;
    default:
      body = (
        <div className="columns">
          <StatsPanel />
          <div className="stack">
            <Streams />
            <History />
          </div>
        </div>
      );
  }
  return (
    <div className="server">
      <nav className="server-menu" aria-label="Server" ref={menu}>
        <span className="server-menu-title">Server</span>
        {SECTIONS.map((s) => (
          <Link
            key={s.id}
            to={serverSection(s.id)}
            className={s.id === current.id ? "active" : ""}
            aria-current={s.id === current.id ? "page" : undefined}
          >
            <s.icon aria-hidden />
            {s.label}
          </Link>
        ))}
      </nav>
      <div className="server-body">
        <header className="server-head">
          <h1>{current.label}</h1>
          <p className="muted">{current.about}</p>
        </header>
        <div className="stack">{body}</div>
      </div>
    </div>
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
    if (!confirm(`Forget ${count(l.counts.missingFiles, "missing file")} in ${l.name}? Titles left without any file, and their watch history, are removed from the catalogue. Files on disk are not touched.`)) return;
    try {
      const r = await api.post<{ removedItems: number }>(`/api/v1/admin/libraries/${l.id}/remove-missing`);
      setNote(`Removed ${count(r.removedItems, "title")} from ${l.name}.`);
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
              <span className="badge muted-badge">{KIND_LABELS[l.kind]}</span>
              <div className="muted small">
                {contents(l)}
                {l.lastScanAt ? ` · scanned ${relative(l.lastScanAt)}` : " · not scanned yet"}
              </div>
              {l.counts.missingFiles > 0 && (
                <div className="small error">
                  {count(l.counts.missingFiles, "file")} missing{" "}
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

const KIND_LABELS: Record<Library["kind"], string> = {
  movie: "Movies",
  show: "TV shows",
  anime: "Anime",
  documentary: "Documentaries",
  music: "Music",
  book: "Books",
  photo: "Photos",
};

/** What a library holds, in a few words, and its number of files. */
function contents(l: Library): string {
  const c = l.counts;
  const files = count(c.files, "file");
  switch (l.kind) {
    case "show":
      return `${count(c.shows, "show")}, ${count(c.episodes, "episode")}, ${files}`;
    case "anime":
    case "documentary":
      return `${count(c.movies, "movie")}, ${count(c.shows, "show")}, ${count(c.episodes, "episode")}, ${files}`;
    case "music":
      return `${count(c.albums, "album")}, ${count(c.tracks, "song")}, ${files}`;
    case "photo":
      return `${count(c.photos, "photo")}, ${count(c.homeVideos, "video")}, ${files}`;
    case "book":
      return files;
  }
  return `${count(c.movies, "movie")}, ${files}`;
}

/** The kinds of TV library: they differ in what they hold and where details come from. */
const SHOW_KINDS: { kind: Library["kind"]; label: string; hint: string }[] = [
  { kind: "show", label: "Shows", hint: "Series only, with details from TMDb." },
  {
    kind: "anime",
    label: "Anime",
    hint: "Series and films together, with details from AniList. Fansub names like \"[Group] Title - 01.mkv\" work.",
  },
  { kind: "documentary", label: "Documentaries", hint: "Documentary films and series together, with details from TMDb." },
];

function LibraryDialog(props: { library: Library | null; onClose: () => void; onDelete?: () => void }) {
  const l = props.library;
  const [name, setName] = useState(l?.name ?? "");
  const [kind, setKind] = useState<Library["kind"]>(l?.kind ?? "movie");
  const [animeTitles, setAnimeTitles] = useState<"english" | "romaji">(l?.animeTitles ?? "english");
  const tvKind = kind === "show" || kind === "anime" || kind === "documentary";
  const [paths, setPaths] = useState<string[]>(l?.paths ?? []);
  const [picking, setPicking] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const extra = kind === "anime" ? { animeTitles } : {};
      if (l) await api.patch(`/api/v1/admin/libraries/${l.id}`, { name, paths, ...extra });
      else await api.post("/api/v1/admin/libraries", { name, kind, paths, ...extra });
      props.onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Backdrop onClose={props.onClose}>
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
            <button type="button" className={tvKind ? "choice-item selected" : "choice-item"} onClick={() => !tvKind && setKind("show")}>
              <strong>TV shows</strong>
              <span>A folder per show: "Lost/Season 01/Lost - S01E01.mkv"; anime and documentaries too</span>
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
        {!l && tvKind && (
          <div className="field">
            <span className="field-label" id="show-kind">
              What kind of shows?
            </span>
            <div className="segmented" role="radiogroup" aria-labelledby="show-kind">
              {SHOW_KINDS.map((k) => (
                <button
                  key={k.kind}
                  type="button"
                  role="radio"
                  aria-checked={kind === k.kind}
                  className={kind === k.kind ? "selected" : ""}
                  onClick={() => setKind(k.kind)}
                >
                  {k.label}
                </button>
              ))}
            </div>
            <span className="field-hint">{SHOW_KINDS.find((k) => k.kind === kind)?.hint}</span>
          </div>
        )}
        {kind === "anime" && (
          <div className="field">
            <span className="field-label" id="anime-titles">
              Titles
            </span>
            <div className="segmented" role="radiogroup" aria-labelledby="anime-titles">
              {(["english", "romaji"] as const).map((v) => (
                <button
                  key={v}
                  type="button"
                  role="radio"
                  aria-checked={animeTitles === v}
                  className={animeTitles === v ? "selected" : ""}
                  onClick={() => setAnimeTitles(v)}
                >
                  {v === "english" ? "English" : "Romaji"}
                </button>
              ))}
            </div>
            <span className="field-hint">
              {animeTitles === "english"
                ? "\"Frieren: Beyond Journey's End\"; romaji where there is no English title."
                : "Japanese in Latin letters: \"Sousou no Frieren\"."}
            </span>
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
    </Backdrop>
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
              <ArrowUpIcon aria-hidden /> Up one folder
            </button>
          </li>
        )}
        {list?.dirs.map((d) => (
          <li key={d.path}>
            <button type="button" className="link" onClick={() => setAt(d.path)}>
              <FolderIcon aria-hidden /> {d.name}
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
    builtIn = false,
  ) =>
    fromEnv ? (
      <p className="muted small">
        The {what} key is set on the server with {env}.
      </p>
    ) : (
      <Field label={builtIn ? `Your own ${what} key` : has ? `Replace the ${what} key` : `${what} API key`} hint={hint}>
        <input
          type="password"
          value={keys[field]}
          onChange={(e) => setKeys({ ...keys, [field]: e.target.value })}
          autoComplete="off"
          spellCheck={false}
          placeholder={
            builtIn ? "Using Muncher's key. Paste yours to use it instead." : has ? "••••••••  (leave empty to keep the current key)" : ""
          }
        />
      </Field>
    );
  const builtInAvailable = settings.builtInTmdb || settings.builtInFanart;
  const ownTMDb = settings.hasKey && !settings.keyFromEnv && !settings.tmdbIsBuiltIn;
  const ownFanart = settings.hasFanartKey && !settings.fanartKeyFromEnv && !settings.fanartIsBuiltIn;
  // What removing an own key leads to: Muncher's key again, or none.
  const afterRemove = (builtIn: boolean, otherwise: string) =>
    builtIn && settings.useBuiltIn ? "Muncher's built-in key is used again." : otherwise;
  return (
    <section className="panel metadata-panel">
      <div className="panel-head">
        <h2>Metadata</h2>
        <span className="badges">
          {settings.hasKey ? (
            <span className="badge ok-badge">{settings.tmdbIsBuiltIn ? "TMDb: Muncher's key" : "TMDb connected"}</span>
          ) : (
            <span className="badge warn-badge">No TMDb key</span>
          )}
          {settings.hasOmdbKey && <span className="badge ok-badge">OMDb</span>}
          {settings.hasFanartKey && <span className="badge ok-badge">{settings.fanartIsBuiltIn ? "fanart.tv: Muncher's key" : "fanart.tv"}</span>}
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
      {builtInAvailable && (
        <div className="setting-row">
          <div>
            <strong>Use Muncher&apos;s keys</strong>
            <div className="muted small">
              For TMDb and fanart.tv when you have not added a key of your own. Turn off to use only your own keys.
            </div>
          </div>
          <label className="switch" title={settings.useBuiltIn ? "Turn off" : "Turn on"}>
            <input
              type="checkbox"
              checked={settings.useBuiltIn}
              disabled={busy}
              onChange={(e) =>
                void save(
                  { useBuiltIn: e.target.checked },
                  e.target.checked ? "Muncher's keys are used where you have none." : "Only your own keys are used now.",
                )
              }
            />
            <span aria-hidden />
            <span className="sr-only">Use Muncher&apos;s keys</span>
          </label>
        </div>
      )}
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
          settings.tmdbIsBuiltIn,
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
            settings.fanartIsBuiltIn,
          )}
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Checking…" : "Save"}
          </button>
          {ownTMDb && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                removeKey(
                  "tmdbKey",
                  "TMDb",
                  afterRemove(
                    settings.builtInTmdb,
                    "Titles keep their current metadata; new titles only get what their files and NFO files say.",
                  ),
                )
              }
            >
              Remove my TMDb key
            </button>
          )}
          {settings.hasOmdbKey && !settings.omdbKeyFromEnv && (
            <button type="button" className="danger" disabled={busy} onClick={() => removeKey("omdbKey", "OMDb", "Scores already fetched stay until the next refresh.")}>
              Remove OMDb key
            </button>
          )}
          {ownFanart && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                removeKey("fanartKey", "fanart.tv", afterRemove(settings.builtInFanart, "Its artwork disappears with each title's next refresh."))
              }
            >
              Remove my fanart.tv key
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
