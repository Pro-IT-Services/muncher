import type { Card, Prefs } from "../api";

// Playing on into the next episode, and asking "Are you still watching?" after a few in a row
// (the web player's rule). The count of episodes in a row lives here, for the whole app, so it
// carries from one player screen to the next.

const state = { run: 0, target: null as string | null };

/** Episodes that started by the countdown in a row, with no key pressed in between. */
export function episodesInARow(): number {
  return state.run;
}

/** A player screen opened: unless the countdown started it, the count starts again. */
export function arrived(itemId: string) {
  if (state.target !== itemId) state.run = 0;
  state.target = null;
}

/** The countdown ran out and starts this episode by itself. */
export function advanced(itemId: string) {
  state.run += 1;
  state.target = itemId;
}

/** Someone pressed a key in the player: they are there, so the count starts again. */
export function interrupted() {
  state.run = 0;
}

function whole(v: unknown, min: number, max: number, fallback: number): number {
  return typeof v === "number" && isFinite(v) ? Math.min(max, Math.max(min, Math.round(v))) : fallback;
}

/** Episodes in a row before the player asks (0 never asks); 3 when the server doesn't say. */
export function stillWatchingAfter(p: Prefs | null | undefined): number {
  return whole(p?.stillWatchingAfter, 0, 20, 3);
}

/** Whether to ask "Are you still watching?" instead of counting down to the next episode. */
export function shouldAskStillWatching(after: number, run: number): boolean {
  return after > 0 && run + 1 >= after;
}

/** The skip-back and skip-forward lengths in seconds, 5 to 60; 10 when the server doesn't say. */
export function skipSeconds(p: Prefs | null | undefined): { back: number; forward: number } {
  return { back: whole(p?.skipBackSeconds, 5, 60, 10), forward: whole(p?.skipForwardSeconds, 5, 60, 10) };
}

/** "Up next: S1:E2 · Title" without the "Up next: ". */
export function nextLabel(c: Card): string {
  const code = c.parentIndexNumber != null && c.indexNumber != null ? `S${c.parentIndexNumber}:E${c.indexNumber}` : c.indexNumber != null ? `E${c.indexNumber}` : "";
  return [code, c.title].filter(Boolean).join(" · ");
}
