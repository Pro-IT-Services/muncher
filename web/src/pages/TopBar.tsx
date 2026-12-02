import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Logo, useDismiss } from "../components";
import { Link, useLocation } from "../router";
import { SearchBox } from "./Browse";
import { NotificationBell } from "./Notifications";
import { t } from "../i18n";

export type NavItem = { to: string; label: string; active: boolean };

/** The bar across the top: one line at every width. Places that do not fit
 *  go under "More"; on a phone everything is under "Menu". */
export function TopBar(props: { items: NavItem[]; account: NavItem[]; userName: string; search: string; onSignOut: () => void }) {
  const { path } = useLocation();
  const [sheet, setSheet] = useState(false);
  // Going somewhere closes the phone menu.
  useEffect(() => setSheet(false), [path]);
  useEffect(() => {
    if (!sheet) return;
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const key = (e: KeyboardEvent) => e.key === "Escape" && setSheet(false);
    document.addEventListener("keydown", key);
    return () => {
      document.body.style.overflow = overflow;
      document.removeEventListener("keydown", key);
    };
  }, [sheet]);

  return (
    <header className="topbar">
      <Link to="/" className="plain topbar-logo" aria-label={t("Muncher home")}>
        <Logo size={28} />
      </Link>
      <PriorityNav items={props.items} />
      <div className="topbar-tools">
        <div className="topbar-wide">
          <SearchBox initial={props.search} />
        </div>
        <NotificationBell />
        <div className="topbar-wide">
          <AccountMenu name={props.userName} items={props.account} onSignOut={props.onSignOut} />
        </div>
        <button
          className="nav-btn topbar-menu-btn"
          aria-expanded={sheet}
          aria-controls="topbar-sheet"
          onClick={() => setSheet((s) => !s)}
        >
          {sheet ? t("Close") : t("Menu")}
        </button>
      </div>
      {sheet && (
        <div className="topbar-sheet" id="topbar-sheet">
          <SearchBox initial={props.search} />
          <nav aria-label={t("Main")}>
            {props.items.map((i) => (
              <Link key={i.to} to={i.to} className={i.active ? "active" : ""} aria-current={i.active ? "page" : undefined}>
                {i.label}
              </Link>
            ))}
          </nav>
          <nav aria-label={t("Account")} className="topbar-sheet-account">
            <span className="muted small">{t("Signed in as {name}", { name: props.userName })}</span>
            {props.account.map((i) => (
              <Link key={i.to} to={i.to} className={i.active ? "active" : ""} aria-current={i.active ? "page" : undefined}>
                {i.label}
              </Link>
            ))}
            <button onClick={props.onSignOut}>{t("Sign out")}</button>
          </nav>
        </div>
      )}
    </header>
  );
}

/** The main places, as many as fit; the rest under "More". The active place
 *  is always shown in the bar. */
function PriorityNav({ items }: { items: NavItem[] }) {
  const navRef = useRef<HTMLElement>(null);
  const measureRef = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState(items.length);
  const [open, setOpen] = useState(false);
  const moreRef = useRef<HTMLDivElement>(null);
  useDismiss(moreRef, open, () => setOpen(false));
  const { path } = useLocation();
  useEffect(() => setOpen(false), [path]);

  const labels = items.map((i) => i.label).join("\n");
  useLayoutEffect(() => {
    const nav = navRef.current;
    const measure = measureRef.current;
    if (!nav || !measure) return;
    const calc = () => {
      // The hidden copy holds every link and then the More button.
      const widths = Array.from(measure.children, (c) => (c as HTMLElement).offsetWidth);
      const more = widths.pop() ?? 0;
      const gap = parseFloat(getComputedStyle(measure).columnGap) || 0;
      const room = nav.clientWidth;
      const all = widths.reduce((a, w) => a + w + gap, 0) - gap;
      if (all <= room) return setFit(widths.length);
      let used = more;
      let n = 0;
      for (; n < widths.length; n++) {
        if (used + gap + widths[n] > room) break;
        used += gap + widths[n];
      }
      setFit(n);
    };
    calc();
    const ro = new ResizeObserver(calc);
    ro.observe(nav);
    return () => ro.disconnect();
  }, [labels]);

  // Keep the place being looked at in the bar: it takes the last shown slot.
  let shown = items.slice(0, fit);
  let rest = items.slice(fit);
  const activeRest = rest.findIndex((i) => i.active);
  if (activeRest >= 0 && fit > 0) {
    const swapped = shown[fit - 1];
    shown = [...shown.slice(0, fit - 1), rest[activeRest]];
    rest = [swapped, ...rest.filter((_, k) => k !== activeRest)];
  }
  const restActive = rest.some((i) => i.active);

  return (
    <nav className="nav" ref={navRef} aria-label={t("Main")}>
      <div className="nav-measure" ref={measureRef} aria-hidden>
        {items.map((i) => (
          <span key={i.to} className="nav-link">
            {i.label}
          </span>
        ))}
        <span className="nav-link nav-more-btn">{t("More")}</span>
      </div>
      {shown.map((i) => (
        <Link
          key={i.to}
          to={i.to}
          className={i.active ? "nav-link active" : "nav-link"}
          aria-current={i.active ? "page" : undefined}
        >
          {i.label}
        </Link>
      ))}
      {rest.length > 0 && (
        <div className="nav-more" ref={moreRef}>
          <button
            className={restActive ? "nav-link nav-more-btn active" : "nav-link nav-more-btn"}
            aria-expanded={open}
            aria-haspopup="true"
            onClick={() => setOpen((o) => !o)}
          >
            {t("More")}
          </button>
          {open && (
            <div className="dropdown">
              {rest.map((i) => (
                <Link key={i.to} to={i.to} className={i.active ? "active" : ""} aria-current={i.active ? "page" : undefined}>
                  {i.label}
                </Link>
              ))}
            </div>
          )}
        </div>
      )}
    </nav>
  );
}

/** The signed-in user's name, opening their account pages and sign out. */
function AccountMenu(props: { name: string; items: NavItem[]; onSignOut: () => void }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useDismiss(ref, open, () => setOpen(false));
  const { path } = useLocation();
  useEffect(() => setOpen(false), [path]);
  const active = props.items.some((i) => i.active);
  return (
    <div className="nav-more" ref={ref}>
      <button
        className={active ? "nav-link nav-more-btn account-btn active" : "nav-link nav-more-btn account-btn"}
        aria-expanded={open}
        aria-haspopup="true"
        onClick={() => setOpen((o) => !o)}
      >
        <span className="avatar" aria-hidden>
          {initial(props.name)}
        </span>
        <span className="account-name">{props.name}</span>
      </button>
      {open && (
        <div className="dropdown">
          {props.items.map((i) => (
            <Link key={i.to} to={i.to} className={i.active ? "active" : ""} aria-current={i.active ? "page" : undefined}>
              {i.label}
            </Link>
          ))}
          <hr />
          <button onClick={props.onSignOut}>{t("Sign out")}</button>
        </div>
      )}
    </div>
  );
}

function initial(name: string) {
  const c = Array.from(name.trim())[0] ?? "?";
  return c.toLocaleUpperCase();
}
