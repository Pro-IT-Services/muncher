import { useEffect, useState } from "react";

// Artwork needs the sign-in, and on a TV the app runs from its own package, so an <img> or a
// CSS background pointing at the server would go without it (no header, and no cookie for
// another origin). Images are fetched with the token instead and shown from memory: at most
// six downloads at once, the most recent 200 kept, older ones released.

const MAX_KEPT = 200;
const MAX_PARALLEL = 6;

const done = new Map<string, string>(); // url → object URL, oldest first
const pending = new Map<string, Promise<string | null>>();
const queue: (() => void)[] = [];
let running = 0;

function next() {
  while (running < MAX_PARALLEL && queue.length) {
    running++;
    queue.shift()!();
  }
}

function load(url: string, token: string | null): Promise<string | null> {
  const ready = done.get(url);
  if (ready) {
    // Used again: move it to the newest end.
    done.delete(url);
    done.set(url, ready);
    return Promise.resolve(ready);
  }
  let p = pending.get(url);
  if (p) return p;
  p = new Promise<string | null>((resolve) => {
    queue.push(() => {
      fetch(url, { headers: token ? { Authorization: `Bearer ${token}` } : {} })
        .then((res) => (res.ok ? res.blob() : null))
        .then((blob) => {
          if (!blob) return resolve(null);
          const objectUrl = URL.createObjectURL(blob);
          done.set(url, objectUrl);
          while (done.size > MAX_KEPT) {
            const [oldUrl, oldObject] = done.entries().next().value as [string, string];
            done.delete(oldUrl);
            URL.revokeObjectURL(oldObject);
          }
          resolve(objectUrl);
        })
        .catch(() => resolve(null))
        .then(() => {
          pending.delete(url);
          running--;
          next();
        });
    });
    next();
  });
  pending.set(url, p);
  return p;
}

/** The image at url, loaded with the sign-in; null while it loads or when there is none. */
export function useImage(url: string | null | undefined, token: string | null): string | null {
  const [src, setSrc] = useState<string | null>(() => (url ? done.get(url) ?? null : null));
  useEffect(() => {
    if (!url) {
      setSrc(null);
      return;
    }
    let live = true;
    setSrc(done.get(url) ?? null);
    load(url, token).then((s) => {
      if (live) setSrc(s);
    });
    return () => {
      live = false;
    };
  }, [url, token]);
  return src;
}

/** Forget every image, for example after signing out. */
export function clearImages() {
  done.forEach((objectUrl) => URL.revokeObjectURL(objectUrl));
  done.clear();
}
