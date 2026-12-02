import { useSyncExternalStore } from "react";
import { api, imageUrl, type Audiobook } from "./api";
import { t } from "./i18n";

// The audiobook player: a book is one timeline over its files ("parts"),
// with chapters, a playing speed, a sleep timer and a place kept on the
// server, so listening goes on where it stopped on any device. Parts the
// browser cannot play as they are are converted by the server.
// The music player and this one pause each other.

export type BookMeta = Audiobook & { author: string; posterId?: string };

export type BookState = {
  book: BookMeta | null;
  playing: boolean;
  buffering: boolean;
  positionMs: number;
  rate: number;
  sleep: null | { at: number } | "chapter"; // a time (epoch ms) or the end of the chapter
  converted: boolean;
  error: string;
};

const empty: BookState = { book: null, playing: false, buffering: false, positionMs: 0, rate: 1, sleep: null, converted: false, error: "" };
let state: BookState = empty;
let storageKey = "";
const listeners = new Set<() => void>();

function set(patch: Partial<BookState>) {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
  if (storageKey && state.book) localStorage.setItem(storageKey, JSON.stringify({ id: state.book.id, rate: state.rate }));
}

export function useBook(): BookState {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => state,
  );
}

const audio = new Audio();
audio.preload = "auto";
let part = -1; // the loaded part
let offsetMs = 0; // where a converted stream starts in its part
let lastSaved = 0;

// The music player announces itself; a book pauses for it (and the other way round).
window.addEventListener("muncher:audio", (e) => {
  if ((e as CustomEvent).detail !== "book" && !audio.paused) audio.pause();
});

function mimeOf(codec: string, container: string): string {
  switch (codec) {
    case "mp3":
      return "audio/mpeg";
    case "aac":
      return container === "aac" ? "audio/aac" : 'audio/mp4; codecs="mp4a.40.2"';
    case "flac":
      return "audio/flac";
    case "opus":
      return container === "ogg" ? 'audio/ogg; codecs="opus"' : 'audio/webm; codecs="opus"';
    case "vorbis":
      return 'audio/ogg; codecs="vorbis"';
  }
  return "";
}

/** The part a book position falls in. */
function partAt(b: BookMeta, ms: number): number {
  for (let i = b.parts.length - 1; i >= 0; i--) if (ms >= b.parts[i].startMs) return i;
  return 0;
}

/** The chapter a book position falls in. */
export function chapterAt(b: BookMeta, ms: number): number {
  for (let i = b.chapters.length - 1; i >= 0; i--) if (ms >= b.chapters[i].startMs) return i;
  return 0;
}

function load(ms: number, play: boolean) {
  const b = state.book;
  if (!b || b.parts.length === 0) return;
  ms = Math.max(0, Math.min(ms, b.durationMs - 500));
  const i = partAt(b, ms);
  const p = b.parts[i];
  const inPart = ms - p.startMs;
  const m = mimeOf(p.codec, p.container);
  const direct = !!m && audio.canPlayType(m) !== "";
  part = i;
  if (direct) {
    offsetMs = 0;
    audio.src = `/api/v1/files/${encodeURIComponent(p.fileId)}/stream`;
    const seekTo = () => {
      audio.currentTime = inPart / 1000;
      audio.playbackRate = state.rate;
      audio.removeEventListener("loadedmetadata", seekTo);
    };
    audio.addEventListener("loadedmetadata", seekTo);
  } else {
    offsetMs = inPart;
    audio.src = `/api/v1/files/${encodeURIComponent(p.fileId)}/audio?format=mp3&bitrate=128&startMs=${Math.round(inPart)}`;
    audio.addEventListener("loadedmetadata", () => (audio.playbackRate = state.rate), { once: true });
  }
  set({ positionMs: ms, converted: !direct, error: "", buffering: play });
  if (play) void start();
}

async function start() {
  window.dispatchEvent(new CustomEvent("muncher:audio", { detail: "book" }));
  try {
    await audio.play();
  } catch (e) {
    if ((e as DOMException).name === "NotAllowedError") set({ playing: false, buffering: false });
  }
}

/** Saves the place on the server (every 15 seconds while playing, and on pause). */
function save(force = false) {
  const b = state.book;
  if (!b) return;
  const now = Date.now();
  if (!force && now - lastSaved < 15000) return;
  lastSaved = now;
  void api.post(`/api/v1/items/${b.id}/progress`, { positionMs: Math.round(state.positionMs), durationMs: b.durationMs }).catch(() => undefined);
}

audio.addEventListener("timeupdate", () => {
  const b = state.book;
  if (!b || part < 0) return;
  const pos = b.parts[part].startMs + offsetMs + audio.currentTime * 1000;
  if (Math.abs(pos - state.positionMs) >= 250) set({ positionMs: pos });
  if (!audio.paused) save();
  // The sleep timer.
  const sl = state.sleep;
  if (sl === "chapter") {
    const c = chapterAt(b, pos);
    const next = b.chapters[c + 1]?.startMs ?? b.durationMs;
    if (pos >= next - 300) {
      audio.pause();
      set({ sleep: null });
    }
  } else if (sl && Date.now() >= sl.at) {
    audio.pause();
    set({ sleep: null });
  }
});
audio.addEventListener("playing", () => set({ playing: true, buffering: false }));
audio.addEventListener("pause", () => {
  set({ playing: false });
  save(true);
});
audio.addEventListener("waiting", () => set({ buffering: true }));
audio.addEventListener("ended", () => {
  const b = state.book;
  if (!b) return;
  if (part + 1 < b.parts.length) return load(b.parts[part + 1].startMs, true);
  set({ positionMs: b.durationMs, playing: false });
  save(true); // the end: the server marks it finished
});
audio.addEventListener("error", () => {
  const b = state.book;
  if (!b || part < 0 || !audio.src) return;
  if (!state.converted) {
    // The browser could not play it after all: let the server convert it.
    const p = b.parts[part];
    offsetMs = state.positionMs - p.startMs;
    audio.src = `/api/v1/files/${encodeURIComponent(p.fileId)}/audio?format=mp3&bitrate=128&startMs=${Math.round(offsetMs)}`;
    set({ converted: true });
    void start();
    return;
  }
  set({ error: t("This part could not be played."), playing: false, buffering: false });
});

// ── controls ─────────────────────────────────────────────────────────────

/** Opens a book in the player and plays from where the user was (or startMs). */
export async function playBook(id: string, author: string, posterId?: string, startMs?: number) {
  const a = await api.get<Audiobook>(`/api/v1/items/${id}/audiobook`);
  if (state.book && state.book.id !== id) save(true);
  set({ book: { ...a, author, posterId }, sleep: null });
  updateSession();
  const from = startMs ?? (a.finished ? 0 : a.positionMs);
  load(from, true);
}

export function toggleBook() {
  if (!state.book) return;
  if (part < 0) return load(state.positionMs, true);
  if (audio.paused) void start();
  else audio.pause();
}

export function seekBook(ms: number) {
  const b = state.book;
  if (!b) return;
  ms = Math.max(0, Math.min(ms, b.durationMs - 500));
  const i = partAt(b, ms);
  if (i === part && !state.converted && part >= 0) {
    audio.currentTime = (ms - b.parts[i].startMs) / 1000;
    set({ positionMs: ms });
  } else load(ms, state.playing);
}

export function skipBook(deltaMs: number) {
  seekBook(state.positionMs + deltaMs);
}

export function chapterStep(step: number) {
  const b = state.book;
  if (!b) return;
  const c = chapterAt(b, state.positionMs);
  // Back within the first seconds of a chapter goes to the one before.
  const target = step < 0 && state.positionMs - b.chapters[c].startMs > 3000 ? c : c + step;
  const ch = b.chapters[Math.max(0, Math.min(target, b.chapters.length - 1))];
  if (ch) seekBook(ch.startMs);
}

export function setRate(rate: number) {
  audio.playbackRate = rate;
  set({ rate });
}

export function setSleep(minutes: number | "chapter" | null) {
  set({ sleep: minutes === null ? null : minutes === "chapter" ? "chapter" : { at: Date.now() + minutes * 60000 } });
}

export function closeBook() {
  save(true);
  audio.pause();
  audio.removeAttribute("src");
  audio.load();
  part = -1;
  if (storageKey) localStorage.removeItem(storageKey);
  state = { ...empty, rate: state.rate };
  listeners.forEach((l) => l());
}

/** Shows the user's last book again after a reload (paused). */
export async function initBook(userId: string) {
  const key = `muncher.book.${userId}`;
  if (key === storageKey) return;
  storageKey = key;
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? "null");
    if (!saved?.id) return;
    const a = await api.get<Audiobook>(`/api/v1/items/${saved.id}/audiobook`);
    const d = await api.get<{ crew?: { name: string; role: string }[]; posterId?: string }>(`/api/v1/items/${saved.id}`);
    const author = (d.crew ?? []).filter((c) => c.role === "author").map((c) => c.name).join(", ");
    state = { ...empty, book: { ...a, author, posterId: d.posterId }, positionMs: a.positionMs, rate: saved.rate ?? 1 };
    listeners.forEach((l) => l());
    updateSession();
  } catch {
    localStorage.removeItem(key);
  }
}

export function resetBook() {
  closeBook();
  storageKey = "";
}

function updateSession() {
  const b = state.book;
  if (!b || !("mediaSession" in navigator)) return;
  navigator.mediaSession.metadata = new MediaMetadata({
    title: b.title,
    artist: b.author,
    album: t("Audiobook"),
    artwork: b.posterId ? [{ src: new URL(imageUrl(b.posterId), location.href).href }] : [],
  });
  const ms = navigator.mediaSession;
  const handlers: [MediaSessionAction, MediaSessionActionHandler][] = [
    ["play", () => toggleBook()],
    ["pause", () => audio.pause()],
    ["seekbackward", () => skipBook(-30000)],
    ["seekforward", () => skipBook(30000)],
    ["previoustrack", () => chapterStep(-1)],
    ["nexttrack", () => chapterStep(1)],
    ["seekto", (d) => d.seekTime !== undefined && seekBook(d.seekTime * 1000)],
  ];
  for (const [action, h] of handlers) {
    try {
      ms.setActionHandler(action, h);
    } catch {
      // not supported by this browser
    }
  }
}
