import type { Prefs } from "../api";

/**
 * How good a picture the person wants. The levels are the server's (the web player's ids and
 * labels): a fixed level is sent as `quality`, and the server keeps every stream within the
 * ceiling an admin set for the person on this connection. Auto sends nothing, so the server
 * starts at the person's default for home or away; the level it started at comes back in
 * PlaybackStart.quality, and Auto steps down from there by itself when the stream can't keep
 * up (StallWatch).
 */
export type Quality = {
  /** The server's level id; kept in the TV's storage. */
  id: string;
  label: string;
  /** Roughly what the level needs, bits per second; 0 for the file as it is. */
  maxBitrate: number;
};

export const AUTO: Quality = { id: "auto", label: "Auto", maxBitrate: 0 };
export const ORIGINAL: Quality = { id: "original", label: "Original", maxBitrate: 0 };
/** The levels Auto steps down through, best first. */
export const LADDER: Quality[] = [
  { id: "1080p", label: "1080p · 8 Mbit/s", maxBitrate: 9_000_000 },
  { id: "720p", label: "720p · 4 Mbit/s", maxBitrate: 4_500_000 },
  { id: "720p-low", label: "720p · 2 Mbit/s", maxBitrate: 2_200_000 },
  { id: "480p", label: "480p · 1 Mbit/s", maxBitrate: 1_100_000 },
];
/** The server's levels, best first. */
export const LEVELS: Quality[] = [ORIGINAL, ...LADDER];
/** Everything the player can offer, in order. */
export const QUALITIES: Quality[] = [AUTO, ...LEVELS];

/** Ids saved by earlier versions of the app, before the levels took the server's ids. */
const OLD_IDS: Record<string, string> = { "1080p8": "1080p", "720p4": "720p", "720p2": "720p-low", "480p1": "480p" };

/** A saved or sent id as it is now: old ids map across, anything else stays. */
export function currentId(id: string): string {
  return OLD_IDS[id] ?? id;
}

/** The server's level with this id ("" is original); null for anything else. */
export function levelOf(id: string | null | undefined): Quality | null {
  if (id === "") return ORIGINAL;
  if (!id) return null;
  const want = currentId(id);
  return LEVELS.find((q) => q.id === want) ?? null;
}

/** The ceiling for this connection: maxQualityHome on the home network, else maxQualityAway. Null for none. */
export function ceilingOf(prefs: Prefs | null | undefined): Quality | null {
  if (!prefs) return null;
  const id = prefs.homeNetwork ? prefs.maxQualityHome : prefs.maxQualityAway;
  return id ? levelOf(id) : null;
}

/** Auto and the levels at or below the ceiling: levels above it are not offered. */
export function offeredQualities(prefs: Prefs | null | undefined): Quality[] {
  const ceiling = ceilingOf(prefs);
  const from = ceiling ? LEVELS.indexOf(ceiling) : 0;
  return [AUTO, ...LEVELS.slice(Math.max(0, from))];
}

/** A chosen level above the ceiling plays at the ceiling; Auto and the rest stay as they are. */
export function withinCeiling(q: Quality, prefs: Prefs | null | undefined): Quality {
  if (q.id === AUTO.id) return q;
  const ceiling = ceilingOf(prefs);
  if (!ceiling) return q;
  return LEVELS.indexOf(q) < LEVELS.indexOf(ceiling) ? ceiling : q;
}

const KEY = "muncher.quality";

/** The quality last chosen in the player on this TV; an id saved by an earlier version is moved across. */
export function savedQuality(): Quality {
  let id: string | null = null;
  try { id = localStorage.getItem(KEY); } catch { /* no storage */ }
  if (!id) return AUTO;
  const q = QUALITIES.find((x) => x.id === currentId(id)) ?? AUTO;
  if (q.id !== id) saveQuality(q);
  return q;
}

export function saveQuality(q: Quality) {
  try { localStorage.setItem(KEY, q.id); } catch { /* no storage */ }
}

/** "Auto", or "Auto (720p · 4 Mbit/s)" with the level Auto is playing at. */
export function qualityLabel(q: Quality, autoLevel: Quality | null): string {
  return q.id === AUTO.id && autoLevel ? `Auto (${autoLevel.label})` : q.label;
}

/**
 * The level below `current` (null or Original: the file as it is) for a stream that keeps
 * stalling: the best one that fits in 80% of the measured speed, else the next one down. Null
 * when there is nothing lower.
 */
export function lowerQuality(current: Quality | null, measuredBps: number): Quality | null {
  const below = LADDER.filter((q) => !current || current.maxBitrate === 0 || q.maxBitrate < current.maxBitrate);
  if (!below.length) return null;
  if (!(measuredBps > 0)) return below[0];
  return below.find((q) => q.maxBitrate <= measuredBps * 0.8) ?? below[below.length - 1];
}

/**
 * Watches a stream for stalls, for Auto quality: two stalls within a minute, or one that lasts
 * 6 seconds, mean the connection can't keep up. Waiting just after a start or a seek doesn't
 * count. Times are milliseconds.
 */
export class StallWatch {
  static readonly window = 60_000;
  static readonly long = 6_000;
  static readonly grace = 5_000;
  private quietUntil = 0;
  private stalls: number[] = [];
  private stallingSince: number | null = null;

  /** A new stream started, or the person moved in it. */
  started(now: number) {
    this.quietUntil = now + StallWatch.grace;
    this.stallingSince = null;
  }

  /** The new stream after a quality change: forget the old stalls too. */
  reset(now: number) {
    this.stalls = [];
    this.started(now);
  }

  /** Call on every check with whether the player is waiting for data. True when the quality should go down. */
  update(waiting: boolean, now: number): boolean {
    if (!waiting) { this.stallingSince = null; return false; }
    if (now < this.quietUntil) return false;
    if (this.stallingSince === null) {
      this.stallingSince = now;
      this.stalls = [...this.stalls.filter((t) => now - t < StallWatch.window), now];
      return this.stalls.length >= 2;
    }
    return now - this.stallingSince >= StallWatch.long;
  }
}
