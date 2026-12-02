import { useSyncExternalStore } from "react";
import { api, imageUrl, type Track } from "./api";
import { t } from "./i18n";

// The music player: one <audio> element for the whole app, a queue, and the
// controls the bar, the pages and the system (lock screen, media keys) use.
// Files the browser can play are streamed as they are; others (ALAC, WMA,
// FLAC in older Safari …) are converted to MP3 by the server, which starts a
// new conversion when you seek.

export type Repeat = "off" | "all" | "one";

export type MusicState = {
  queue: Track[];
  index: number; // -1: nothing loaded
  playing: boolean;
  positionMs: number;
  durationMs: number;
  shuffle: boolean;
  repeat: Repeat;
  volume: number;
  buffering: boolean;
  converted: boolean; // the current track is converted by the server
  error: string;
};

const empty: MusicState = {
  queue: [],
  index: -1,
  playing: false,
  positionMs: 0,
  durationMs: 0,
  shuffle: false,
  repeat: "off",
  volume: 1,
  buffering: false,
  converted: false,
  error: "",
};

let state: MusicState = empty;
let storageKey = "";
const listeners = new Set<() => void>();

function set(patch: Partial<MusicState>) {
  state = { ...state, ...patch };
  listeners.forEach((l) => l());
  persist();
}

export function useMusic(): MusicState {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => state,
  );
}

export const current = (s: MusicState = state): Track | undefined => s.queue[s.index];

// ── persistence: the queue survives a reload (paused) ────────────────────

let persistTimer: number | undefined;
function persist() {
  if (!storageKey) return;
  window.clearTimeout(persistTimer);
  persistTimer = window.setTimeout(() => {
    try {
      const { queue, index, positionMs, shuffle, repeat, volume } = state;
      localStorage.setItem(storageKey, JSON.stringify({ queue: queue.slice(0, 1000), index, positionMs, shuffle, repeat, volume }));
    } catch {
      // storage full or blocked: the queue just won't survive a reload
    }
  }, 500);
}

/** Loads the signed-in user's queue. Each person on a shared browser has their own. */
export function initMusic(userId: string) {
  const key = `muncher.music.${userId}`;
  if (key === storageKey) return;
  stopAudio();
  storageKey = key;
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? "null");
    if (saved && Array.isArray(saved.queue)) {
      state = { ...empty, ...saved, playing: false, buffering: false, error: "", converted: false };
      state.index = Math.min(state.index, state.queue.length - 1);
      audio.volume = state.volume;
      listeners.forEach((l) => l());
      return;
    }
  } catch {
    // a broken entry: start empty
  }
  state = empty;
  listeners.forEach((l) => l());
}

/** Forgets the queue (signing out). */
export function resetMusic() {
  stopAudio();
  if (storageKey) localStorage.removeItem(storageKey);
  storageKey = "";
  state = empty;
  listeners.forEach((l) => l());
}

// ── the audio element ────────────────────────────────────────────────────

const audio = new Audio();
audio.preload = "auto";
let offsetMs = 0; // where a converted stream starts in the track
let loadedId = ""; // the track whose source is set
let furthestMs = 0; // how far the current track got, for play counts
let triedDirect = false;

function mimeOf(t: Track): string {
  const c = (t.codec ?? "").toLowerCase();
  const box = (t.container ?? "").toLowerCase();
  switch (true) {
    case c === "mp3":
      return "audio/mpeg";
    case c === "flac":
      return "audio/flac";
    case c === "aac":
      return box === "aac" ? "audio/aac" : 'audio/mp4; codecs="mp4a.40.2"';
    case c === "alac":
      return 'audio/mp4; codecs="alac"';
    case c === "opus":
      return box === "ogg" ? 'audio/ogg; codecs="opus"' : 'audio/webm; codecs="opus"';
    case c === "vorbis":
      return box === "ogg" ? 'audio/ogg; codecs="vorbis"' : 'audio/webm; codecs="vorbis"';
    case c.startsWith("pcm_"):
      return box === "wav" ? "audio/wav" : "";
  }
  return "";
}

/** Whether the browser plays the file as it is. */
export function playsDirectly(t: Track): boolean {
  const m = mimeOf(t);
  return !!m && audio.canPlayType(m) !== "";
}

function setSource(t: Track, startMs: number, direct: boolean) {
  triedDirect = direct;
  if (direct) {
    offsetMs = 0;
    audio.src = `/api/v1/files/${encodeURIComponent(t.fileId!)}/stream`;
    if (startMs > 0) {
      const seek = () => {
        audio.currentTime = startMs / 1000;
        audio.removeEventListener("loadedmetadata", seek);
      };
      audio.addEventListener("loadedmetadata", seek);
    }
  } else {
    offsetMs = startMs;
    audio.src = `/api/v1/files/${encodeURIComponent(t.fileId!)}/audio?format=mp3&bitrate=256&startMs=${Math.round(startMs)}`;
  }
  loadedId = t.id;
  set({ converted: !direct });
}

function startTrack(index: number, startMs = 0, play = true) {
  const track = state.queue[index];
  if (!track) return;
  furthestMs = startMs;
  set({ index, positionMs: startMs, durationMs: track.runtimeMs ?? 0, error: "", buffering: play });
  if (!track.fileId) {
    set({ error: t("{title} is not available right now.", { title: track.title }), playing: false, buffering: false });
    return;
  }
  setSource(track, startMs, playsDirectly(track));
  updateSession(track);
  if (play) void playAudio();
}

async function playAudio() {
  window.dispatchEvent(new CustomEvent("muncher:audio", { detail: "music" }));
  musicSession();
  try {
    await audio.play();
  } catch (e) {
    // Autoplay rules: the browser wants a click first.
    if ((e as DOMException).name === "NotAllowedError") set({ playing: false, buffering: false });
  }
}

function stopAudio() {
  reportListened();
  audio.pause();
  audio.removeAttribute("src");
  audio.load();
  loadedId = "";
}

function reportListened() {
  const t = current();
  if (!t || loadedId !== t.id || furthestMs <= 0) return;
  const pos = Math.round(furthestMs);
  furthestMs = 0;
  void api.post(`/api/v1/items/${t.id}/listened`, { positionMs: pos, durationMs: t.runtimeMs ?? 0 }).catch(() => undefined);
}

audio.addEventListener("timeupdate", () => {
  const pos = offsetMs + audio.currentTime * 1000;
  furthestMs = Math.max(furthestMs, pos);
  if (Math.abs(pos - state.positionMs) >= 250) set({ positionMs: pos });
});
audio.addEventListener("durationchange", () => {
  // Converted streams have no known length; keep the catalogue's.
  if (!state.converted && isFinite(audio.duration) && audio.duration > 0) set({ durationMs: audio.duration * 1000 });
});
audio.addEventListener("playing", () => set({ playing: true, buffering: false }));
audio.addEventListener("pause", () => set({ playing: false }));
audio.addEventListener("waiting", () => set({ buffering: true }));
audio.addEventListener("ended", () => {
  reportListened();
  if (state.repeat === "one") return startTrack(state.index);
  advance(1, true);
});
audio.addEventListener("error", () => {
  const track = current();
  if (!track || !loadedId) return;
  if (triedDirect) {
    // The browser could not play it after all: let the server convert it.
    setSource(track, state.positionMs, false);
    void playAudio();
    return;
  }
  set({ error: t("Could not play {title}.", { title: track.title }), playing: false, buffering: false });
});

function advance(step: number, auto = false) {
  const n = state.queue.length;
  if (n === 0) return;
  let next = state.index + step;
  if (next >= n || next < 0) {
    if (state.repeat === "all" || !auto) next = (next + n) % n;
    else {
      // The end of the queue: stop at the start of the last track.
      set({ playing: false, positionMs: 0 });
      return;
    }
  }
  startTrack(next);
}

// ── controls ─────────────────────────────────────────────────────────────

function shuffled<T>(list: T[]): T[] {
  const a = [...list];
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [a[i], a[j]] = [a[j], a[i]];
  }
  return a;
}

/** Plays a list from one of its tracks; it becomes the queue. */
export function playTracks(tracks: Track[], start = 0, shuffle = false) {
  const playable = tracks.filter((t) => t.fileId);
  if (playable.length === 0) return;
  reportListened();
  let queue = playable;
  let index = Math.max(0, playable.indexOf(tracks[start]));
  if (shuffle) {
    queue = shuffled(playable);
    index = 0;
  }
  set({ queue, index, shuffle });
  startTrack(index);
}

/** Puts tracks right after the one playing. */
export function playNext(tracks: Track[]) {
  if (state.index < 0) return playTracks(tracks);
  const q = [...state.queue];
  q.splice(state.index + 1, 0, ...tracks.filter((t) => t.fileId));
  set({ queue: q });
}

/** Adds tracks at the end of the queue. */
export function addToQueue(tracks: Track[]) {
  if (state.index < 0) return playTracks(tracks);
  set({ queue: [...state.queue, ...tracks.filter((t) => t.fileId)] });
}

export function toggle() {
  const t = current();
  if (!t) return;
  if (loadedId !== t.id) return startTrack(state.index, state.positionMs);
  if (audio.paused) void playAudio();
  else audio.pause();
}

export function pauseMusic() {
  if (!audio.paused) audio.pause();
}

export function next() {
  advance(1);
}

export function previous() {
  // Early in a track goes back a track; later, to its start.
  if (state.positionMs > 3000 || state.index === 0) return seek(0);
  reportListened();
  advance(-1);
}

export function seek(ms: number) {
  const t = current();
  if (!t) return;
  ms = Math.max(0, Math.min(ms, state.durationMs || ms));
  if (loadedId !== t.id) return startTrack(state.index, ms, false);
  if (state.converted) {
    setSource(t, ms, false);
    if (state.playing) void playAudio();
  } else {
    audio.currentTime = ms / 1000;
  }
  set({ positionMs: ms });
}

export function jump(index: number) {
  if (index === state.index) return toggle();
  reportListened();
  startTrack(index);
}

export function removeAt(index: number) {
  const q = [...state.queue];
  q.splice(index, 1);
  if (index === state.index) {
    const was = state.playing;
    stopAudio();
    const i = Math.min(index, q.length - 1);
    set({ queue: q, index: i, playing: false, positionMs: 0 });
    if (i >= 0) startTrack(i, 0, was);
    return;
  }
  set({ queue: q, index: index < state.index ? state.index - 1 : state.index });
}

export function clearQueue() {
  stopAudio();
  set({ queue: [], index: -1, playing: false, positionMs: 0, durationMs: 0, error: "" });
  if ("mediaSession" in navigator) navigator.mediaSession.metadata = null;
}

export function setShuffle(on: boolean) {
  if (on && state.index >= 0) {
    // The rest of the queue in a random order; what has played stays.
    const head = state.queue.slice(0, state.index + 1);
    set({ queue: [...head, ...shuffled(state.queue.slice(state.index + 1))], shuffle: true });
  } else set({ shuffle: on });
}

export function cycleRepeat() {
  set({ repeat: state.repeat === "off" ? "all" : state.repeat === "all" ? "one" : "off" });
}

export function setVolume(v: number) {
  audio.volume = Math.max(0, Math.min(1, v));
  set({ volume: audio.volume });
}

/** Updates a track's favourite mark everywhere in the queue. */
export function markFavorite(id: string, favorite: boolean) {
  if (state.queue.some((t) => t.id === id)) set({ queue: state.queue.map((t) => (t.id === id ? { ...t, favorite } : t)) });
}

// ── the system's media controls ──────────────────────────────────────────

function updateSession(t: Track) {
  if (!("mediaSession" in navigator)) return;
  navigator.mediaSession.metadata = new MediaMetadata({
    title: t.title,
    artist: t.artists.join(", ") || t.artistName,
    album: t.albumTitle,
    artwork: t.posterId ? [{ src: new URL(imageUrl(t.posterId), location.href).href }] : [],
  });
}

// An audiobook starting pauses the music.
window.addEventListener("muncher:audio", (e) => {
  if ((e as CustomEvent).detail !== "music" && !audio.paused) audio.pause();
});

/** Points the system's media controls at the music player. */
function musicSession() {
  if (!("mediaSession" in navigator)) return;
  const ms = navigator.mediaSession;
  const handlers: [MediaSessionAction, MediaSessionActionHandler][] = [
    ["play", () => toggle()],
    ["pause", () => pauseMusic()],
    ["nexttrack", () => next()],
    ["previoustrack", () => previous()],
    ["seekto", (d) => d.seekTime !== undefined && seek(d.seekTime * 1000)],
  ];
  for (const [action, h] of handlers) {
    try {
      ms.setActionHandler(action, h);
    } catch {
      // not supported by this browser
    }
  }
  // An audiobook's 30-second skips do not apply to songs.
  for (const action of ["seekbackward", "seekforward"] as MediaSessionAction[]) {
    try {
      ms.setActionHandler(action, null);
    } catch {
      // not supported by this browser
    }
  }
}
