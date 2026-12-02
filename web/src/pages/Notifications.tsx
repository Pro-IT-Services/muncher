import { useCallback, useEffect, useRef, useState } from "react";
import { BellIcon } from "@phosphor-icons/react";
import { api } from "../api";
import { useLiveEvent } from "../events";
import { relative } from "../format";
import { navigate } from "../router";
import { t } from "../i18n";

type Note = { id: string; kind: string; title: string; body?: string; link?: string; createdAt: string; readAt?: string };

/** The bell in the top bar: new titles and, for admins, server problems. */
export function NotificationBell() {
  const [items, setItems] = useState<Note[]>([]);
  const [unread, setUnread] = useState(0);
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  const load = useCallback(() => {
    api
      .get<{ unread: number; items: Note[] }>("/api/v1/me/notifications?limit=20")
      .then((r) => {
        setItems(r.items);
        setUnread(r.unread);
      })
      .catch(() => undefined);
  }, []);
  useEffect(load, [load]);
  useLiveEvent("resync", load);
  useLiveEvent<Note>("notification", (n) => {
    setItems((cur) => [n, ...cur].slice(0, 20));
    setUnread((u) => u + 1);
  });

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) setOpen(false);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  function toggle() {
    const next = !open;
    setOpen(next);
    if (next && unread > 0) {
      setUnread(0);
      void api.post("/api/v1/me/notifications/read").catch(() => undefined);
    }
  }

  return (
    <div className="bell" ref={ref}>
      <button className="nav-btn" onClick={toggle} aria-label={unread ? t("Notifications, {n} new", { n: unread }) : t("Notifications")} aria-expanded={open}>
        <BellIcon aria-hidden />
        {unread > 0 && <span className="bell-count">{unread > 9 ? "9+" : unread}</span>}
      </button>
      {open && (
        <div className="bell-menu" role="dialog" aria-label={t("Notifications")}>
          {items.length === 0 && <p className="muted small">{t("Nothing new.")}</p>}
          <ul>
            {items.map((n) => (
              <li key={n.id} className={n.readAt ? "" : "unread"}>
                <button
                  className="bell-item"
                  onClick={() => {
                    setOpen(false);
                    if (n.link) navigate(n.link);
                  }}
                >
                  <strong className={n.kind === "server.problem" ? "error" : ""}>{n.title}</strong>
                  {n.body && <span className="small muted">{n.body}</span>}
                  <span className="small muted">{relative(n.createdAt)}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
