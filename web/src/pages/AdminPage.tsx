import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import {
  ArrowSquareInIcon,
  ArrowUpIcon,
  BellIcon,
  ChartBarIcon,
  ClockCounterClockwiseIcon,
  CopyIcon,
  DevicesIcon,
  FolderIcon,
  FolderOpenIcon,
  KeyIcon,
  PlayCircleIcon,
  TagIcon,
  TrayArrowDownIcon,
  UserPlusIcon,
  UsersIcon,
  WrenchIcon,
  type Icon,
  ToggleRightIcon,
} from "@phosphor-icons/react";
import { api, type Activity, type Library, type MetadataSettings, type User } from "../api";
import { Alert, Backdrop, Field, Needs, needs, ask } from "../components";
import { LANGUAGES, METADATA_TAGS, languageLabel, t, N_ } from "../i18n";
import { useLiveEvent } from "../events";
import { FeaturesPanel } from "./AdminFeatures";
import { SignInPanel } from "./AdminSSO";
import { TwoFactorPanel, type TwoFactorStatus } from "./Account";
import { DuplicatesPanel } from "./AdminDuplicates";
import { count, relative, when } from "../format";
import { Backups, Jobs, Tasks } from "./Admin";
import { History, PlaybackSettings, Streams } from "./AdminPlayback";
import { PeoplePanel, StatsPanel } from "./AdminUsers";
import { InvitesPanel } from "./AdminInvites";
import { ImportPanel } from "./AdminImport";
import { SubtitlesPanel } from "./Subtitles";
import { RequestsPanel } from "./AdminRequests";
import { NotifyPanel } from "./AdminNotify";
import { CastPanel, JellyfinPanel } from "./AdminJellyfin";
import { BookAppsPanel } from "./AppPasswords";
import { DownloadSettingsPanel } from "./Downloads";
import { Link, navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** The Server area's sections, in menu order. Each has its own address,
 *  /admin/<id>; /admin is the overview. */
const SECTIONS: { id: string; label: string; icon: Icon; about: string; ownerOnly?: boolean }[] = [
  { id: "overview", label: N_("Overview"), icon: ChartBarIcon, about: N_("What is playing now, and how the server has been used.") },
  { id: "people", label: N_("People"), icon: UsersIcon, about: N_("Who can sign in, what they can see, and their devices.") },
  { id: "invites", label: N_("Invite links"), icon: UserPlusIcon, about: N_("Links that let someone make their own account, with access you choose.") },
  { id: "libraries", label: N_("Libraries"), icon: FolderOpenIcon, about: N_("The folders Muncher reads and how they are scanned.") },
  {
    id: "duplicates",
    label: N_("Duplicates"),
    icon: CopyIcon,
    about: N_("Titles that are on the server more than once: where each copy is and how they differ."),
  },
  { id: "metadata", label: N_("Metadata"), icon: TagIcon, about: N_("Where titles, artwork, people and ratings come from.") },
  { id: "playback", label: N_("Playback"), icon: PlayCircleIcon, about: N_("Converting video for devices, downloads and subtitles.") },
  { id: "requests", label: N_("Requests"), icon: TrayArrowDownIcon, about: N_("What people may ask for, and where approved requests go.") },
  { id: "channels", label: N_("Notifications"), icon: BellIcon, about: N_("E-mail, ntfy, Gotify, Discord and webhook channels, and messages to everyone.") },
  { id: "apps", label: N_("Apps and casting"), icon: DevicesIcon, about: N_("Jellyfin apps on phones and TVs, and Chromecast.") },
  { id: "features", label: N_("Features"), icon: ToggleRightIcon, about: N_("Parts of Muncher you can switch off for everyone.") },
  { id: "sign-in", label: N_("Sign-in"), icon: KeyIcon, about: N_("The server's public address, and signing in with an identity provider.") },
  {
    id: "import",
    label: N_("Import"),
    icon: ArrowSquareInIcon,
    about: N_("Bring watch history, favourites, thumbs and playlists over from Plex, Jellyfin or Emby."),
    ownerOnly: true,
  },
  { id: "maintenance", label: N_("Maintenance"), icon: WrenchIcon, about: N_("Background tasks, backups and when things run.") },
  { id: "activity", label: N_("Activity"), icon: ClockCounterClockwiseIcon, about: N_("What has happened on the server, newest first.") },
];

export const serverSection = (id: string) => (id === "overview" ? "/admin" : `/admin/${id}`);

/** Addresses that were renamed: old links and bookmarks still arrive at the right section. */
const RENAMED_SECTIONS: Record<string, string> = { notifications: "channels" };

export function AdminPage({ me, libraries, section: asked }: { me: User; libraries: Library[]; section: string }) {
  const isOwner = me.role === "owner";
  const section = RENAMED_SECTIONS[asked] ?? asked;
  useEffect(() => {
    if (section !== asked) navigate(serverSection(section), true);
  }, [section, asked]);
  const sections = SECTIONS.filter((s) => isOwner || !s.ownerOnly);
  const current = sections.find((s) => s.id === section) ?? sections[0];
  // On a phone the menu is a row of tabs: keep the open one in view.
  const menu = useRef<HTMLElement>(null);
  useEffect(() => {
    menu.current?.querySelector(".active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [current.id]);
  // The admin pages wait until an admin who must have two-factor sign-in has it.
  const [gate, setGate] = useState<boolean | null>(null);
  const checkGate = useCallback(() => {
    api
      .get<TwoFactorStatus>("/api/v1/me/2fa")
      .then((s) => setGate(s.required && s.available && !s.enabled))
      .catch(() => setGate(false));
  }, []);
  useEffect(checkGate, [checkGate]);
  let body: ReactNode;
  switch (gate ? "2fa" : current.id) {
    case "2fa":
      body = (
        <>
          <Alert kind="info">{t("Turn on two-factor sign-in in your account first: the admin pages need it.")}</Alert>
          <TwoFactorPanel onChanged={checkGate} />
        </>
      );
      break;
    case "people":
      body = <PeoplePanel libraries={libraries} me={me} />;
      break;
    case "invites":
      body = <InvitesPanel libraries={libraries} me={me} />;
      break;
    case "libraries":
      body = <Libraries libraries={libraries} />;
      break;
    case "duplicates":
      body = <DuplicatesPanel />;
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
    case "channels":
      body = <NotifyPanel />;
      break;
    case "apps":
      body = (
        <>
          <JellyfinPanel />
          <CastPanel />
          <BookAppsPanel />
        </>
      );
      break;
    case "features":
      body = <FeaturesPanel />;
      break;
    case "sign-in":
      body = <SignInPanel libraries={libraries} isOwner={isOwner} />;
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
    case "import":
      body = <ImportPanel />;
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
      <nav className="server-menu" aria-label={t("Server")} ref={menu}>
        <span className="server-menu-title">{t("Server")}</span>
        {sections.map((s) => (
          <Link
            key={s.id}
            to={serverSection(s.id)}
            className={s.id === current.id ? "active" : ""}
            aria-current={s.id === current.id ? "page" : undefined}
          >
            <s.icon aria-hidden />
            {t(s.label)}
          </Link>
        ))}
      </nav>
      <div className="server-body">
        <header className="server-head">
          <h1>{t(current.label)}</h1>
          <p className="muted">{t(current.about)}</p>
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
      setNote(t("Scanning {name}…", { name: l.name }));
    } catch (e) {
      setError(message(e));
    }
  }

  async function refreshMetadata(l: Library) {
    setError("");
    try {
      await api.post(`/api/v1/admin/libraries/${l.id}/refresh-metadata?all=true`);
      setNote(t("Fetching metadata for {name}…", { name: l.name }));
    } catch (e) {
      setError(message(e));
    }
  }

  async function removeMissing(l: Library) {
    if (
      !(await ask(
        t(
          "Forget {files} in {library}? Titles left without any file, and their watch history, are removed from the catalogue. Files on disk are not touched.",
          { files: count(l.counts.missingFiles, "missing file"), library: l.name },
        ),
      ))
    )
      return;
    try {
      const r = await api.post<{ removedItems: number }>(`/api/v1/admin/libraries/${l.id}/remove-missing`);
      setNote(t("Removed {titles} from {library}.", { titles: count(r.removedItems, "title"), library: l.name }));
    } catch (e) {
      setError(message(e));
    }
  }

  async function remove(l: Library) {
    if (!(await ask(t("Remove the library \"{name}\"? Its catalogue and watch history are deleted. Files on disk are not touched.", { name: l.name })))) return;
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
        <h2>{t("Libraries")}</h2>
        <button className="small primary" onClick={() => setEditing("new")}>
          {t("Add library")}
        </button>
      </div>
      <Alert>{error}</Alert>
      <Alert kind="info">{note}</Alert>
      {libraries.length === 0 && <p className="muted">{t("No libraries yet.")}</p>}
      <ul className="list">
        {libraries.map((l) => (
          <li key={l.id}>
            <div className="grow">
              <strong>{l.name}</strong>
              <span className="badge muted-badge">{t(KIND_LABELS[l.kind])}</span>
              <div className="muted small">
                {contents(l)}
                {l.lastScanAt ? ` · ${t("scanned {when}", { when: relative(l.lastScanAt) })}` : ` · ${t("not scanned yet")}`}
              </div>
              {l.counts.missingFiles > 0 && (
                <div className="small error">
                  {t("{files} missing", { files: count(l.counts.missingFiles, "file") })}{" · "}
                  <button className="link" onClick={() => void removeMissing(l)}>
                    {t("forget them")}
                  </button>
                </div>
              )}
              <div className="muted small path">{(l.paths ?? []).join(" · ")}</div>
            </div>
            <button className="small" onClick={() => void scan(l)}>
              {t("Scan")}
            </button>
            <button className="small" onClick={() => void refreshMetadata(l)} title={t("Fetch metadata and artwork again for every title")}>
              {t("Refresh metadata")}
            </button>
            <button className="small" onClick={() => navigate(`/admin/library/${l.id}`)} title={t("Rename and organise files, export NFO files and artwork, reports")}>
              {t("Manage files")}
            </button>
            <button className="small" onClick={() => setEditing(l)}>
              {t("Edit")}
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
  movie: N_("Movies"),
  show: N_("TV shows"),
  anime: N_("Anime"),
  documentary: N_("Documentaries"),
  music: N_("Music"),
  book: N_("Books"),
  photo: N_("Photos"),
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
  { kind: "show", label: N_("Shows"), hint: N_("Series only, with details from TMDb.") },
  {
    kind: "anime",
    label: N_("Anime"),
    hint: N_("Series and films together, with details from AniList. Fansub names like \"[Group] Title - 01.mkv\" work."),
  },
  { kind: "documentary", label: N_("Documentaries"), hint: N_("Documentary films and series together, with details from TMDb.") },
];

function LibraryDialog(props: { library: Library | null; onClose: () => void; onDelete?: () => void }) {
  const l = props.library;
  const [name, setName] = useState(l?.name ?? "");
  const [kind, setKind] = useState<Library["kind"]>(l?.kind ?? "movie");
  const [animeTitles, setAnimeTitles] = useState<"english" | "romaji">(l?.animeTitles ?? "english");
  const tvKind = kind === "show" || kind === "anime" || kind === "documentary";
  const [paths, setPaths] = useState<string[]>(l?.paths ?? []);
  const missing = needs(!name.trim() && t("Enter a name."), paths.length === 0 && t("Add at least one folder."));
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
      <form className="card modal" onSubmit={submit} onClick={(e) => e.stopPropagation()} aria-label={t("Library")}>
        <h2>{l ? t("Edit {name}", { name: l.name }) : t("Add a library")}</h2>
        <Field label={t("Name")}>
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder={t("Movies")} autoFocus required />
        </Field>
        {!l && (
          <div className="choice">
            <button type="button" className={kind === "movie" ? "choice-item selected" : "choice-item"} onClick={() => setKind("movie")}>
              <strong>{t("Movies")}</strong>
              <span>{t("One movie per file or folder: {example}", { example: '"Alien (1979)/Alien (1979).mkv"' })}</span>
            </button>
            <button type="button" className={tvKind ? "choice-item selected" : "choice-item"} onClick={() => !tvKind && setKind("show")}>
              <strong>{t("TV shows")}</strong>
              <span>{t("A folder per show: {example}; anime and documentaries too", { example: '"Lost/Season 01/Lost - S01E01.mkv"' })}</span>
            </button>
            <button type="button" className={kind === "music" ? "choice-item selected" : "choice-item"} onClick={() => setKind("music")}>
              <strong>{t("Music")}</strong>
              <span>{t("Filed by the songs' tags; folders like \"Artist/Album/01 Song.flac\" fill gaps")}</span>
            </button>
            <button type="button" className={kind === "book" ? "choice-item selected" : "choice-item"} onClick={() => setKind("book")}>
              <strong>{t("Books")}</strong>
              <span>{t("EPUB, PDF and comics (CBZ), and audiobooks: \"Author/Book/01.mp3\" or one .m4b per book")}</span>
            </button>
            <button type="button" className={kind === "photo" ? "choice-item selected" : "choice-item"} onClick={() => setKind("photo")}>
              <strong>{t("Photos and home videos")}</strong>
              <span>{t("Each folder is an album; JPEG, PNG, WebP, GIF, HEIC and camera RAW, and your own videos")}</span>
            </button>
          </div>
        )}
        {!l && tvKind && (
          <div className="field">
            <span className="field-label" id="show-kind">
              {t("What kind of shows?")}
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
                  {t(k.label)}
                </button>
              ))}
            </div>
            <span className="field-hint">{t(SHOW_KINDS.find((k) => k.kind === kind)?.hint ?? "")}</span>
          </div>
        )}
        {kind === "anime" && (
          <div className="field">
            <span className="field-label" id="anime-titles">
              {t("Titles")}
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
                  {v === "english" ? t("English") : t("Romaji")}
                </button>
              ))}
            </div>
            <span className="field-hint">
              {animeTitles === "english"
                ? t("\"Frieren: Beyond Journey's End\"; romaji where there is no English title.")
                : t("Japanese in Latin letters: \"Sousou no Frieren\".")}
            </span>
          </div>
        )}
        <div className="field">
          <span className="field-label">{t("Folders")}</span>
          {paths.length === 0 && <span className="muted small">{t("No folders yet.")}</span>}
          <ul className="list compact">
            {paths.map((p) => (
              <li key={p}>
                <span className="path">{p}</span>
                <button type="button" className="small" onClick={() => setPaths(paths.filter((x) => x !== p))}>
                  {t("Remove")}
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
                {t("Add folder…")}
              </button>
            </div>
          )}
          <span className="field-hint">
            {t("Muncher only reads these folders, unless you make the library managed under Manage files. It never deletes your files.")}
          </span>
        </div>
        <Alert>{error}</Alert>
        <Needs list={missing} />
        <div className="actions">
          {props.onDelete && (
            <button type="button" className="danger" onClick={props.onDelete}>
              {t("Remove library")}
            </button>
          )}
          <span className="spacer" />
          <button type="button" onClick={props.onClose}>
            {t("Cancel")}
          </button>
          <button className="primary" disabled={busy || missing.length > 0}>
            {l ? t("Save") : t("Add and scan")}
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
          aria-label={t("Folder path")}
        />
        <button type="button" className="small" onClick={() => setAt(typed)}>
          {t("Go")}
        </button>
      </div>
      <Alert>{error}</Alert>
      <ul className="picker-list">
        {list?.parent && (
          <li>
            <button type="button" className="link" onClick={() => setAt(list.parent)}>
              <ArrowUpIcon aria-hidden /> {t("Up one folder")}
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
        {list && list.dirs.length === 0 && <li className="muted small">{t("No sub-folders.")}</li>}
      </ul>
      <div className="actions">
        <span className="muted small path grow">{list?.path}</span>
        <button type="button" className="small" onClick={props.onCancel}>
          {t("Cancel")}
        </button>
        <button type="button" className="small primary" disabled={!list} onClick={() => list && props.onPick(list.path)}>
          {t("Use this folder")}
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
        <p className="muted">{t("Loading…")}</p>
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
    void save(body, any ? t("Accepted. Metadata is being fetched again for every library.") : t("Saved."));
  }

  async function removeKey(field: string, what: string, consequence: string) {
    if (!(await ask(t("Remove the {service} key? {consequence}", { service: what, consequence })))) return;
    void save({ [field]: "" }, t("{service} key removed.", { service: what }));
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
        {t("The {service} key is set on the server with {variable}.", { service: what, variable: env })}
      </p>
    ) : (
      <Field
        label={
          builtIn
            ? t("Your own {service} key", { service: what })
            : has
              ? t("Replace the {service} key", { service: what })
              : t("{service} API key", { service: what })
        }
        hint={hint}
      >
        <input
          type="password"
          value={keys[field]}
          onChange={(e) => setKeys({ ...keys, [field]: e.target.value })}
          autoComplete="off"
          spellCheck={false}
          placeholder={
            builtIn
              ? t("Using Muncher's key. Paste yours to use it instead.")
              : has
                ? `••••••••  ${t("(leave empty to keep the current key)")}`
                : ""
          }
        />
      </Field>
    );
  const builtInAvailable = settings.builtInTmdb || settings.builtInFanart;
  const ownTMDb = settings.hasKey && !settings.keyFromEnv && !settings.tmdbIsBuiltIn;
  const ownFanart = settings.hasFanartKey && !settings.fanartKeyFromEnv && !settings.fanartIsBuiltIn;
  // What removing an own key leads to: Muncher's key again, or none.
  const afterRemove = (builtIn: boolean, otherwise: string) =>
    builtIn && settings.useBuiltIn ? t("Muncher's built-in key is used again.") : otherwise;
  return (
    <section className="panel metadata-panel">
      <div className="panel-head">
        <h2>{t("Metadata")}</h2>
        <span className="badges">
          {settings.hasKey ? (
            <span className="badge ok-badge">{settings.tmdbIsBuiltIn ? t("TMDb: Muncher's key") : t("TMDb connected")}</span>
          ) : (
            <span className="badge warn-badge">{t("No TMDb key")}</span>
          )}
          {settings.hasOmdbKey && <span className="badge ok-badge">OMDb</span>}
          {settings.hasFanartKey && <span className="badge ok-badge">{settings.fanartIsBuiltIn ? t("fanart.tv: Muncher's key") : "fanart.tv"}</span>}
        </span>
      </div>
      <p className="muted small">
        {t("Titles, descriptions, cast and artwork come from")}{" "}
        <a href="https://www.themoviedb.org/" target="_blank" rel="noopener noreferrer">
          TMDb
        </a>
        {t(", NFO files next to your media, and posters or fanart in the media folders.")}{" "}
        {t("NFO files and local artwork win over TMDb; fields you edit by hand win over both. Without a key, only the files are used. Requests need a TMDb key too.")}
      </p>
      {(settings.standIns?.length ?? 0) > 0 && (
        <Alert kind="info">
          {t(
            "This server uses stand-ins, not the real services, for {services}. Keys are not checked by the real services and real titles will not match. To use the real services, start the server without these variables.",
            { services: settings.standIns!.join(", ") },
          )}
        </Alert>
      )}
      {builtInAvailable && (
        <div className="setting-row">
          <div>
            <strong>{t("Use Muncher's keys")}</strong>
            <div className="muted small">
              {t("For TMDb and fanart.tv when you have not added a key of your own. Turn off to use only your own keys.")}
            </div>
          </div>
          <label className="switch" title={settings.useBuiltIn ? t("Turn off") : t("Turn on")}>
            <input
              type="checkbox"
              checked={settings.useBuiltIn}
              disabled={busy}
              onChange={(e) =>
                void save(
                  { useBuiltIn: e.target.checked },
                  e.target.checked ? t("Muncher's keys are used where you have none.") : t("Only your own keys are used now."),
                )
              }
            />
            <span aria-hidden />
            <span className="sr-only">{t("Use Muncher's keys")}</span>
          </label>
        </div>
      )}
      <form onSubmit={submit}>
        <div className="grid2">
          <Field
            label={t("Default language")}
            hint={t("For new users, and the language titles and descriptions are kept in first. Each user can choose their own.")}
          >
            <select value={language} onChange={(e) => setLanguage(e.target.value)} required>
              {!Object.values(METADATA_TAGS).includes(language) && <option value={language}>{language}</option>}
              {LANGUAGES.map((l) => (
                <option key={l.code} value={METADATA_TAGS[l.code]} lang={l.code}>
                  {languageLabel(l)}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t("Country")} hint={t("For age ratings and release dates, e.g. US, SK, DE")}>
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
            {t(
              "Free for personal use: create an account at themoviedb.org, then Settings → API. Paste the API key or the read access token. It is checked with TMDb, stored encrypted and never shown again.",
            )}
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
              {t("Optional: IMDb, Rotten Tomatoes and Metacritic scores. Get a free key at")}{" "}
              <a href="https://www.omdbapi.com/apikey.aspx" target="_blank" rel="noopener noreferrer">
                omdbapi.com
              </a>{" "}
              {t("(1000 requests a day; answers are kept for days).")}
            </>,
          )}
          {keyField(
            "fanartKey",
            "fanart.tv",
            settings.hasFanartKey,
            settings.fanartKeyFromEnv,
            "MUNCHER_FANART_KEY",
            <>
              {t("Optional: logos, banners and landscape art. Get a project key from your")}{" "}
              <a href="https://fanart.tv/get-an-api-key/" target="_blank" rel="noopener noreferrer">
                {t("fanart.tv account")}
              </a>
              {t(". Shows need TheTVDB ids, which TMDb usually knows.")}
            </>,
            settings.fanartIsBuiltIn,
          )}
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? t("Checking…") : t("Save")}
          </button>
          {ownTMDb && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                void removeKey(
                  "tmdbKey",
                  "TMDb",
                  afterRemove(
                    settings.builtInTmdb,
                    t("Titles keep their current metadata; new titles only get what their files and NFO files say."),
                  ),
                )
              }
            >
              {t("Remove my TMDb key")}
            </button>
          )}
          {settings.hasOmdbKey && !settings.omdbKeyFromEnv && (
            <button type="button" className="danger" disabled={busy} onClick={() => void removeKey("omdbKey", "OMDb", t("Scores already fetched stay until the next refresh."))}>
              {t("Remove OMDb key")}
            </button>
          )}
          {ownFanart && (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() =>
                void removeKey("fanartKey", "fanart.tv", afterRemove(settings.builtInFanart, t("Its artwork disappears with each title's next refresh.")))
              }
            >
              {t("Remove my fanart.tv key")}
            </button>
          )}
        </div>
      </form>
      <p className="muted small attribution">
        This product uses the TMDb API but is not endorsed or certified by TMDb. {t("Ratings from OMDb, artwork from fanart.tv.")}
      </p>
    </section>
  );
}
