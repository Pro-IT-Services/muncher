// Thin client for the Muncher API. The browser session lives in an HttpOnly
// cookie, so no token is ever handled by this code.
import { N_, t } from "./i18n";

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

/** The server's errors are in English; those whose meaning is fixed by their
 *  code are shown in the viewer's language instead. */
const ERROR_TEXT: Record<string, string> = {
  no_tmdb_key: N_("This server has no TMDb key yet. An admin can add one under Server → Metadata."),
  no_key: N_("This server has no TMDb key yet. An admin can add one under Server → Metadata."),
  requests_disabled: N_("Requests are switched off on this server."),
  account_disabled: N_("This account is switched off. Ask the server's admin."),
  wrong_password: N_("The current password is wrong."),
  no_ffmpeg: N_("This needs FFmpeg on the server, and it was not found."),
  totp_required: N_("Enter the code from your authenticator app."),
  totp_invalid: N_("That code is not right, or was already used."),
  "2fa_required": N_("Turn on two-factor sign-in in your account first: the admin pages need it."),
  "2fa_setup_required": N_("Turn on two-factor sign-in first: this account needs it."),
  invite_invalid: N_("This invite link does not work. It may have expired, been used up or been withdrawn."),
  username_taken: N_("That user name is taken. Choose another."),
};
const errorText = (code: string) => (ERROR_TEXT[code] ? t(ERROR_TEXT[code]) : undefined);

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const e = data?.error ?? {};
    const code: string = e.code ?? "error";
    throw new ApiError(res.status, code, errorText(code) ?? e.message ?? `Request failed (${res.status})`);
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body ?? {}),
  patch: <T>(path: string, body: unknown) => request<T>("PATCH", path, body),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, body),
  del: <T>(path: string) => request<T>("DELETE", path),
};

export type SystemInfo = {
  name: string;
  version: string;
  mode: "setup" | "normal";
  setup?: { needsDatabase: boolean; needsOwner: boolean };
  needsToken?: boolean; // setup mode: false when this browser is on the server's computer or local network
  cast?: boolean; // casting to Chromecast is switched on
  castAddress?: string; // where a Chromecast reaches the server, if set
  builtInKeys?: { tmdb: boolean; fanart: boolean }; // setup mode: this build has Muncher's own keys
  defaultLanguage?: string; // the server's default language (normal mode)
  features?: Features; // the optional parts the server offers (normal mode)
};

/** Optional parts an admin can switch off for everyone. */
export type Features = {
  issues: boolean;
  playlists: boolean;
  recommendations: boolean;
  watchOrderList?: boolean;
  adminTwoFactor?: boolean; // administrators need two-factor sign-in (the owner decides)
};

/** A user's top bar: place ids in their order, and the ones hidden. */
export type Nav = { order: string[]; hidden: string[] };

export type User = {
  id: string;
  username: string;
  displayName: string;
  role: "owner" | "admin" | "user" | "child";
  lastLoginAt?: string;
  language: string; // "" until chosen (asked at first sign-in)
  nav?: Nav;
  mustSetUpTwoFactor?: boolean; // nothing else works until two-factor sign-in is on
};

export type Device = {
  id: string;
  name: string;
  client: string;
  clientVersion: string;
  platform: string;
  lastSeenAt: string;
  lastIp: string;
  current: boolean;
};

export type Activity = {
  id: string;
  at: string;
  userId?: string;
  severity: string;
  kind: string;
  message: string;
};

export type Job = {
  id: string;
  kind: string;
  state: "queued" | "running" | "succeeded" | "failed" | "cancelled";
  progress: number;
  attempts: number;
  maxAttempts: number;
  lastError?: string;
  createdAt: string;
  runAt: string;
  startedAt?: string;
  finishedAt?: string;
};

export type ScheduledTask = {
  key: string;
  description: string;
  kind: string;
  intervalMinutes: number;
  enabled: boolean;
  nextRunAt: string;
  lastRunAt?: string;
};

export type BackupFile = { name: string; kind: string; size: number; createdAt: string };

export type Library = {
  id: string;
  name: string;
  kind: "movie" | "show" | "anime" | "documentary" | "music" | "book" | "photo";
  animeTitles?: "english" | "romaji"; // anime libraries
  paths?: string[];
  lastScanAt?: string;
  counts: {
    movies: number;
    shows: number;
    episodes: number;
    artists: number;
    albums: number;
    tracks: number;
    photos: number;
    homeVideos: number;
    files: number;
    missingFiles: number;
  };
};

export type Card = {
  id: string;
  kind: "movie" | "show" | "season" | "episode" | "artist" | "album" | "track" | "audiobook" | "book" | "photoalbum" | "photo" | "homevideo";
  title: string;
  year?: number;
  indexNumber?: number;
  parentIndexNumber?: number;
  runtimeMs?: number;
  addedAt: string;
  showId?: string;
  showTitle?: string;
  played: boolean;
  positionMs: number;
  episodeCount?: number;
  unplayedCount?: number;
  lastPlayedAt?: string;
  newEpisodes?: number;
  /** On Home: the next episode of a show the viewer is following. */
  nextUp?: boolean;
  /** An unwatched episode whose title and still are held back for this viewer. */
  spoiler?: boolean;
  posterId?: string;
  backdropId?: string;
};

/** Why a title was recommended. */
export type RecReason = {
  kind: "watched" | "person" | "genre" | "collection" | "viewers" | "popular" | "new" | "rated" | "explore";
  itemId?: string;
  title?: string;
  name?: string;
  role?: string;
};

export type RecCard = Card & { reason: RecReason };

/** A row of recommendations on Home. */
export type RecRow = {
  kind: "forYou" | "becauseYouWatched" | "genre";
  seed?: { id: string; title: string };
  genre?: string;
  items: RecCard[];
};

/** URL of an artwork image served by Muncher. */
export const imageUrl = (id: string) => `/api/v1/images/${encodeURIComponent(id)}`;

export type Credit = { personId: string; name: string; role: string; character?: string; imageId?: string };

export type PersonHit = { id: string; name: string; imageId?: string; credits: number };

export type MetadataSettings = {
  language: string;
  country: string;
  hasKey: boolean;
  keyFromEnv: boolean;
  hasOmdbKey: boolean;
  omdbKeyFromEnv: boolean;
  hasFanartKey: boolean;
  fanartKeyFromEnv: boolean;
  musicBrainz: boolean;
  builtInTmdb: boolean; // this build has Muncher's own TMDb key
  builtInFanart: boolean;
  useBuiltIn: boolean; // built-in keys stand in where there is no own key
  tmdbIsBuiltIn: boolean; // the key in use is Muncher's own
  fanartIsBuiltIn: boolean;
  standIns?: string[]; // providers reached at another address (development)
};

/** The setup wizard's metadata answers. */
export type MetadataChoice = {
  language: string;
  country: string;
  useBuiltIn: boolean;
  tmdbKey?: string;
  fanartKey?: string;
  omdbKey?: string;
};

export type MatchCandidate = {
  provider: string;
  id: string;
  title: string;
  originalTitle?: string;
  year?: number;
  overview?: string;
  posterUrl?: string;
  score: number;
};

export type ItemImage = {
  id: string;
  kind: string;
  source: "remote" | "local";
  provider?: string; // tmdb, fanart, anilist, local …
  language?: string;
  width?: number;
  height?: number;
  selected: boolean;
};

export const EDITABLE_FIELDS = [
  "title",
  "sortTitle",
  "originalTitle",
  "year",
  "overview",
  "tagline",
  "contentRating",
  "premiereDate",
  "genres",
] as const;
export type EditableField = (typeof EDITABLE_FIELDS)[number];

export type MediaStream = {
  id: string;
  index: number;
  kind: "video" | "audio" | "subtitle" | "attachment" | "data";
  codec: string;
  profile?: string;
  language?: string;
  title?: string;
  default?: boolean;
  forced?: boolean;
  external?: boolean;
  width?: number;
  height?: number;
  frameRate?: number;
  bitDepth?: number;
  hdrFormat?: string;
  channels?: number;
  channelLayout?: string;
  /** Badge of an audio track: atmos, dtsx, dtshdma, dts, truehd or eac3. */
  audioFormat?: string;
  bitrate?: number;
  webVtt?: boolean;
};

export type MediaFile = {
  id: string;
  part: number;
  path?: string;
  size: number;
  container: string;
  durationMs?: number;
  missing: boolean;
  probeError?: string;
  probeFailed?: boolean;
  streams: MediaStream[];
  chapters: { startMs: number; endMs: number; title?: string }[];
};

export type Version = {
  id: string;
  label: string;
  edition?: string;
  container: string;
  durationMs?: number;
  bitrate?: number;
  width?: number;
  height?: number;
  videoCodec?: string;
  audioCodec?: string;
  hdrFormat?: string;
  files: MediaFile[];
};

export type ItemDetail = {
  id: string;
  // Admins reading another language than the server's: the item's own
  // (untranslated) text, which editing changes.
  ownText?: { title: string; overview: string; tagline: string };
  kind: Card["kind"];
  libraryId: string;
  title: string;
  year?: number;
  indexNumber?: number;
  indexNumberEnd?: number;
  parentIndexNumber?: number;
  premiereDate?: string;
  runtimeMs?: number;
  overview?: string;
  available: boolean;
  addedAt: string;
  show?: { id: string; title: string; year?: number };
  season?: { id: string; title: string; indexNumber?: number };
  artist?: { id: string; title: string };
  album?: { id: string; title: string; year?: number };
  artists?: string[];
  userData: {
    played: boolean;
    playCount: number;
    positionMs: number;
    lastPlayedAt?: string;
    favorite?: boolean;
    locator?: Record<string, number> | null;
    /** Movies and shows: the viewer said they are not interested. */
    notInterested?: boolean;
    /** The viewer's thumb: 1 up, -1 down, 0 none. */
    rating?: number;
    /** Hidden from the viewer's Continue Watching and Next Up. */
    hiddenFromContinue?: boolean;
    watchlist?: boolean;
  };
  /** An unwatched episode: its title and text are held back for this viewer. */
  spoiler?: boolean;
  versions?: Version[];
  children?: Card[];
  nextUp?: Card;

  originalTitle?: string;
  sortTitle?: string;
  tagline?: string;
  contentRating?: string;
  communityRating?: number;
  ratings?: { source: "imdb" | "rotten_tomatoes" | "metacritic"; value: number; votes?: number }[];
  status?: string;
  matchState?: "unmatched" | "matched" | "manual";
  posterId?: string;
  backdropId?: string;
  logoId?: string;
  stillId?: string;
  genres?: string[];
  /** Genres in the viewer's language, by stored name (links filter by the stored name). */
  genreNames?: Record<string, string>;
  studios?: string[];
  networks?: string[];
  cast?: Credit[];
  crew?: Credit[];
  collections?: { id: string; title: string }[];
  externalIds?: Record<string, string>;
  lockedFields?: EditableField[];
  metadataRefreshedAt?: string;
};

/** A song, with what the player needs to play it. */
export type Track = {
  id: string;
  entryId?: string;
  title: string;
  artists: string[];
  albumId: string;
  albumTitle: string;
  artistId: string;
  artistName: string;
  disc?: number;
  number?: number;
  year?: number;
  runtimeMs?: number;
  posterId?: string;
  favorite: boolean;
  /** the signed-in person's thumbs on the song: 1 up, -1 down, 0 none */
  rating?: number;
  playCount: number;
  fileId?: string;
  container?: string;
  codec?: string;
  bitrate?: number;
  sampleRate?: number;
  channels?: number;
  replayGain?: ReplayGain;
  gapless?: Gapless;
};

/** Loudness from the file's tags: dB to add, peaks as a fraction of full scale. */
export type ReplayGain = { trackGain?: number; trackPeak?: number; albumGain?: number; albumPeak?: number };

/** Silence the encoder added, in samples. */
export type Gapless = { delaySamples: number; paddingSamples: number; samples: number };

export type LyricLine = { startMs?: number; text: string };

export type Lyrics = {
  source: "lrc" | "txt" | "embedded";
  synced: boolean;
  title?: string;
  artist?: string;
  album?: string;
  lines: LyricLine[];
};

export type Playlist = {
  id: string;
  name: string;
  count: number;
  durationMs: number;
  updatedAt: string;
  posterIds: string[];
  tracks?: Track[];
  /** Set for a smart playlist: its songs come from these rules; it has no entries. */
  smart?: SmartRules;
  /** The stored rules no longer pass the server's checks: no songs until they are fixed. */
  invalidRules?: boolean;
};

export type SmartRule = {
  field: string;
  op: string;
  value: string | number | boolean;
  value2?: number;
};

export type SmartRules = {
  kind: "song";
  match: "all" | "any";
  rules: SmartRule[];
  sort: string;
  desc: boolean;
  limit: { count?: number; minutes?: number };
};

/** An audiobook as one timeline over its files. */
export type Audiobook = {
  id: string;
  title: string;
  durationMs: number;
  positionMs: number;
  finished: boolean;
  parts: { fileId: string; startMs: number; durationMs: number; container: string; codec: string }[];
  chapters: { title: string; startMs: number }[];
};

/** What the reader needs to show a book file. */
export type ReadInfo = {
  itemId: string;
  title: string;
  format: "epub" | "cbz" | "pdf";
  base: string;
  spine?: string[];
  toc?: { title: string; href: string; level: number }[];
  pages?: number;
  locator: { spine?: number; scroll?: number; page?: number } | null;
  finished: boolean;
};

export type DatabaseConfig =
  | { driver: "sqlite"; sqlite?: { path?: string } }
  | {
      driver: "postgres";
      postgres: { host: string; port?: number; database: string; user: string; password?: string; sslmode?: string };
    };

export type DbTestResult = { ok: boolean; version?: string; schema?: string; message: string };

/** A stable id for this browser, so signing in again reuses the same device. */
export function browserDevice() {
  let id = localStorage.getItem("muncher.deviceId");
  if (!id) {
    // randomUUID exists only on secure pages (https, localhost); a server
    // opened at http://192.168.x.x has getRandomValues alone.
    id =
      typeof crypto.randomUUID === "function"
        ? crypto.randomUUID()
        : Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
    localStorage.setItem("muncher.deviceId", id);
  }
  const ua = navigator.userAgent;
  const browser = /Edg\//.test(ua)
    ? "Edge"
    : /Firefox\//.test(ua)
      ? "Firefox"
      : /Chrome\//.test(ua)
        ? "Chrome"
        : /Safari\//.test(ua)
          ? "Safari"
          : "Browser";
  const os = /Windows/.test(ua)
    ? "Windows"
    : /Android/.test(ua)
      ? "Android"
      : /iPhone|iPad/.test(ua)
        ? "iOS"
        : /Mac OS/.test(ua)
          ? "macOS"
          : /Linux/.test(ua)
            ? "Linux"
            : "";
  return {
    id,
    name: os ? `${browser} on ${os}` : browser,
    client: "Muncher Web",
    version: "0.1.0",
    platform: "web",
  };
}

export type Templates = { movieFolder: string; movieFile: string; showFolder: string; seasonFolder: string; episodeFile: string };

export type ManagerSettings = {
  writeMode: "readonly" | "managed";
  templates: Templates;
  defaults: Templates;
  fields: string[];
  examples: { movie: string; episode: string };
};

export type FileOp = { seq: number; op: string; src?: string; dst?: string; state: string; error?: string; itemId?: string };

export type Batch = {
  id: string;
  libraryId: string;
  kind: "rename" | "export" | "subtitles";
  state: "planned" | "running" | "done" | "failed" | "undoing" | "undone";
  summary: Record<string, unknown>;
  error?: string;
  createdAt: string;
  finishedAt?: string;
  ops?: FileOp[];
};

export type PlanResult = {
  batch: Batch | null;
  unchanged: number;
  conflicts: { itemId: string; title: string; reason: string }[];
};

export type ReportItem = { itemId: string; title: string; detail: string };

export type SubtitleSettings = { hasKey: boolean; username: string; hasPassword: boolean; languages: string[] };

export type SubtitleResult = {
  fileId: number;
  language: string;
  release: string;
  downloads: number;
  hashMatch: boolean;
  hearingImpaired: boolean;
  forced: boolean;
};

// ── requests and issues ──────────────────────────────────────────────────

export type Mark = { itemId?: string; library?: "available" | "partial"; requestId?: string; requestStatus?: RequestStatus };

export type DiscoverCard = Mark & {
  mediaType: "movie" | "show";
  tmdbId: number;
  title: string;
  originalTitle?: string;
  year?: number;
  date?: string;
  overview?: string;
  posterUrl?: string;
  backdropUrl?: string;
  rating?: number;
  votes?: number;
};

export type DiscoverPage = { page: number; totalPages: number; results: DiscoverCard[] };

export type DiscoverSeason = {
  number: number;
  name: string;
  airDate?: string;
  episodeCount: number;
  here: number;
  status?: string;
};

export type DiscoverTitle = Mark & {
  mediaType: "movie" | "show";
  tmdbId: number;
  title: string;
  originalTitle?: string;
  year?: number;
  releaseDate?: string;
  overview?: string;
  tagline?: string;
  runtimeMin?: number;
  genres: string[];
  rating?: number;
  contentRating?: string;
  status?: string;
  posterUrl?: string;
  backdropUrl?: string;
  cast: { name: string; character?: string; profileUrl?: string }[];
  seasons?: DiscoverSeason[];
  recommended: DiscoverCard[];
  requests: MediaRequest[];
};

export type RequestStatus = "pending" | "approved" | "declined" | "processing" | "partial" | "available" | "failed";

export type MediaRequest = {
  id: string;
  mediaType: "movie" | "show";
  tmdbId: number;
  tvdbId?: number;
  imdbId?: string;
  title: string;
  year?: number;
  posterUrl?: string;
  is4k: boolean;
  status: RequestStatus;
  note?: string;
  requestedBy?: { id: string; name: string };
  decidedAt?: string;
  declineReason?: string;
  itemId?: string;
  seasons?: { number: number; status: string }[];
  progress?: { target?: string; state: string; detail?: string; error?: string; checkedAt?: string };
  targetId?: string;
  history?: { at: string; target: string; externalRef?: string; state: string; detail?: string; error?: string }[];
  createdAt: string;
  updatedAt: string;
  availableAt?: string;
};

export type RequestLimits = {
  enabled: boolean;
  canRequest: boolean;
  autoApprove: boolean;
  can4k: boolean;
  movieQuota: number;
  movieDays: number;
  moviesUsed: number;
  showQuota: number;
  showDays: number;
  seasonsUsed: number;
  movie4k: boolean;
  show4k: boolean;
  overrides: boolean;
};

export type RequestSettings = {
  enabled: boolean;
  movieQuota: number;
  movieDays: number;
  showQuota: number;
  showDays: number;
  autoApproveUsers: boolean;
  childrenCanRequest: boolean;
  usersCan4k: boolean;
};

export type RequestSettingsView = { settings: RequestSettings; hook: { path: string; username: string; password: string } };

export type RequestRules = {
  canRequest: boolean | null;
  autoApprove: boolean | null;
  can4k: boolean | null;
  movieQuota: number | null;
  movieDays: number | null;
  showQuota: number | null;
  showDays: number | null;
};

export type TargetOptions = {
  qualityProfileId?: number;
  rootFolder?: string;
  tags?: number[];
  languageProfileId?: number;
  minimumAvailability?: string;
  seriesType?: string;
  seasonFolders?: boolean;
  search?: boolean;
};

export type Target = {
  id: string;
  kind: "radarr" | "sonarr" | "webhook";
  name: string;
  baseUrl: string;
  hasKey: boolean;
  is4k: boolean;
  isDefault: boolean;
  enabled: boolean;
  options: TargetOptions;
};

export type Choice = { id: number; name: string; extra?: string };

export type TargetInfo = {
  version: string;
  qualityProfiles: Choice[];
  rootFolders: Choice[];
  tags: Choice[];
  languageProfiles?: Choice[];
};

export type Issue = {
  id: string;
  itemId: string;
  itemTitle: string;
  itemKind: string;
  showTitle?: string;
  kind: "video" | "audio" | "subtitle" | "metadata" | "other";
  body: string;
  status: "open" | "resolved";
  reportedBy?: { id: string; name: string };
  commentCount: number;
  createdAt: string;
  updatedAt: string;
  resolvedAt?: string;
  comments?: { id: string; user?: { id: string; name: string }; body: string; createdAt: string }[];
};
