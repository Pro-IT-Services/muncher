import { useSyncExternalStore } from "react";
import { api, imageUrl, type Track } from "./api";
import { t } from "./i18n";

// The music player: two <audio> elements for the whole app (the second one
// holds the next song, loaded ahead, so the switch has no gap), a queue, and
// the controls the bar, the pages and the system (lock screen, media keys)
// use. Files the browser can play are streamed as they are; others (ALAC,
// WMA, FLAC in older Safari …) are converted to MP3 by the server, which
// starts a new conversion when you seek.
//
// Loudness: the song's ReplayGain (from its tags) is applied by the browser,
// or, for a converted stream, by the server when asked. See replayGainDb.

export type Repeat = "off" | "all" | "one";

/** Which ReplayGain a person wants: none, each song's own, its album's, or the album's when an album plays in order. */
export type GainMode = "off" | "track" | "album" | "auto";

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
  // Per person (kept on the server with their preferences, see syncPrefs).
  gainMode: GainMode;
  fallbackDb: number; // level for songs without ReplayGain tags
  gapless: boolean; // load the next song ahead and switch without a gap
};

/** The level for songs without tags is only ever an attenuation: nothing is boosted without a known peak. */
export const FALLBACK_RANGE = { min: -20, max: 0 };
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
  gainMode: "auto",
  fallbackDb: -6,
  gapless: true,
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

const GAIN_MODES: GainMode[] = ["off", "track", "album", "auto"];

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
  void syncPrefs(key);
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? "null");
    if (saved && Array.isArray(saved.queue)) {
      // The sound settings come from the server, never from this entry.
      state = { ...empty, ...saved, gainMode: empty.gainMode, fallbackDb: empty.fallbackDb, gapless: empty.gapless, playing: false, buffering: false, error: "", converted: false };
      state.index = Math.min(state.index, state.queue.length - 1);
      // Anything a stored entry holds is checked: it is only text in local storage.
      if (typeof state.volume !== "number" || !isFinite(state.volume)) state.volume = empty.volume;
      state.volume = Math.max(0, Math.min(1, state.volume));
      applyVolume();
      listeners.forEach((l) => l());
      return;
    }
  } catch {
    // a broken entry: start empty
  }
  state = empty;
  listeners.forEach((l) => l());
}

// ── sound settings: kept with the person's preferences on the server ─────

type SoundPrefs = { replayGainMode: GainMode; untaggedGainDb: number; gapless: boolean };

const clampDb = (db: number) => Math.max(FALLBACK_RANGE.min, Math.min(FALLBACK_RANGE.max, Math.round(db)));

/**
 * Loads the settings from the server. Before a person has saved any, values
 * an older version kept in this browser's queue entry are saved to the
 * server once and removed from the entry.
 */
async function syncPrefs(key: string) {
  try {
    const server = await api.get<SoundPrefs & { musicSettingsSaved?: boolean }>("/api/v1/me/prefs");
    if (key !== storageKey) return;
    let next: SoundPrefs = { replayGainMode: server.replayGainMode, untaggedGainDb: server.untaggedGainDb, gapless: server.gapless };
    let old: Record<string, unknown> | null = null;
    try {
      const entry = JSON.parse(localStorage.getItem(key) ?? "null");
      if (entry && typeof entry === "object") old = entry;
    } catch {
      // a broken entry: nothing to move
    }
    const hasOld = !!old && ("gainMode" in old || "fallbackDb" in old || "gapless" in old);
    if (!server.musicSettingsSaved && old && hasOld) {
      // Only text in local storage: checked like anything else.
      if (GAIN_MODES.includes(old.gainMode as GainMode)) next.replayGainMode = old.gainMode as GainMode;
      if (typeof old.fallbackDb === "number" && isFinite(old.fallbackDb)) next.untaggedGainDb = clampDb(old.fallbackDb);
      if (typeof old.gapless === "boolean") next.gapless = old.gapless;
      await savePrefs(next);
    }
    if (hasOld && old) {
      delete old.gainMode;
      delete old.fallbackDb;
      delete old.gapless;
      localStorage.setItem(key, JSON.stringify(old));
    }
    if (key !== storageKey) return;
    const wasGapless = state.gapless;
    state = { ...state, gainMode: next.replayGainMode, fallbackDb: next.untaggedGainDb, gapless: next.gapless };
    listeners.forEach((l) => l());
    refreshGain();
    if (state.gapless && !wasGapless) maybeLoadAhead();
    else if (!state.gapless) discardAhead();
  } catch {
    // offline or signed out: the defaults hold until the next load
  }
}

/** Saves settings on top of the stored preferences (the rest is kept). */
async function savePrefs(p: SoundPrefs) {
  const all = await api.get<Record<string, unknown>>("/api/v1/me/prefs");
  await api.put("/api/v1/me/prefs", { ...all, ...p });
}

let saveTimer: number | undefined;
function saveSoon() {
  window.clearTimeout(saveTimer);
  saveTimer = window.setTimeout(() => {
    savePrefs({ replayGainMode: state.gainMode, untaggedGainDb: state.fallbackDb, gapless: state.gapless }).catch(() => {
      // not saved: the setting holds until the page is reloaded
    });
  }, 400);
}

/** Forgets the queue (signing out). */
export function resetMusic() {
  stopAudio();
  if (storageKey) localStorage.removeItem(storageKey);
  storageKey = "";
  state = empty;
  listeners.forEach((l) => l());
}

// ── loudness ─────────────────────────────────────────────────────────────

const MAX_GAIN_DB = 30;

/**
 * The gain in dB to play a song at. ReplayGain's own value for the song (or
 * its album, per the person's choice), kept low enough that the song's peak
 * does not clip, with a pre-amp of 0 dB. A boost needs a known peak: without
 * one nothing is boosted. Songs without tags play at fallbackDb. Mode "auto"
 * means album gain when the song sits in a run of its album in the queue, in
 * order, and track gain otherwise.
 */
export function replayGainDb(tr: Track, mode: GainMode, albumInOrder: boolean, fallbackDb: number): number {
  if (mode === "off") return 0;
  const rg = tr.replayGain;
  const useAlbum = mode === "album" || (mode === "auto" && albumInOrder);
  const gain = useAlbum ? (rg?.albumGain ?? rg?.trackGain) : (rg?.trackGain ?? rg?.albumGain);
  if (gain === undefined || !isFinite(gain)) return Math.max(-MAX_GAIN_DB, Math.min(MAX_GAIN_DB, fallbackDb));
  const peak = useAlbum ? (rg?.albumPeak ?? rg?.trackPeak) : (rg?.trackPeak ?? rg?.albumPeak);
  let db = gain;
  if (peak !== undefined && peak > 0) db = Math.min(db, -20 * Math.log10(peak)); // peak × gain stays at or below full scale
  else if (db > 0) db = 0;
  return Math.max(-MAX_GAIN_DB, Math.min(MAX_GAIN_DB, db));
}

/** Whether the song at a queue index plays in an album's order (the queue is not shuffled and a neighbour is from the same album). */
function inAlbumRun(i: number): boolean {
  const q = state.queue;
  if (state.shuffle || !q[i]) return false;
  return (i > 0 && q[i - 1].albumId === q[i].albumId) || (i + 1 < q.length && q[i + 1].albumId === q[i].albumId);
}

// ── the audio elements ───────────────────────────────────────────────────

/** One of the two elements, with what it holds. */
type Deck = {
  el: HTMLAudioElement;
  idx: number; // queue index of what it holds, -1 nothing
  id: string; // the track's id
  offsetMs: number; // where a converted stream starts in the track
  converted: boolean;
  triedDirect: boolean;
  ahead: boolean; // loaded ahead of its turn, not playing yet
  askedDb: number; // the gain a converted stream was asked for
  src?: MediaElementAudioSourceNode; // set when the gain needs Web Audio
  node?: GainNode;
};

function makeDeck(): Deck {
  const el = new Audio();
  el.preload = "auto";
  return { el, idx: -1, id: "", offsetMs: 0, converted: false, triedDirect: false, ahead: false, askedDb: 0 };
}

const decks: [Deck, Deck] = [makeDeck(), makeDeck()];
let active = 0;
const cur = () => decks[active];
const spare = () => decks[1 - active];
let furthestMs = 0; // how far the current track got, for play counts

// Web Audio is only used when a song needs a boost, which an element's
// volume (at most 1) cannot give.
let actx: AudioContext | undefined;

/** The gain the browser applies to a deck's sound, in dB (a converted stream arrives with it applied). */
function deckGainDb(d: Deck): number {
  if (d.idx < 0 || d.converted) return 0;
  const tr = state.queue[d.idx];
  return tr ? replayGainDb(tr, state.gainMode, inAlbumRun(d.idx), state.fallbackDb) : 0;
}

function applyDeckVolume(d: Deck) {
  const lin = Math.pow(10, deckGainDb(d) / 20);
  if (!d.node && lin <= 1) {
    d.el.volume = Math.max(0, Math.min(1, state.volume * lin));
    return;
  }
  if (!d.node) {
    if (!actx) {
      // Web Audio is not there yet (it starts with a click, see unlockAudio): attenuate only.
      d.el.volume = Math.max(0, Math.min(1, state.volume * Math.min(1, lin)));
      return;
    }
    try {
      d.src = actx.createMediaElementSource(d.el);
      d.node = actx.createGain();
      d.src.connect(d.node).connect(actx.destination);
    } catch {
      // no Web Audio: attenuate only
      d.el.volume = Math.max(0, Math.min(1, state.volume * Math.min(1, lin)));
      return;
    }
  }
  d.el.volume = state.volume;
  d.node.gain.value = lin;
}

/**
 * Starts Web Audio. Only playAudio and toggle call this, from a click or a
 * media key (the browser's rule for audio contexts), never a timer or a
 * media event.
 */
function unlockAudio() {
  try {
    actx ??= new AudioContext();
    if (actx.state === "suspended") void actx.resume().catch(() => undefined);
  } catch {
    // no Web Audio: songs are only attenuated
  }
  applyVolume();
}

function applyVolume() {
  decks.forEach(applyDeckVolume);
}

/** Re-applies loudness after a setting, the queue or the shuffle changed. A converted stream carries its gain, so it starts again. */
function refreshGain() {
  decks.forEach((d) => {
    if (d.idx >= 0 && !d.converted) applyDeckVolume(d);
  });
  const d = cur();
  const track = current();
  const wanted = (x: Deck) => (x.idx >= 0 && state.queue[x.idx] ? replayGainDb(state.queue[x.idx], state.gainMode, inAlbumRun(x.idx), state.fallbackDb) : 0);
  if (d.converted && track && d.id === track.id && Math.abs(wanted(d) - d.askedDb) >= 0.01) {
    const was = state.playing;
    setSource(d, track, state.positionMs, false);
    if (was) void playAudio();
  }
  if (spare().converted && spare().ahead && Math.abs(wanted(spare()) - spare().askedDb) >= 0.01) discardAhead();
}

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
  return !!m && decks[0].el.canPlayType(m) !== "";
}

/** Loads a track into a deck (not playing yet). */
function setSource(d: Deck, tr: Track, startMs: number, direct: boolean) {
  d.triedDirect = direct;
  d.converted = !direct;
  d.id = tr.id;
  const el = d.el;
  if (direct) {
    d.offsetMs = 0;
    el.src = `/api/v1/files/${encodeURIComponent(tr.fileId!)}/stream`;
    if (startMs > 0) {
      const seekTo = () => {
        el.currentTime = startMs / 1000;
        el.removeEventListener("loadedmetadata", seekTo);
      };
      el.addEventListener("loadedmetadata", seekTo);
    }
  } else {
    d.offsetMs = startMs;
    // The server applies the gain itself, but only when asked.
    const db = d.idx >= 0 ? replayGainDb(tr, state.gainMode, inAlbumRun(d.idx), state.fallbackDb) : 0;
    d.askedDb = db;
    const gain = db !== 0 ? `&gainDb=${db.toFixed(2)}` : "";
    el.src = `/api/v1/files/${encodeURIComponent(tr.fileId!)}/audio?format=mp3&bitrate=256&startMs=${Math.round(startMs)}${gain}`;
  }
  applyDeckVolume(d);
  if (d === cur()) set({ converted: !direct });
}

/** Empties a deck. */
function release(d: Deck) {
  d.el.pause();
  d.el.removeAttribute("src");
  d.el.load();
  d.idx = -1;
  d.id = "";
  d.ahead = false;
  d.converted = false;
  d.offsetMs = 0;
}

function discardAhead() {
  window.clearTimeout(handoverTimer);
  if (spare().idx >= 0) release(spare());
}

function startTrack(index: number, startMs = 0, play = true) {
  const track = state.queue[index];
  if (!track) return;
  window.clearTimeout(handoverTimer);
  discardAhead();
  furthestMs = startMs;
  set({ index, positionMs: startMs, durationMs: track.runtimeMs ?? 0, error: "", buffering: play });
  if (!track.fileId) {
    set({ error: t("{title} is not available right now.", { title: track.title }), playing: false, buffering: false });
    return;
  }
  const d = cur();
  d.idx = index;
  d.ahead = false;
  setSource(d, track, startMs, playsDirectly(track));
  updateSession(track);
  if (play) void playAudio();
}

async function playAudio() {
  window.dispatchEvent(new CustomEvent("muncher:audio", { detail: "music" }));
  musicSession();
  unlockAudio();
  try {
    await cur().el.play();
  } catch (e) {
    // Autoplay rules: the browser wants a click first.
    if ((e as DOMException).name === "NotAllowedError") set({ playing: false, buffering: false });
  }
}

function stopAudio() {
  reportListened();
  window.clearTimeout(handoverTimer);
  decks.forEach(release);
}

function reportListened() {
  const t = current();
  if (!t || cur().id !== t.id || furthestMs <= 0) return;
  const pos = Math.round(furthestMs);
  furthestMs = 0;
  void api.post(`/api/v1/items/${t.id}/listened`, { positionMs: pos, durationMs: t.runtimeMs ?? 0 }).catch(() => undefined);
}

// ── gapless: the next song loaded ahead, switched to at its start ────────

/** Starts the next song this long before the end, for the time the browser needs to start playing. */
const HANDOVER_LEAD_MS = 30;
/** How long ahead the next song is loaded: from files, and from a conversion, which starts at once. */
const AHEAD_DIRECT_S = 45;
const AHEAD_CONVERTED_S = 10;
let handoverTimer: number | undefined;

/** The queue index that plays after the current one, -1 at the end. */
function nextIndex(): number {
  const n = state.queue.length;
  if (state.index < 0 || n === 0) return -1;
  if (state.repeat === "one") return state.index;
  if (state.index + 1 < n) return state.index + 1;
  return state.repeat === "all" ? 0 : -1;
}

/**
 * Where a deck's music starts and ends, in seconds. Files carry an encoder's
 * silence (iTunSMPB): when the browser plays it, as the length shows, the
 * switch skips it; when the browser already trims it, nothing is skipped.
 */
function trimOf(d: Deck): { start: number; end: number } {
  const dur = d.el.duration;
  const tr = d.idx >= 0 ? state.queue[d.idx] : undefined;
  const g = tr?.gapless;
  const sr = tr?.sampleRate;
  if (d.converted || !g || !sr || !isFinite(dur)) return { start: 0, end: dur };
  const full = (g.delaySamples + g.samples + g.paddingSamples) / sr;
  if (Math.abs(dur - full) <= 0.01) return { start: g.delaySamples / sr, end: dur - g.paddingSamples / sr };
  return { start: 0, end: dur };
}

/** Whether the spare deck holds what plays next. */
function aheadReady(): boolean {
  const ni = nextIndex();
  const n = spare();
  return ni >= 0 && n.ahead && n.idx === ni && n.id === state.queue[ni]?.id;
}

/** Loads the next song into the spare deck when the current one is close to its end. */
function maybeLoadAhead() {
  if (!state.gapless || !state.playing) return;
  const ni = nextIndex();
  if (ni < 0) return discardAhead();
  const n = spare();
  if (n.idx >= 0 && n.id === state.queue[ni]?.id && n.idx === ni) return; // already there
  const next = state.queue[ni];
  if (!next?.fileId) return;
  const direct = playsDirectly(next);
  const remainingS = ((state.durationMs || current()?.runtimeMs || 0) - state.positionMs) / 1000;
  if (remainingS > (direct ? AHEAD_DIRECT_S : AHEAD_CONVERTED_S)) return;
  if (n.idx >= 0) release(n); // stale: the queue changed
  n.idx = ni;
  n.ahead = true;
  setSource(n, next, 0, direct);
  n.el.load();
}

/** Plans the switch for the moment the current song ends. */
function scheduleHandover() {
  window.clearTimeout(handoverTimer);
  const d = cur();
  if (!state.playing || !aheadReady() || d.converted) return; // a converted stream has no known end: "ended" switches
  const end = trimOf(d).end;
  if (!isFinite(end)) return;
  const remainingMs = ((end - d.el.currentTime) * 1000) / (d.el.playbackRate || 1);
  if (remainingMs > 5000) return; // timeupdate plans it again nearer the end
  handoverTimer = window.setTimeout(() => void handover(), Math.max(0, remainingMs - HANDOVER_LEAD_MS));
}

/** Switches to the song loaded ahead. False when there is none. */
function handover(): boolean {
  window.clearTimeout(handoverTimer);
  if (!aheadReady()) return false;
  const old = cur();
  const n = spare();
  const ni = n.idx;
  const track = state.queue[ni];
  reportListened();
  if (!n.converted) {
    const trim = trimOf(n);
    if (trim.start > 0 && n.el.currentTime < trim.start) n.el.currentTime = trim.start;
  }
  applyDeckVolume(n);
  n.ahead = false;
  active = 1 - active;
  furthestMs = 0;
  set({ index: ni, positionMs: 0, durationMs: track.runtimeMs ?? 0, error: "", converted: n.converted, playing: true, buffering: false });
  updateSession(track);
  n.el.play().catch(() => {
    // The browser refused (or the file is bad): play it the usual way.
    if (current()?.id === track.id) startTrack(ni, 0, true);
  });
  // The old song's tail is let go a moment later, not cut.
  window.setTimeout(() => {
    if (decks[active] !== old) release(old);
  }, 400);
  return true;
}

// ── element events (only the playing deck counts) ────────────────────────

function onActive(d: Deck, fn: () => void) {
  return () => {
    if (d === cur()) fn();
  };
}

for (const d of decks) {
  const el = d.el;
  el.addEventListener(
    "timeupdate",
    onActive(d, () => {
      const pos = d.offsetMs + el.currentTime * 1000;
      furthestMs = Math.max(furthestMs, pos);
      if (Math.abs(pos - state.positionMs) >= 250) set({ positionMs: pos });
      maybeLoadAhead();
      scheduleHandover();
    }),
  );
  el.addEventListener(
    "durationchange",
    onActive(d, () => {
      // Converted streams have no known length; keep the catalogue's.
      if (!d.converted && isFinite(el.duration) && el.duration > 0) set({ durationMs: el.duration * 1000 });
    }),
  );
  el.addEventListener(
    "playing",
    onActive(d, () => {
      set({ playing: true, buffering: false });
      scheduleHandover();
    }),
  );
  el.addEventListener("seeked", onActive(d, scheduleHandover));
  el.addEventListener(
    "pause",
    onActive(d, () => {
      if (!el.ended) window.clearTimeout(handoverTimer);
      set({ playing: false });
    }),
  );
  el.addEventListener("waiting", onActive(d, () => set({ buffering: true })));
  el.addEventListener(
    "ended",
    onActive(d, () => {
      reportListened();
      if (handover()) return;
      if (state.repeat === "one") return startTrack(state.index);
      advance(1, true);
    }),
  );
  el.addEventListener("loadedmetadata", () => {
    if (d !== cur()) scheduleHandover();
  });
  el.addEventListener("error", () => {
    if (d.idx < 0 || !d.id) return;
    const track = state.queue[d.idx];
    if (!track) return;
    if (d !== cur()) {
      // The song loaded ahead failed: forget it; it gets its normal turn.
      if (d.ahead) release(d);
      return;
    }
    if (d.triedDirect) {
      // The browser could not play it after all: let the server convert it.
      setSource(d, track, state.positionMs, false);
      void playAudio();
      return;
    }
    set({ error: t("Could not play {title}.", { title: track.title }), playing: false, buffering: false });
  });
}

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
  discardAhead();
  refreshGain(); // the song playing may now sit in a run of its album
  maybeLoadAhead();
}

/** Adds tracks at the end of the queue. */
export function addToQueue(tracks: Track[]) {
  if (state.index < 0) return playTracks(tracks);
  set({ queue: [...state.queue, ...tracks.filter((t) => t.fileId)] });
  refreshGain();
  maybeLoadAhead(); // the queue may have ended at the song playing
}

export function toggle() {
  const t = current();
  if (!t) return;
  unlockAudio();
  if (cur().id !== t.id) return startTrack(state.index, state.positionMs);
  if (cur().el.paused) void playAudio();
  else cur().el.pause();
}

export function pauseMusic() {
  decks.forEach((d) => {
    if (!d.el.paused) d.el.pause();
  });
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
  const d = cur();
  if (d.id !== t.id) return startTrack(state.index, ms, false);
  if (state.converted) {
    setSource(d, t, ms, false);
    if (state.playing) void playAudio();
  } else {
    d.el.currentTime = ms / 1000;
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
  if (index < cur().idx) cur().idx -= 1; // the song playing moved up
  discardAhead();
  refreshGain();
  maybeLoadAhead();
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
  discardAhead();
  refreshGain();
  maybeLoadAhead();
}

export function cycleRepeat() {
  set({ repeat: state.repeat === "off" ? "all" : state.repeat === "all" ? "one" : "off" });
  discardAhead();
  maybeLoadAhead();
}

export function setVolume(v: number) {
  set({ volume: Math.max(0, Math.min(1, v)) });
  applyVolume();
}

export function setGainMode(mode: GainMode) {
  if (!GAIN_MODES.includes(mode)) return;
  set({ gainMode: mode });
  saveSoon();
  refreshGain();
}

/** The level for songs without ReplayGain tags, in dB. */
export function setFallbackDb(db: number) {
  if (!isFinite(db)) return;
  set({ fallbackDb: Math.max(FALLBACK_RANGE.min, Math.min(FALLBACK_RANGE.max, Math.round(db))) });
  saveSoon();
  refreshGain();
}

export function setGapless(on: boolean) {
  set({ gapless: on });
  saveSoon();
  if (on) maybeLoadAhead();
  else discardAhead();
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
  if ((e as CustomEvent).detail !== "music") pauseMusic();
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
