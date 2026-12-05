import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "../api";
import { Alert, Backdrop, Field, Needs, ask, needs } from "../components";
import { relative } from "../format";
import { N_, t } from "../i18n";
import "../notify.css";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export type ChannelKind = "smtp" | "ntfy" | "gotify" | "discord" | "webhook";

type ChannelConfig = { url?: string; host?: string; port?: number; security?: "starttls" | "tls" | "none"; user?: string; from?: string; fromName?: string };

export type Channel = {
  id: string;
  kind: ChannelKind;
  name: string;
  enabled: boolean;
  shared: boolean;
  config: ChannelConfig;
  hasSecret: boolean;
  allowLocal: boolean;
  events: string[];
  lastStatus?: string;
  lastAt?: string;
};

export const KIND_NAMES: Record<ChannelKind, string> = {
  smtp: N_("E-mail"),
  ntfy: N_("ntfy"),
  gotify: N_("Gotify"),
  discord: N_("Discord"),
  webhook: N_("Webhook"),
};

/** What each event is called to people. */
export const EVENT_LABELS: Record<string, string> = {
  "library.new": N_("New titles"),
  "watchlist.arrived": N_("A title on my watchlist arrived"),
  "request.approved": N_("My request was approved"),
  "request.declined": N_("My request was declined"),
  "request.available": N_("A title I asked for is available"),
  "issue.comment": N_("A reply to a problem I reported"),
  "issue.resolved": N_("A problem I reported was fixed"),
  announcement: N_("Announcements from the admins"),
  "server.problem": N_("Server problems (a failed task, a folder that cannot be reached)"),
  "admin.request": N_("New requests from people"),
  "admin.issue": N_("Problems people report"),
  "admin.library": N_("Duplicates found in the library"),
};

/** Only these may go to a channel everyone behind shares: nothing a person wrote is in them. */
const SHARED_EVENTS = ["server.problem", "announcement"];

/** Outgoing channels (e-mail, ntfy, Gotify, Discord, webhook) and announcements. */
export function NotifyPanel() {
  return (
    <>
      <ChannelsPanel />
      <AnnouncePanel />
    </>
  );
}

function ChannelsPanel() {
  const [list, setList] = useState<Channel[]>([]);
  const [editing, setEditing] = useState<Channel | "new" | null>(null);
  const [error, setError] = useState("");
  const [results, setResults] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [busy, setBusy] = useState("");

  const load = useCallback(() => {
    api
      .get<Channel[]>("/api/v1/admin/notify/channels")
      .then(setList)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);

  async function test(c: Channel) {
    setBusy(c.id);
    setResults((r) => ({ ...r, [c.id]: { ok: true, text: "…" } }));
    try {
      await api.post(`/api/v1/admin/notify/channels/${c.id}/test`);
      setResults((r) => ({ ...r, [c.id]: { ok: true, text: c.shared ? t("Sent.") : t("Sent to your own address or topic.") } }));
    } catch (e) {
      setResults((r) => ({ ...r, [c.id]: { ok: false, text: message(e) } }));
    } finally {
      setBusy("");
      load();
    }
  }

  async function remove(c: Channel) {
    if (!(await ask(t("Remove {name}? People who chose it stop getting messages over it.", { name: c.name })))) return;
    try {
      await api.del(`/api/v1/admin/notify/channels/${c.id}`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <h2>{t("Notification channels")}</h2>
      <p className="muted small">
        {t(
          "Besides the bell in the app, Muncher can send news by e-mail and ntfy to each person (they choose what they want under Account), and admin alerts and announcements to a shared place: Gotify, Discord or a webhook.",
        )}
      </p>
      <Alert>{error}</Alert>
      {list.length === 0 ? (
        <p className="muted small">{t("No channels yet: people only get notifications in the app.")}</p>
      ) : (
        <ul className="list">
          {list.map((c) => (
            <li key={c.id} className="channel-row">
              <div className="grow">
                <strong>{c.name}</strong> <span className="badge muted-badge">{t(KIND_NAMES[c.kind])}</span>{" "}
                {c.shared && <span className="badge">{t("Shared")}</span>} {!c.enabled && <span className="badge warn-badge">{t("Off")}</span>}{" "}
                {c.allowLocal && <span className="badge warn-badge">{t("Local network allowed")}</span>}
                <div className="muted small path">{c.kind === "smtp" ? `${c.config.host}:${c.config.port} (${c.config.security})` : (c.config.url ?? t("Webhook address stored, hidden"))}</div>
                {c.lastStatus && (
                  <div className={c.lastStatus === "ok" ? "muted small" : "small error"}>
                    {c.lastStatus === "ok" ? t("Last send worked") : t("Last send failed: {error}", { error: c.lastStatus })}
                    {c.lastAt && <> · {relative(c.lastAt)}</>}
                  </div>
                )}
                {results[c.id] && <div className={results[c.id].ok ? "small" : "small error"}>{results[c.id].text}</div>}
              </div>
              <button className="small" disabled={busy === c.id} onClick={() => void test(c)}>
                {t("Send test")}
              </button>
              <button className="small" onClick={() => setEditing(c)}>
                {t("Edit")}
              </button>
              <button className="small danger" onClick={() => void remove(c)}>
                {t("Remove")}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="actions">
        <button onClick={() => setEditing("new")}>{t("Add a channel")}</button>
      </div>
      {editing && (
        <ChannelDialog
          channel={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            load();
          }}
        />
      )}
    </section>
  );
}

const SECRET_LABELS: Record<ChannelKind, string> = {
  smtp: N_("Password"),
  ntfy: N_("Access token (optional)"),
  gotify: N_("Application token"),
  discord: N_("Webhook address"),
  webhook: N_("Signing key (optional)"),
};

const SECRET_HINTS: Record<ChannelKind, string> = {
  smtp: N_("Of the mail account. Stored encrypted, never shown again."),
  ntfy: N_("Only for a server that needs a sign-in. Stored encrypted, never shown again."),
  gotify: N_("In Gotify: Apps, then the token of the app. Stored encrypted, never shown again."),
  discord: N_("In Discord: channel settings, Integrations, Webhooks, Copy Webhook URL. Anyone with it can post, so it is stored encrypted and never shown again."),
  webhook: N_("With a key, each body is signed: X-Muncher-Signature is sha256= and the HMAC-SHA256 of the body. Stored encrypted, never shown again."),
};

function ChannelDialog({ channel, onClose, onSaved }: { channel: Channel | null; onClose: () => void; onSaved: () => void }) {
  const [kind, setKind] = useState<ChannelKind>(channel?.kind ?? "smtp");
  const [name, setName] = useState(channel?.name ?? "");
  const [cfg, setCfg] = useState<ChannelConfig>(channel?.config ?? { security: "starttls", port: 587 });
  const [secret, setSecret] = useState("");
  const [removeSecret, setRemoveSecret] = useState(false);
  const [allowLocal, setAllowLocal] = useState(channel?.allowLocal ?? false);
  const [enabled, setEnabled] = useState(channel?.enabled ?? true);
  const [events, setEvents] = useState<string[]>(channel?.events ?? []);
  const [allowed, setAllowed] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const shared = kind === "gotify" || kind === "discord" || kind === "webhook";

  useEffect(() => {
    // What a channel may carry: personal channels any event, shared ones only
    // alerts and announcements.
    const personal = Object.keys(EVENT_LABELS);
    const list = shared ? SHARED_EVENTS : personal;
    setAllowed(list);
    setEvents((cur) => (cur.length === 0 ? list : cur.filter((e) => list.includes(e))));
  }, [shared]);

  const addressChanged = !!channel && (channel.kind === "smtp" ? channel.config.host !== cfg.host || channel.config.port !== cfg.port || channel.config.security !== cfg.security : channel.kind !== "discord" && channel.config.url !== cfg.url);
  const secretRequired = (kind === "gotify" || kind === "discord") && !channel?.hasSecret;
  const missing = needs(
    !name.trim() && t("Give the channel a name."),
    kind === "smtp" && !cfg.host?.trim() && t("Enter the mail server."),
    kind === "smtp" && !cfg.from?.trim() && t("Enter the sender's address."),
    kind !== "smtp" && kind !== "discord" && !cfg.url?.trim() && t("Enter the address."),
    secretRequired && !secret.trim() && t("Enter the {what}.", { what: t(SECRET_LABELS[kind]).toLowerCase() }),
    kind === "smtp" && !!cfg.user && (!channel?.hasSecret || removeSecret) && !secret && t("Enter the password."),
    addressChanged && channel?.hasSecret && !secret && !removeSecret && t("The address changed: enter the password, token or key again, or remove the stored one."),
  );

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const body: Record<string, unknown> = { kind, name: name.trim(), config: kind === "discord" ? {} : cfg, allowLocal, enabled, events };
    if (secret.trim()) body.secret = secret.trim();
    else if (removeSecret) body.secret = ""; // an empty secret removes the stored one
    try {
      if (channel) await api.put(`/api/v1/admin/notify/channels/${channel.id}`, body);
      else await api.post("/api/v1/admin/notify/channels", body);
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  const set = (patch: Partial<ChannelConfig>) => setCfg({ ...cfg, ...patch });
  return (
    <Backdrop onClose={onClose}>
      <form className="card modal modal-wide" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={t("Notification channel")}>
        <h2>{channel ? t("Edit {name}", { name: channel.name }) : t("Add a channel")}</h2>
        {!channel && (
          <Field label={t("Kind")}>
            <select
              value={kind}
              onChange={(e) => {
                const k = e.target.value as ChannelKind;
                setKind(k);
                setCfg(k === "smtp" ? { security: "starttls", port: 587 } : {});
                setSecret("");
              }}
            >
              {(Object.keys(KIND_NAMES) as ChannelKind[]).map((k) => (
                <option key={k} value={k}>
                  {t(KIND_NAMES[k])}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label={t("Name")}>
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder={t(KIND_NAMES[kind])} />
        </Field>
        {kind === "smtp" && (
          <>
            <div className="grid2">
              <Field label={t("Mail server")} hint={t("e.g. smtp.example.com")}>
                <input value={cfg.host ?? ""} onChange={(e) => set({ host: e.target.value })} spellCheck={false} />
              </Field>
              <Field label={t("Port")}>
                <input type="number" min={1} max={65535} value={cfg.port ?? ""} onChange={(e) => set({ port: Number(e.target.value) })} />
              </Field>
              <Field label={t("Security")} hint={t("STARTTLS (usually port 587) or TLS from the start (usually port 465). Without encryption no password is sent.")}>
                <select
                  value={cfg.security ?? "starttls"}
                  onChange={(e) => {
                    const s = e.target.value as "starttls" | "tls" | "none";
                    set({ security: s, port: { starttls: 587, tls: 465, none: 25 }[s] });
                  }}
                >
                  <option value="starttls">STARTTLS</option>
                  <option value="tls">TLS</option>
                  <option value="none">{t("None")}</option>
                </select>
              </Field>
              <Field label={t("User name")} hint={t("Leave empty if the server needs no sign-in.")}>
                <input value={cfg.user ?? ""} onChange={(e) => set({ user: e.target.value })} autoComplete="off" spellCheck={false} />
              </Field>
              <Field label={t("Sender address")}>
                <input type="email" value={cfg.from ?? ""} onChange={(e) => set({ from: e.target.value })} />
              </Field>
              <Field label={t("Sender name")}>
                <input value={cfg.fromName ?? ""} onChange={(e) => set({ fromName: e.target.value })} maxLength={100} placeholder="Muncher" />
              </Field>
            </div>
          </>
        )}
        {(kind === "ntfy" || kind === "gotify" || kind === "webhook") && (
          <Field
            label={t("Address")}
            hint={kind === "ntfy" ? t("e.g. https://ntfy.sh or your own server") : kind === "gotify" ? t("e.g. http://192.168.1.10:8080") : t("Receives a JSON POST per message")}
          >
            <input value={cfg.url ?? ""} onChange={(e) => set({ url: e.target.value })} spellCheck={false} />
          </Field>
        )}
        {(kind !== "smtp" || !!cfg.user) && (
          <Field label={channel?.hasSecret ? t("Replace: {what}", { what: t(SECRET_LABELS[kind]).toLowerCase() }) : t(SECRET_LABELS[kind])} hint={t(SECRET_HINTS[kind])}>
            <input
              type="password"
              value={secret}
              onChange={(e) => {
                setSecret(e.target.value);
                if (e.target.value) setRemoveSecret(false);
              }}
              autoComplete="new-password"
              spellCheck={false}
              placeholder={removeSecret ? t("will be removed") : channel?.hasSecret ? t("unchanged") : ""}
            />
          </Field>
        )}
        {!!channel?.hasSecret && !secretRequired && kind !== "gotify" && kind !== "discord" && (kind !== "smtp" || !cfg.user) && (
          <label className="check">
            <input
              type="checkbox"
              checked={removeSecret}
              onChange={(e) => {
                setRemoveSecret(e.target.checked);
                if (e.target.checked) setSecret("");
              }}
            />{" "}
            {t("Remove the stored {what} when saving", { what: t(SECRET_LABELS[kind]).toLowerCase() })}
          </label>
        )}
        {kind === "ntfy" && <p className="muted small">{t("Each person enters their own topic under Account. On a public server anyone who knows a topic can read it, so topics should be hard to guess.")}</p>}
        {shared && <p className="muted small">{t("One destination for everyone: it carries only server problems and announcements. New requests, reported issues and news about titles go only to people's own e-mail or ntfy, because they hold what people wrote.")}</p>}
        <fieldset className="notify-events">
          <legend className="small">{t("What this channel may carry")}</legend>
          {allowed.map((ev) => (
            <label key={ev} className="check">
              <input type="checkbox" checked={events.includes(ev)} onChange={(e) => setEvents(e.target.checked ? [...events, ev] : events.filter((x) => x !== ev))} /> {t(EVENT_LABELS[ev] ?? ev)}
            </label>
          ))}
        </fieldset>
        <label className="check">
          <input type="checkbox" checked={allowLocal} onChange={(e) => setAllowLocal(e.target.checked)} /> {t("Allow the local network")}
        </label>
        <p className="muted small">
          {t("Muncher refuses addresses on private networks (192.168.x.x, 10.x.x.x, this machine) unless you allow it here, for a server of your own at home. Cloud metadata addresses are always refused.")}
        </p>
        <label className="check">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> {t("Switched on")}
        </label>
        <Alert>{error}</Alert>
        <Needs list={missing} />
        <div className="actions">
          <button className="primary" disabled={busy || missing.length > 0}>
            {t("Save")}
          </button>
          <button type="button" onClick={onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Backdrop>
  );
}

type Person = { id: string; username: string; displayName: string; disabled: boolean };

function AnnouncePanel() {
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [audience, setAudience] = useState<"all" | "users" | "watching">("all");
  const [people, setPeople] = useState<Person[]>([]);
  const [chosen, setChosen] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api
      .get<{ users: Person[] }>("/api/v1/admin/users")
      .then((r) => setPeople(r.users.filter((u) => !u.disabled)))
      .catch(() => undefined);
  }, []);

  const missing = needs(!title.trim() && t("Write a title."), audience === "users" && chosen.length === 0 && t("Choose who to tell."));

  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNote("");
    try {
      const r = await api.post<{ recipients: number; watching: number }>("/api/v1/admin/announcements", {
        title: title.trim(),
        body: body.trim(),
        audience,
        userIds: audience === "users" ? chosen : undefined,
      });
      setNote(
        r.recipients === 0
          ? t("Nobody to tell: no one is watching right now.")
          : t("Sent to {n} people, {w} of them watching now.", { n: r.recipients, w: r.watching }),
      );
      setTitle("");
      setBody("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel">
      <h2>{t("Announcement")}</h2>
      <p className="muted small">
        {t("A message for people on this server. It appears in their notifications; people watching right now also see a banner over the player. Channels people chose for announcements send it on.")}
      </p>
      <form onSubmit={send}>
        <Field label={t("Title")}>
          <input value={title} onChange={(e) => setTitle(e.target.value)} maxLength={100} />
        </Field>
        <Field label={t("Message (optional)")} hint={t("{n} of 1000 characters", { n: body.length })}>
          <textarea value={body} onChange={(e) => setBody(e.target.value)} maxLength={1000} rows={3} />
        </Field>
        <fieldset className="notify-events">
          <legend className="small">{t("Who")}</legend>
          <label className="check">
            <input type="radio" name="audience" checked={audience === "all"} onChange={() => setAudience("all")} /> {t("Everyone")}
          </label>
          <label className="check">
            <input type="radio" name="audience" checked={audience === "watching"} onChange={() => setAudience("watching")} /> {t("People watching now")}
          </label>
          <label className="check">
            <input type="radio" name="audience" checked={audience === "users"} onChange={() => setAudience("users")} /> {t("Chosen people")}
          </label>
        </fieldset>
        {audience === "users" && (
          <div className="notify-people">
            {people.map((p) => (
              <label key={p.id} className="check">
                <input type="checkbox" checked={chosen.includes(p.id)} onChange={(e) => setChosen(e.target.checked ? [...chosen, p.id] : chosen.filter((x) => x !== p.id))} /> {p.displayName}{" "}
                <span className="muted small">{p.username}</span>
              </label>
            ))}
          </div>
        )}
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <Needs list={missing} />
        <button className="primary" disabled={busy || missing.length > 0}>
          {t("Send announcement")}
        </button>
      </form>
    </section>
  );
}
