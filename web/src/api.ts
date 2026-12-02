// Thin client for the Muncher API. The browser session lives in an HttpOnly
// cookie, so no token is ever handled by this code.

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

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
    throw new ApiError(res.status, e.code ?? "error", e.message ?? `Request failed (${res.status})`);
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
};

export type User = {
  id: string;
  username: string;
  displayName: string;
  role: "owner" | "admin" | "user" | "child";
  lastLoginAt?: string;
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
  kind: "movie" | "show";
  paths?: string[];
  lastScanAt?: string;
  counts: { movies: number; shows: number; episodes: number; files: number; missingFiles: number };
};

export type Card = {
  id: string;
  kind: "movie" | "show" | "season" | "episode";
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
  posterId?: string;
  backdropId?: string;
};

/** URL of an artwork image served by Muncher. */
export const imageUrl = (id: string) => `/api/v1/images/${encodeURIComponent(id)}`;

export type Credit = { personId: string; name: string; role: string; character?: string; imageId?: string };

export type PersonHit = { id: string; name: string; imageId?: string; credits: number };

export type MetadataSettings = { language: string; country: string; hasKey: boolean; keyFromEnv: boolean };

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
  userData: { played: boolean; playCount: number; positionMs: number; lastPlayedAt?: string };
  versions?: Version[];
  children?: Card[];
  nextUp?: Card;

  originalTitle?: string;
  sortTitle?: string;
  tagline?: string;
  contentRating?: string;
  communityRating?: number;
  status?: string;
  matchState?: "unmatched" | "matched" | "manual";
  posterId?: string;
  backdropId?: string;
  logoId?: string;
  stillId?: string;
  genres?: string[];
  studios?: string[];
  networks?: string[];
  cast?: Credit[];
  crew?: Credit[];
  collections?: { id: string; title: string }[];
  externalIds?: Record<string, string>;
  lockedFields?: EditableField[];
  metadataRefreshedAt?: string;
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
    id = crypto.randomUUID();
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
