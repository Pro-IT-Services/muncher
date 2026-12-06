import { useEffect, useState } from "react";
import type { Muncher, Summary } from "./api";

// Titles' header details (logo, tagline, story, genres, scores), fetched in batches: a screen
// asks for every title it shows at once (Home's rows, a season's episodes) and gets them in
// one call per 100, so moving focus shows them without waiting. Asking for one that isn't
// loaded yet joins the next batch.

const BATCH = 100;
const known = new Map<string, Summary | null>(); // null: the server doesn't have it
const asked = new Set<string>();
const waiting = new Set<string>();
const listeners = new Set<() => void>();
let api: Muncher | null = null;
let timer: ReturnType<typeof setTimeout> | null = null;

function flush() {
  timer = null;
  const ids = Array.from(waiting);
  waiting.clear();
  const a = api;
  if (!a) return;
  for (let i = 0; i < ids.length; i += BATCH) {
    const chunk = ids.slice(i, i + BATCH);
    a.summaries(chunk).then(
      (list) => {
        const byId = new Map(list.map((s) => [s.id, s] as [string, Summary]));
        chunk.forEach((id) => known.set(id, byId.get(id) ?? null));
        listeners.forEach((l) => l());
      },
      () => chunk.forEach((id) => asked.delete(id)), // try again next time it is asked for
    );
  }
}

/** Loads the summaries of these titles, in as few calls as possible. */
export function preloadSummaries(muncher: Muncher, ids: (string | null | undefined)[]) {
  api = muncher;
  for (const id of ids) {
    if (id && !known.has(id) && !asked.has(id)) {
      asked.add(id);
      waiting.add(id);
    }
  }
  if (waiting.size && !timer) timer = setTimeout(flush, 0);
}

/** One title's summary: undefined while it loads, null when the server has none. */
export function useSummary(muncher: Muncher, id: string | null | undefined): Summary | null | undefined {
  const [, redraw] = useState(0);
  useEffect(() => {
    const l = () => redraw((n) => n + 1);
    listeners.add(l);
    return () => {
      listeners.delete(l);
    };
  }, []);
  useEffect(() => {
    if (id) preloadSummaries(muncher, [id]);
  }, [muncher, id]);
  return id ? known.get(id) : undefined;
}

/** Forget them all, for example after signing out. */
export function clearSummaries() {
  known.clear();
  asked.clear();
  waiting.clear();
}
