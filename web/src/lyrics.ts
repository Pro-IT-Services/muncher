import { api, ApiError, type LyricLine, type Lyrics } from "./api";

// A song's lyrics from the server: lines of plain text, with a start time
// when synced. They are only ever shown as text, never as markup.

const cache = new Map<string, Lyrics | null>();
const pending = new Map<string, Promise<Lyrics | null>>();

/** The lyrics of a song, or null when it has none. Answers are kept for a while. */
export function loadLyrics(trackId: string): Promise<Lyrics | null> {
  if (cache.has(trackId)) return Promise.resolve(cache.get(trackId)!);
  let p = pending.get(trackId);
  if (!p) {
    p = api
      .get<Lyrics>(`/api/v1/items/${encodeURIComponent(trackId)}/lyrics`)
      .then((l) => (l && Array.isArray(l.lines) ? l : null))
      .catch((e) => {
        if (e instanceof ApiError && e.status === 404) return null;
        throw e; // a failure is not "no lyrics": it is not remembered
      })
      .then((l) => {
        if (cache.size >= 30) cache.delete(cache.keys().next().value!);
        cache.set(trackId, l);
        return l;
      })
      .finally(() => pending.delete(trackId));
    pending.set(trackId, p);
  }
  return p;
}

/** The index of the line being sung at ms (the last one that has started), -1 before the first. */
export function lineAt(lines: LyricLine[], ms: number): number {
  let lo = 0;
  let hi = lines.length - 1;
  let found = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if ((lines[mid].startMs ?? Infinity) <= ms) {
      found = mid;
      lo = mid + 1;
    } else hi = mid - 1;
  }
  return found;
}
