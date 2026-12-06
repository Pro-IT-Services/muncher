import type { Muncher } from "./api";

// The server's live events (GET /api/v1/events, Server-Sent Events). An EventSource cannot send
// the Authorization header, so the stream is read with fetch and parsed here. Chromium 63 has
// response.body.getReader() and TextDecoder, but no AbortController (Chromium 66), so closing
// cancels the reader instead when there is none.

export type SseEvent = { event: string; data: string };

/**
 * Turns the stream's text, as it arrives in pieces, into events: `event:` names one, `data:`
 * lines carry its data (joined with newlines), a blank line ends it, and lines starting with
 * ":" are comments. An event without data is dropped, as browsers do.
 */
export class SseParser {
  private buffer = "";
  private event = "";
  private data: string[] = [];

  feed(chunk: string): SseEvent[] {
    const out: SseEvent[] = [];
    this.buffer += chunk;
    for (;;) {
      const m = /\r\n|\r|\n/.exec(this.buffer);
      if (!m) break;
      // A "\r" at the very end may be the first half of "\r\n": wait for the next piece.
      if (m[0] === "\r" && m.index === this.buffer.length - 1) break;
      const line = this.buffer.slice(0, m.index);
      this.buffer = this.buffer.slice(m.index + m[0].length);
      const e = this.line(line);
      if (e) out.push(e);
    }
    return out;
  }

  private line(line: string): SseEvent | null {
    if (line === "") {
      const e = this.data.length ? { event: this.event || "message", data: this.data.join("\n") } : null;
      this.event = "";
      this.data = [];
      return e;
    }
    if (line.charAt(0) === ":") return null;
    const colon = line.indexOf(":");
    const field = colon < 0 ? line : line.slice(0, colon);
    let value = colon < 0 ? "" : line.slice(colon + 1);
    if (value.charAt(0) === " ") value = value.slice(1);
    if (field === "event") this.event = value;
    else if (field === "data") this.data.push(value);
    return null;
  }
}

/**
 * Keeps the event stream open with the person's token, calling onEvent for each event, and
 * connects again retryMs after it drops. The returned function closes it for good.
 */
export function openEvents(api: Muncher, onEvent: (e: SseEvent) => void, retryMs = 5000): () => void {
  let closed = false;
  let timer = 0;
  let reader: ReadableStreamDefaultReader<Uint8Array> | null = null;
  let abort: AbortController | null = null;

  const connect = () => {
    if (closed || !api.token) return;
    const parser = new SseParser();
    abort = typeof AbortController !== "undefined" ? new AbortController() : null;
    fetch(api.resolve("/api/v1/events"), {
      headers: { Accept: "text/event-stream", Authorization: `Bearer ${api.token}` },
      cache: "no-store",
      signal: abort ? abort.signal : undefined,
    })
      .then((res) => {
        if (!res.ok || !res.body) throw new Error(`HTTP ${res.status}`);
        const r = res.body.getReader();
        if (closed) {
          void r.cancel().catch(() => {});
          return;
        }
        reader = r;
        const decoder = new TextDecoder();
        const pump = (): Promise<void> =>
          r.read().then((step) => {
            if (step.done || closed) return;
            for (const e of parser.feed(decoder.decode(step.value, { stream: true }))) {
              if (closed) return;
              onEvent(e);
            }
            return pump();
          });
        return pump();
      })
      .catch(() => {
        // dropped or refused: try again below
      })
      .then(() => {
        reader = null;
        if (!closed) timer = window.setTimeout(connect, retryMs);
      });
  };

  connect();
  return () => {
    closed = true;
    clearTimeout(timer);
    if (abort) abort.abort();
    if (reader) void reader.cancel().catch(() => {});
    reader = null;
  };
}
