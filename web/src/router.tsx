import { useEffect, useState, type AnchorHTMLAttributes, type MouseEvent } from "react";

// A tiny history-based router: the server serves index.html for any path.

const listeners = new Set<() => void>();

export function navigate(to: string, replace = false) {
  if (to === location.pathname + location.search) return;
  if (replace) history.replaceState(null, "", to);
  else history.pushState(null, "", to);
  window.scrollTo(0, 0);
  listeners.forEach((l) => l());
}

window.addEventListener("popstate", () => listeners.forEach((l) => l()));

export function useLocation() {
  const [loc, setLoc] = useState({ path: location.pathname, search: location.search });
  useEffect(() => {
    const l = () => setLoc({ path: location.pathname, search: location.search });
    listeners.add(l);
    return () => {
      listeners.delete(l);
    };
  }, []);
  return loc;
}

/** match("/item/:id", "/item/42") → { id: "42" } */
export function match(pattern: string, path: string): Record<string, string> | null {
  const p = pattern.split("/").filter(Boolean);
  const s = path.split("/").filter(Boolean);
  if (p.length !== s.length) return null;
  const out: Record<string, string> = {};
  for (let i = 0; i < p.length; i++) {
    if (p[i].startsWith(":")) {
      const v = safeParam(s[i]);
      if (v === null) return null;
      out[p[i].slice(1)] = v;
    } else if (p[i] !== s[i]) return null;
  }
  return out;
}

/**
 * safeParam decodes one path segment, refusing values that would change the
 * shape of an API path they are put into: a slash, a query or fragment mark,
 * a backslash, or a dot segment. Pages put route values into API paths, so a
 * crafted link must not be able to aim a request at another endpoint.
 */
function safeParam(seg: string): string | null {
  let v: string;
  try {
    v = decodeURIComponent(seg);
  } catch {
    return null;
  }
  if (v === "" || v === "." || v === ".." || /[/\\?#]/.test(v)) return null;
  return v;
}

export function Link({ to, ...rest }: AnchorHTMLAttributes<HTMLAnchorElement> & { to: string }) {
  function onClick(e: MouseEvent<HTMLAnchorElement>) {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    rest.onClick?.(e);
    navigate(to);
  }
  return <a {...rest} href={to} onClick={onClick} />;
}
