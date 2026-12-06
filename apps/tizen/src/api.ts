// Muncher's own API (/api/v1, internal/api/openapi.yaml): the parts the TV app uses. Fields the
// app does not need are left out; the server may send more.

export type User = { id: string; username: string; displayName?: string; role?: string };
export type SignedIn = { token: string; user?: User & { mustSetUpTwoFactor?: boolean }; deviceId?: string; mustSetUpTwoFactor?: boolean };
export type DeviceCode = { deviceCode: string; userCode: string; verificationPath?: string; expiresIn?: number; interval?: number };
export type DeviceInfo = { id: string; name: string; client: string; version: string; platform: string };
export type Library = { id: string; name: string; kind: string };

export type Card = {
  id: string;
  kind: string;
  title?: string;
  year?: number;
  indexNumber?: number;
  parentIndexNumber?: number;
  runtimeMs?: number;
  showId?: string;
  showTitle?: string;
  played?: boolean;
  positionMs?: number;
  posterId?: string;
  backdropId?: string;
  /** Home: the next episode of a show being watched, not started yet. */
  nextUp?: boolean;
  /** An unwatched episode whose title was held back: the title is "Episode N" and the still is left out. */
  spoiler?: boolean;
};

export type Stream = {
  id: string;
  index?: number;
  kind: string;
  codec?: string;
  profile?: string;
  language?: string;
  title?: string;
  default?: boolean;
  forced?: boolean;
  external?: boolean;
  channels?: number;
};

export type Version = {
  id: string;
  label?: string;
  width?: number;
  height?: number;
  hdrFormat?: string;
  audioCodec?: string;
  files?: { id: string; streams?: Stream[] }[];
};

export type Credit = { personId?: string; name: string; role?: string; character?: string; imageId?: string | null };

export type ItemDetail = {
  id: string;
  kind: string;
  title?: string;
  originalTitle?: string;
  year?: number;
  indexNumber?: number;
  parentIndexNumber?: number;
  runtimeMs?: number;
  overview?: string;
  tagline?: string;
  contentRating?: string;
  communityRating?: number;
  /** imdb (0-10), rotten_tomatoes or metacritic (0-100) */
  ratings?: { source: string; value: number }[];
  backdropId?: string;
  stillId?: string;
  posterId?: string;
  logoId?: string;
  genres?: string[];
  /** Genres in the viewer's language, by their stored name. */
  genreNames?: Record<string, string>;
  studios?: string[];
  networks?: string[];
  cast?: Credit[];
  crew?: Credit[];
  userData?: {
    played?: boolean;
    positionMs?: number;
    favorite?: boolean;
    /** Thumbs: 1 up, -1 down, 0 none. */
    rating?: number;
    watchlist?: boolean;
    hiddenFromContinue?: boolean;
  };
  /** An episode's show. */
  show?: { id: string; title?: string };
  /** An unwatched episode with spoilers hidden: it comes already redacted. */
  spoiler?: boolean;
  children?: Card[];
  nextUp?: Card;
  versions?: Version[];
};

export type PersonHit = { id: string; name: string; imageId?: string; credits?: number };
export type Person = { id: string; name: string; birthday?: string; biography?: string; imageId?: string; items?: Card[] };
export type SearchResult = { items?: Card[]; people?: PersonHit[] };

/** What a title's header shows; many come in one call (Muncher.summaries). */
export type Summary = Pick<
  ItemDetail,
  "id" | "kind" | "title" | "originalTitle" | "tagline" | "overview" | "year" | "runtimeMs" | "contentRating" | "communityRating" | "ratings" | "logoId" | "genres" | "genreNames"
>;

export type VideoCaps = { profiles?: string[]; maxLevel?: number; maxBitDepth?: number; hdr?: string[]; maxWidth?: number; maxHeight?: number };
export type DeviceProfile = {
  name: string;
  containers: string[];
  video: Record<string, VideoCaps>;
  audio: Record<string, { maxChannels?: number }>;
  hlsVideo: string[];
  hlsAudio: string[];
  audioTrackSwitch?: boolean;
  textSubtitles?: boolean;
  imageSubtitles?: boolean;
};

export type PlaybackRequest = {
  versionId?: string;
  audioStreamId?: string;
  subtitleStreamId?: string;
  startMs?: number;
  profile?: DeviceProfile;
  profileName?: string;
  forceTranscode?: boolean;
  /**
   * A quality level (original, 1080p, 720p, 720p-low, 480p); left out, the server starts at the
   * person's default for this connection. The server keeps the admin's ceiling either way.
   */
  quality?: string;
};

export type Marker = { kind: string; startMs: number; endMs: number };
/** Seek thumbnails: sheets of cols × rows pictures, one every intervalMs; {n} in url is the sheet (from 0). */
export type Trickplay = { width: number; height: number; intervalMs: number; cols: number; rows: number; count: number; url: string };
export type PlaybackStart = {
  playId: string;
  sessionId?: string;
  method: "direct" | "remux" | "transcode";
  url: string;
  hls?: boolean;
  durationMs?: number;
  subtitle?: { id?: string; mode?: "vtt" | "embedded" | "burn"; url?: string };
  markers?: Marker[];
  trickplay?: Trickplay | null;
  /** The level the stream started at, after the ceiling. */
  quality?: string;
};

export type SubtitleStyle = { size: number; position: number; color: string; background: number; outline: boolean; font: string };
export type Prefs = {
  audioLanguage?: string;
  subtitleLanguage?: string;
  subtitleMode?: "off" | "forced" | "always";
  subtitleStyle?: SubtitleStyle | null;
  serverSubtitleStyle?: SubtitleStyle;
  hideSpoilers?: boolean;
  showMissingEpisodes?: boolean;
  /** Episodes in a row before "Are you still watching?" (0..20, default 3, 0 never asks). */
  stillWatchingAfter?: number;
  /** 5..60, default 10. */
  skipBackSeconds?: number;
  skipForwardSeconds?: number;
  /** Level ids; "" for none. */
  defaultQualityHome?: string;
  defaultQualityAway?: string;
  maxQualityHome?: string;
  maxQualityAway?: string;
  /** This connection counts as the home network. */
  homeNetwork?: boolean;
};

/** A watchlist entry: a library title (card), or one still waiting for the library. */
export type WatchlistEntry = {
  id: string;
  kind: string;
  title: string;
  itemId?: string;
  card?: Card;
  tmdbId?: number;
  year?: number;
  /** An absolute address, loaded without the sign-in. */
  posterUrl?: string;
  addedAt?: string;
  arrived?: boolean;
};

export type MissingEpisodes = {
  enabled: boolean;
  unavailable?: boolean;
  seasons?: { season: number; episodes?: { number: number; title?: string; airDate?: string }[] }[];
};

/**
 * Called when a call with a token is refused because an admin requires two-factor sign-in and
 * the account has none (403 2fa_setup_required); the app signs out of that token.
 */
export const twoFactor: { onSetupRequired: ((token: string) => void) | null } = { onSetupRequired: null };

export const TWO_FACTOR_SETUP_MESSAGE = "This account needs two-factor sign-in. Turn it on in Muncher's web app, then sign in again.";

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) {
    super(message);
  }
}

/** Waits at most ms; Chromium 63 has no AbortController, so a slow call is just abandoned. */
function withTimeout<T>(p: Promise<T>, ms: number): Promise<T> {
  return new Promise((resolve, reject) => {
    const t = setTimeout(() => reject(new ApiError(0, "timeout", "The server did not answer.")), ms);
    p.then((v) => { clearTimeout(t); resolve(v); }, (e) => { clearTimeout(t); reject(e); });
  });
}

/** One server and, after sign-in, one person's token. */
export class Muncher {
  /** server is the origin, e.g. "http://192.168.1.20:8080" (no trailing slash). */
  constructor(public readonly server: string, public readonly token: string | null = null) {}

  resolve(path: string): string {
    return /^https?:\/\//.test(path) ? path : this.server + path;
  }

  imageUrl(id?: string | null): string | null {
    return id ? this.resolve(`/api/v1/images/${id}`) : null;
  }

  private async send<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    if (this.token) headers.Authorization = `Bearer ${this.token}`;
    const res = await withTimeout(
      fetch(this.resolve(path), { method, headers, body: body === undefined ? undefined : JSON.stringify(body) }),
      20000,
    );
    const text = await res.text();
    if (!res.ok) {
      let code = `http_${res.status}`;
      let message = `HTTP ${res.status}`;
      try {
        const e = JSON.parse(text).error;
        if (e?.code) code = e.code;
        if (e?.message) message = e.message;
      } catch {
        // not JSON
      }
      if (res.status === 403 && code === "2fa_setup_required" && this.token) twoFactor.onSetupRequired?.(this.token);
      throw new ApiError(res.status, code, message);
    }
    return (text ? JSON.parse(text) : {}) as T;
  }

  systemInfo() {
    return this.send<{ name?: string; version?: string; mode?: string }>("GET", "/api/v1/system/info");
  }
  startDeviceSignIn(device: DeviceInfo) {
    return this.send<DeviceCode>("POST", "/api/v1/auth/device/start", { device });
  }
  /** Null while the code is not approved yet. */
  async pollDeviceSignIn(deviceCode: string): Promise<SignedIn | null> {
    try {
      return await this.send<SignedIn>("POST", "/api/v1/auth/device/poll", { deviceCode });
    } catch (e) {
      if (e instanceof ApiError && (e.code === "authorization_pending" || e.code === "slow_down")) return null;
      throw e;
    }
  }
  /** code: the second factor (authenticator or recovery code) for accounts with two-factor sign-in. */
  signIn(username: string, password: string, device: DeviceInfo, code?: string) {
    return this.send<SignedIn>("POST", "/api/v1/auth/login", { username, password, code: code || undefined, useCookie: false, device });
  }
  signOut() {
    return this.send<unknown>("POST", "/api/v1/auth/logout");
  }
  prefs() {
    return this.send<Prefs>("GET", "/api/v1/me/prefs");
  }
  libraries() {
    return this.send<Library[]>("GET", "/api/v1/libraries");
  }
  home() {
    return this.send<{ continueWatching?: Card[]; recentlyAdded?: Card[] }>("GET", "/api/v1/home");
  }
  /** reverse lists oldest, Z or lowest first. */
  libraryItems(id: string, sort = "added", offset = 0, limit = 100, reverse = false) {
    return this.send<{ total: number; items: Card[] }>(
      "GET",
      `/api/v1/libraries/${id}/items?sort=${sort}&offset=${offset}&limit=${limit}${reverse ? "&reverse=true" : ""}`,
    );
  }
  /** Header details (logo, tagline, story, genres, scores) of up to 100 titles in one call. */
  summaries(ids: string[]) {
    return this.send<Summary[]>("GET", `/api/v1/items/summaries?ids=${ids.map(encodeURIComponent).join(",")}`);
  }
  /**
   * Titles, episodes and people whose names or stories match; with a library, only that
   * library's own titles (no episodes, no people).
   */
  search(q: string, libraryId?: string, limit = 60) {
    const lib = libraryId ? `&library=${encodeURIComponent(libraryId)}` : "";
    return this.send<SearchResult>("GET", `/api/v1/search?q=${encodeURIComponent(q)}&limit=${limit}${lib}`);
  }
  /** A person and the titles they appear in. */
  person(id: string) {
    return this.send<Person>("GET", `/api/v1/people/${encodeURIComponent(id)}`);
  }
  item(id: string) {
    return this.send<ItemDetail>("GET", `/api/v1/items/${id}`);
  }
  setPlayed(id: string, played: boolean) {
    return this.send<unknown>("POST", `/api/v1/items/${id}/played`, { played });
  }
  setFavorite(id: string, favorite: boolean) {
    return this.send<{ favorite?: boolean }>("POST", `/api/v1/items/${id}/favorite`, { favorite });
  }
  /** Hides a movie or show (for an episode, its show) from Continue watching, or shows it again. */
  setContinueHidden(id: string, hidden: boolean) {
    return this.send<{ hidden?: boolean; itemId?: string }>("PUT", `/api/v1/items/${id}/continue-hidden`, { hidden });
  }
  /** Thumbs up (1), down (-1) or neither (0) for a movie, show or episode. */
  setRating(id: string, rating: -1 | 0 | 1) {
    return this.send<{ rating?: number }>("PUT", `/api/v1/items/${id}/rating`, { rating });
  }
  setWatchlist(id: string, watchlist: boolean) {
    return this.send<{ watchlist?: boolean }>("PUT", `/api/v1/items/${id}/watchlist`, { watchlist });
  }
  watchlist() {
    return this.send<{ items?: WatchlistEntry[] }>("GET", "/api/v1/watchlist");
  }
  /** Aired episodes of a show or season that the library lacks. */
  missingEpisodes(id: string) {
    return this.send<MissingEpisodes>("GET", `/api/v1/items/${id}/missing-episodes`);
  }
  children(id: string) {
    return this.send<Card[]>("GET", `/api/v1/items/${id}/children`);
  }
  startPlayback(itemId: string, req: PlaybackRequest) {
    return this.send<PlaybackStart>("POST", `/api/v1/items/${itemId}/playback`, req);
  }
  reportProgress(itemId: string, positionMs: number, durationMs?: number) {
    return this.send<unknown>("POST", `/api/v1/items/${itemId}/progress`, {
      positionMs: Math.round(positionMs),
      durationMs: durationMs === undefined ? undefined : Math.round(durationMs),
    });
  }
  stopPlayback(playId: string, sessionId: string | undefined, positionMs: number) {
    return this.send<unknown>("POST", "/api/v1/playback/stop", { playId, sessionId, positionMs: Math.round(positionMs) });
  }
  /** Text the server sends as it is, such as a WebVTT subtitle. */
  async text(path: string): Promise<string> {
    const res = await withTimeout(fetch(this.resolve(path), { headers: this.token ? { Authorization: `Bearer ${this.token}` } : {} }), 20000);
    if (!res.ok) throw new ApiError(res.status, `http_${res.status}`, `HTTP ${res.status}`);
    return res.text();
  }
}

/** Turns what someone typed into a server origin: adds http:// and drops any path. */
export function parseServer(typed: string): string | null {
  const t = typed.trim();
  if (!t) return null;
  const m = /^(https?:\/\/)?([^/\s?#]+)/i.exec(t);
  if (!m || !m[2] || m[2].startsWith(":")) return null;
  return `${(m[1] || "http://").toLowerCase()}${m[2]}`;
}
