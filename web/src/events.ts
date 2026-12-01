import { useEffect, useRef } from "react";

// One shared connection to the server's live event stream (Server-Sent
// Events). Components subscribe by event type; the browser reconnects on its
// own if the connection drops.

type Handler = (data: unknown) => void;

const handlers = new Map<string, Set<Handler>>();
const attached = new Set<string>();
let source: EventSource | null = null;

function ensureSource(): EventSource {
  if (!source) {
    source = new EventSource("/api/v1/events");
    // The server ended the session (signed out elsewhere or revoked).
    source.addEventListener("signed_out", () => window.location.reload());
    // After a reconnect, state may have changed while we were away.
    source.addEventListener("open", () => dispatch("resync", {}));
  }
  return source;
}

function dispatch(type: string, data: unknown) {
  handlers.get(type)?.forEach((h) => h(data));
}

function attach(type: string) {
  if (attached.has(type)) return;
  attached.add(type);
  ensureSource().addEventListener(type, (e) => {
    let data: unknown = {};
    try {
      data = JSON.parse((e as MessageEvent).data);
    } catch {
      /* ignore malformed events */
    }
    dispatch(type, data);
  });
}

/** Closes the stream (used on sign-out). */
export function closeEvents() {
  source?.close();
  source = null;
  attached.clear();
}

/** Calls handler for every event of the given type while mounted. */
export function useLiveEvent<T>(type: string, handler: (data: T) => void) {
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => {
    const h: Handler = (d) => ref.current(d as T);
    if (!handlers.has(type)) handlers.set(type, new Set());
    handlers.get(type)!.add(h);
    if (type !== "resync") attach(type);
    else ensureSource();
    return () => {
      handlers.get(type)?.delete(h);
    };
  }, [type]);
}
