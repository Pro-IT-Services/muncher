import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { Muncher, type Card, type Library } from "./api";
import { cardLine, progress } from "./format";
import { focusedKey, restoreFocus, setBackHandler } from "./nav";
import { clearSession, exitApp, loadSession, saveSession, type Session } from "./platform";

// The app's frame: which screen shows (a history Back walks through), the signed-in server,
// a cache so coming back to a screen shows it at once, and the parts screens share.

export type Route =
  | { name: "signin" }
  | { name: "home" }
  | { name: "library"; id: string; title: string }
  | { name: "item"; id: string }
  | { name: "play"; id: string; startMs: number };

type Entry = Route & { focusKey?: string };

type Ctx = {
  api: Muncher;
  session: Session | null;
  route: Entry;
  go: (r: Route, replace?: boolean) => void;
  back: () => void;
  signedIn: (s: Session) => void;
  signOut: () => void;
};

const AppCtx = createContext<Ctx>(null as unknown as Ctx);
export const useApp = () => useContext(AppCtx);

export function AppProvider({ children }: { children: (route: Entry) => ReactNode }) {
  const [session, setSession] = useState<Session | null>(() => loadSession());
  const [stack, setStack] = useState<Entry[]>(() => [session ? { name: "home" } : { name: "signin" }]);
  const api = useRef<Muncher>(null as unknown as Muncher);
  if (!api.current || api.current.server !== (session?.server ?? "") || api.current.token !== (session?.token ?? null)) {
    api.current = new Muncher(session?.server ?? "", session?.token ?? null);
  }

  const go = useCallback((r: Route, replace = false) => {
    setStack((s) => {
      const top = { ...s[s.length - 1], focusKey: focusedKey() };
      return replace ? [...s.slice(0, -1), r] : [...s.slice(0, -1), top, r];
    });
  }, []);
  const back = useCallback(() => {
    setStack((s) => {
      if (s.length > 1) return s.slice(0, -1);
      exitApp(); // Back on the first screen leaves the app, as TV platforms expect.
      return s;
    });
  }, []);
  const signedIn = useCallback((s: Session) => {
    saveSession(s);
    cache.clear();
    setSession(s);
    setStack([{ name: "home" }]);
  }, []);
  const signOut = useCallback(() => {
    const a = api.current;
    void a.signOut().catch(() => {});
    clearSession();
    cache.clear();
    setSession(null);
    setStack([{ name: "signin" }]);
  }, []);

  useEffect(() => setBackHandler(back), [back]);
  const route = stack[stack.length - 1];
  return (
    <AppCtx.Provider value={{ api: api.current, session, route, go, back, signedIn, signOut }}>{children(route)}</AppCtx.Provider>
  );
}

// ── cache ───────────────────────────────────────────────────────────────

const cache = new Map<string, unknown>();

/**
 * Data for a screen: shown from the cache at once when coming back, and loaded again quietly
 * so it is current (Continue watching changes after watching something).
 */
export function useData<T>(key: string, load: () => Promise<T>): { data: T | undefined; error: string } {
  const [data, setData] = useState<T | undefined>(() => cache.get(key) as T | undefined);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setData(cache.get(key) as T | undefined);
    load().then(
      (d) => {
        cache.set(key, d);
        if (live) setData(d);
      },
      (e: Error) => {
        if (live && !cache.has(key)) setError(e.message);
      },
    );
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  return { data, error };
}

/** Puts focus back where it was on this screen (after Back), or on its first item. */
export function useRestoreFocus(ready: boolean) {
  const { route } = useApp();
  const done = useRef(false);
  useEffect(() => {
    if (!ready || done.current) return;
    done.current = true;
    // After the screen has laid out, so sizes are known.
    requestAnimationFrame(() => restoreFocus(route.focusKey, document.querySelector("[data-main]") ?? document));
  }, [ready, route.focusKey]);
}

// ── shared parts ────────────────────────────────────────────────────────

export const icons = {
  home: "M3 11l9-7 9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z",
  movie: "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4",
  show: "M5 6h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2zM8 3l4 3 4-3",
  star: "M12 3l2.6 5.6L20 9.5l-4 4 1 5.8-5-2.8-5 2.8 1-5.8-4-4 5.4-.9z",
  settings: "M12 9a3 3 0 1 0 0 6a3 3 0 1 0 0-6zM12 2v3M12 19v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M2 12h3M19 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1",
};

export function StrokeIcon({ d }: { d: string }) {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path d={d} />
    </svg>
  );
}

export function PlayIcon() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path d="M7 4l13 8-13 8z" />
    </svg>
  );
}

export function Monogram() {
  return (
    <svg viewBox="0 0 64 64" role="img" aria-label="Muncher">
      <path fill="#f5b83d" d="M6,54V10H18L32,30L46,10H49.2A11,11 0,0 0,57.95 17.8H58V54H47V28L32,48L17,28V54Z" />
    </svg>
  );
}

/** A 2:3 poster or a 16:9 card with its title under it; artwork-less titles show their name. */
export function CardView(props: {
  card: Card;
  wide?: boolean;
  image: string | null;
  focusKey: string;
  isDefault?: boolean;
  onOpen: () => void;
  onFocus?: () => void;
}) {
  const { card, wide, image } = props;
  const p = progress(card);
  const name = wide ? card.showTitle ?? card.title : card.title;
  return (
    <div
      className={`card ${wide ? "wide" : "poster"}`}
      data-focus=""
      data-key={props.focusKey}
      data-default={props.isDefault ? "" : undefined}
      tabIndex={-1}
      onClick={props.onOpen}
      onFocus={props.onFocus}
    >
      <div className="art">
        {image ? <img src={image} alt="" /> : <div className="fallback">{name}</div>}
        {p > 0 && (
          <div className="progress">
            <div style={{ width: `${p * 100}%` }} />
          </div>
        )}
      </div>
      <div className="name">{name}</div>
      <div className="line">{cardLine(card)}</div>
    </div>
  );
}

const videoKinds = ["movie", "show", "anime", "documentary"];

/** The left rail: Home and the person's video libraries, Sign out at the bottom. */
export function Rail({ current }: { current: string }) {
  const { api, go, session, signOut } = useApp();
  const { data: libraries } = useData<Library[]>("libraries", () => api.libraries());
  const [open, setOpen] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const update = () => setTimeout(() => setOpen(!!ref.current && ref.current.contains(document.activeElement)), 0);
  const entry = (key: string, label: string, icon: string, onClick: () => void) => (
    <div
      key={key}
      className={`entry${current === key ? " current" : ""}`}
      data-focus=""
      data-key={`rail-${key}`}
      data-default={current === key ? "" : undefined}
      tabIndex={-1}
      onClick={onClick}
    >
      <StrokeIcon d={icon} />
      {label}
    </div>
  );
  return (
    <>
      {open && <div className="rail-dim" />}
      <nav ref={ref} className={`rail${open ? " open" : ""}`} data-left-edge="" data-group="rail" onFocus={update} onBlur={update}>
        <div className="who">{session?.displayName}</div>
        {entry("home", "Home", icons.home, () => current !== "home" && go({ name: "home" }, true))}
        {(libraries ?? [])
          .filter((l) => videoKinds.indexOf(l.kind) >= 0)
          .map((l) =>
            entry(l.id, l.name, l.kind === "movie" ? icons.movie : l.kind === "show" ? icons.show : icons.star, () =>
              current !== l.id && go({ name: "library", id: l.id, title: l.name }, current !== "home"),
            ),
          )}
        <div className="bottom">{entry("signout", "Sign out", icons.settings, () => setConfirm(true))}</div>
      </nav>
      {confirm && <SignOutDialog onKeep={() => setConfirm(false)} onSignOut={signOut} />}
    </>
  );
}

function SignOutDialog({ onKeep, onSignOut }: { onKeep: () => void; onSignOut: () => void }) {
  useEffect(() => {
    requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-trap]") ?? document));
  }, []);
  return (
    <>
      <div className="dialog-dim" />
      <div className="dialog" data-trap="">
        <h1 className="page-heading" style={{ fontSize: 44 }}>Sign out of Muncher on this TV?</h1>
        <p className="body">You will need a new code or your password to sign in again.</p>
        <div>
          <div className="btn" data-focus="" data-default="" tabIndex={-1} onClick={onKeep}>
            Stay signed in
          </div>
          <div className="btn" data-focus="" tabIndex={-1} onClick={onSignOut}>
            Sign out
          </div>
        </div>
      </div>
    </>
  );
}
