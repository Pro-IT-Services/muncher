import { useEffect, useState, type FormEvent } from "react";
import { XIcon } from "@phosphor-icons/react";
import { api } from "../api";
import { Alert, Field } from "../components";
import { useLiveEvent } from "../events";
import { t } from "../i18n";
import { EVENT_LABELS, KIND_NAMES, type ChannelKind } from "./AdminNotify";
import "../notify.css";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type PersonChannel = { id: string; kind: ChannelKind; name: string; events: string[] };
type Prefs = {
  email: string;
  ntfyTopic: string;
  routes: Record<string, string[]>;
  channels: PersonChannel[];
  events: string[];
  emailVerified: boolean;
  verificationPending: boolean;
};

/** Account: where news also goes (e-mail, ntfy) and which events go where.
 *  Shown only when an admin has set up a channel. */
export function NotifyPrefsPanel() {
  const [p, setP] = useState<Prefs | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [saved, setSaved] = useState(""); // the address as stored
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api
      .get<Prefs>("/api/v1/me/notify")
      .then((v) => {
        setP(v);
        setSaved(v.email);
      })
      .catch(() => undefined);
  }, []);
  if (!p || p.channels.length === 0) return null;

  const hasMail = p.channels.some((c) => c.kind === "smtp");
  const hasNtfy = p.channels.some((c) => c.kind === "ntfy");

  const toggle = (ev: string, id: string, on: boolean) => {
    const cur = p.routes[ev] ?? [];
    setP({ ...p, routes: { ...p.routes, [ev]: on ? [...cur, id] : cur.filter((x) => x !== id) } });
  };

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!p) return;
    setError("");
    setNote("");
    try {
      const v = await api.put<Prefs>("/api/v1/me/notify", { email: p.email, ntfyTopic: p.ntfyTopic, routes: p.routes });
      setP(v);
      setSaved(v.email);
      setCode("");
      setNote(t("Saved."));
    } catch (err) {
      setError(message(err));
    }
  }

  // Sending a code or checking one changes only the verification state, not
  // what is being edited in the form.
  async function verify(path: string, body?: object) {
    setError("");
    setNote("");
    setBusy(true);
    try {
      const v = await api.post<Prefs>(path, body ?? {});
      setP((cur) => (cur ? { ...cur, emailVerified: v.emailVerified, verificationPending: v.verificationPending } : v));
      if (path.endsWith("/send")) setNote(t("A code was sent to {email}. It works for 24 hours.", { email: saved }));
      else {
        setCode("");
        setNote(t("Address verified."));
      }
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const addressSaved = hasMail && saved !== "" && p.email === saved;

  return (
    <section className="panel">
      <h2>{t("Notifications by e-mail and ntfy")}</h2>
      <p className="muted small">{t("The bell in the app always shows everything. Here you choose what is also sent to you, and where.")}</p>
      <form onSubmit={save}>
        {hasMail && (
          <Field label={t("Your e-mail address")}>
            <input type="email" value={p.email} onChange={(e) => setP({ ...p, email: e.target.value })} maxLength={254} autoComplete="email" />
          </Field>
        )}
        {hasMail && p.email !== "" && p.email !== saved && <p className="muted small">{t("Save to use this address. It has to be verified before anything is sent to it.")}</p>}
        {addressSaved && p.emailVerified && <p className="small">{t("This address is verified.")}</p>}
        {addressSaved && !p.emailVerified && (
          <div className="notify-verify">
            <p className="muted small">{t("Nothing is sent to this address until you confirm it. We e-mail you a six-digit code; enter it here.")}</p>
            <div className="row">
              <button type="button" disabled={busy} onClick={() => verify("/api/v1/me/notify/verify/send")}>
                {p.verificationPending ? t("Send a new code") : t("Send code")}
              </button>
              {p.verificationPending && (
                <>
                  <input
                    value={code}
                    onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    aria-label={t("Code from the e-mail")}
                    placeholder="123456"
                    maxLength={6}
                  />
                  <button type="button" className="primary" disabled={busy || code.length !== 6} onClick={() => verify("/api/v1/me/notify/verify", { code })}>
                    {t("Verify")}
                  </button>
                </>
              )}
            </div>
          </div>
        )}
        {hasNtfy && (
          <Field label={t("Your ntfy topic")} hint={t("Letters, digits, - and _. On a public ntfy server anyone who knows the topic can read it: make it hard to guess.")}>
            <input value={p.ntfyTopic} onChange={(e) => setP({ ...p, ntfyTopic: e.target.value })} maxLength={64} spellCheck={false} autoCapitalize="off" />
          </Field>
        )}
        <div className="notify-table" role="group" aria-label={t("What is sent where")}>
          {p.events.map((ev) => {
            const cs = p.channels.filter((c) => c.events.includes(ev));
            if (cs.length === 0) return null;
            return (
              <div key={ev} className="notify-line">
                <span className="notify-event">{t(EVENT_LABELS[ev] ?? ev)}</span>
                {cs.map((c) => (
                  <label key={c.id} className="check">
                    <input type="checkbox" checked={(p.routes[ev] ?? []).includes(c.id)} onChange={(e) => toggle(ev, c.id, e.target.checked)} />{" "}
                    {c.name === t(KIND_NAMES[c.kind]) ? c.name : `${c.name} (${t(KIND_NAMES[c.kind])})`}
                  </label>
                ))}
              </div>
            );
          })}
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          {t("Save")}
        </button>
      </form>
    </section>
  );
}

type Banner = { id: string; title: string; body?: string };

/** An admin's announcement over the player, for the people watching when it is sent. */
export function AnnouncementBanner() {
  const [shown, setShown] = useState<Banner | null>(null);
  useLiveEvent<Banner>("announcement", (a) => setShown(a));
  useEffect(() => {
    if (!shown) return;
    const timer = setTimeout(() => setShown(null), 20000);
    return () => clearTimeout(timer);
  }, [shown]);
  if (!shown) return null;
  return (
    <div className="announcement-banner" role="status">
      <div>
        <strong>{shown.title}</strong>
        {shown.body && <div className="small">{shown.body}</div>}
      </div>
      <button type="button" className="icon-btn" aria-label={t("Close")} onClick={() => setShown(null)}>
        <XIcon aria-hidden />
      </button>
    </div>
  );
}
