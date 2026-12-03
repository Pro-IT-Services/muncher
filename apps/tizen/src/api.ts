// Muncher's own API (/api/v1, internal/api/openapi.yaml): the parts the TV app uses. Fields the
// app does not need are left out; the server may send more.

export type User = { id: string; username: string; displayName?: string; role?: string };
export type SignedIn = { token: string; user?: User; deviceId?: string };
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
};

export type Stream = {
  id: string;
  index?: number;
  kind: string;
  codec?: string;
  language?: string;
  title?: string;
  default?: boolean;
  forced?: boolean;
  external?: boolean;
  channels?: number;
};

export type Version = {
  id: string;
  width?: number;
  hdrFormat?: string;
  audioCodec?: string;
  files?: { id: string; streams?: Stream[] }[];
};

export type ItemDetail = {
  id: string;
  kind: string;
  title?: string;
  year?: number;
  indexNumber?: number;
  parentIndexNumber?: number;
  runtimeMs?: number;
  overview?: string;
  contentRating?: string;
  backdropId?: string;
  stillId?: string;
  posterId?: string;
  genres?: string[];
  cast?: { name: string; character?: string }[];
  userData?: { played?: boolean; positionMs?: number };
  children?: Card[];
  nextUp?: Card;
  versions?: Version[];
};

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
};

export type Marker = { kind: string; startMs: number; endMs: number };
export type PlaybackStart = {
  playId: string;
  sessionId?: string;
  method: "direct" | "remux" | "transcode";
  url: string;
  hls?: boolean;
  durationMs?: number;
  subtitle?: { id?: string; mode?: "vtt" | "embedded" | "burn"; url?: string };
  markers?: Marker[];
};

export type SubtitleStyle = { size: number; position: number; color: string; background: number; outline: boolean; font: string };
export type Prefs = {
  audioLanguage?: string;
  subtitleLanguage?: string;
  subtitleMode?: "off" | "forced" | "always";
  subtitleStyle?: SubtitleStyle | null;
  serverSubtitleStyle?: SubtitleStyle;
};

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
  signIn(username: string, password: string, device: DeviceInfo) {
    return this.send<SignedIn>("POST", "/api/v1/auth/login", { username, password, useCookie: false, device });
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
  libraryItems(id: string, sort = "added", offset = 0, limit = 100) {
    return this.send<{ total: number; items: Card[] }>("GET", `/api/v1/libraries/${id}/items?sort=${sort}&offset=${offset}&limit=${limit}`);
  }
  item(id: string) {
    return this.send<ItemDetail>("GET", `/api/v1/items/${id}`);
  }
  children(id: string) {
    return this.send<Card[]>("GET", `/api/v1/items/${id}/children`);
  }
  startPlayback(itemId: string, req: PlaybackRequest) {
    return this.send<PlaybackStart>("POST", `/api/v1/items/${itemId}/playback`, req);
  }
  reportProgress(itemId: string, positionMs: number, durationMs?: number) {
    return this.send<unknown>("POST", `/api/v1/items/${itemId}/progress`, { positionMs: Math.round(positionMs), durationMs });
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
