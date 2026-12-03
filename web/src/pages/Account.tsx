import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Device, type User } from "../api";
import { Alert, Field, ask } from "../components";
import { relative, when } from "../format";
import { LANGUAGES as UI_LANGUAGES, setLanguage, t, N_ } from "../i18n";
import { Link } from "../router";
import { DownloadsPanel } from "./Downloads";
import { arrange, type Place } from "../nav";
import { ArrowDownIcon, ArrowUpIcon } from "@phosphor-icons/react";
import { DEFAULT_SUBTITLE_STYLE, type SubtitleStyle } from "../subtitleStyle";
import { SubtitleStyleEditor } from "./SubtitleStyleEditor";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export type Prefs = {
  audioLanguage: string;
  subtitleLanguage: string;
  subtitleMode: "off" | "forced" | "always";
  subtitleStyle: SubtitleStyle | null; // null: the server's look
  serverSubtitleStyle?: SubtitleStyle;
  /** What the player does in intros, recaps, credits and previews. */
  segmentSkip?: Record<"intro" | "recap" | "credits" | "preview", "auto" | "ask" | "off">;
};

const SEGMENT_CHOICES: { kind: "intro" | "recap" | "credits" | "preview"; label: string }[] = [
  { kind: "intro", label: N_("Intros") },
  { kind: "recap", label: N_("Recaps") },
  { kind: "credits", label: N_("End credits") },
  { kind: "preview", label: N_("Previews of the next episode") },
];

export function AccountPage({ user, places, onChanged }: { user: User; places: Place[]; onChanged: () => void }) {
  return (
    <>
      <h1>{t("Your account")}</h1>
      <div className="columns">
        <div className="stack">
          <Profile user={user} onChanged={onChanged} />
          <TopBarPanel user={user} places={places} onChanged={onChanged} />
          <Password />
        </div>
        <div className="stack">
          <Preferences />
          <Devices />
        </div>
      </div>
      <DownloadsPanel />
      <h2 className="section-title">{t("What you watched")}</h2>
      <History />
    </>
  );
}

/** Which places the top bar shows, and in what order. */
function TopBarPanel({ user, places, onChanged }: { user: User; places: Place[]; onChanged: () => void }) {
  const [list, setList] = useState(() => arrange(places, user.nav).map((p) => p.id));
  const [hidden, setHidden] = useState(() => new Set(user.nav?.hidden ?? []));
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  // Libraries added or removed meanwhile.
  const ids = places.map((p) => p.id).join(" ");
  useEffect(() => setList(arrange(places, user.nav).map((p) => p.id)), [ids]); // eslint-disable-line react-hooks/exhaustive-deps
  const label = (id: string) => places.find((p) => p.id === id)?.label ?? id;

  function move(i: number, by: number) {
    const next = [...list];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    setList(next);
    setNote("");
  }
  function toggle(id: string, show: boolean) {
    const next = new Set(hidden);
    if (show) next.delete(id);
    else next.add(id);
    setHidden(next);
    setNote("");
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      // Hidden places of libraries no longer here are kept: they may come back.
      await api.patch("/api/v1/me", { nav: { order: list, hidden: [...hidden] } });
      setNote(t("Saved."));
      onChanged();
    } catch (err) {
      setError(message(err));
    }
  }
  async function reset() {
    setError("");
    try {
      await api.patch("/api/v1/me", { nav: { order: [], hidden: [] } });
      setList(arrange(places).map((p) => p.id));
      setHidden(new Set());
      setNote(t("Saved."));
      onChanged();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>{t("Top bar")}</h2>
      <p className="muted small">{t("Choose what the bar at the top shows, and in what order. Hidden places can still be reached from links.")}</p>
      <form onSubmit={save}>
        <ul className="place-list">
          {list.map((id, i) => (
            <li key={id}>
              <label className="check">
                <input type="checkbox" checked={!hidden.has(id)} onChange={(e) => toggle(id, e.target.checked)} />
                <span>{label(id)}</span>
              </label>
              <span className="place-moves">
                <button type="button" className="icon-btn" disabled={i === 0} onClick={() => move(i, -1)} aria-label={t("Move {name} up", { name: label(id) })} title={t("Move up")}>
                  <ArrowUpIcon aria-hidden />
                </button>
                <button type="button" className="icon-btn" disabled={i === list.length - 1} onClick={() => move(i, 1)} aria-label={t("Move {name} down", { name: label(id) })} title={t("Move down")}>
                  <ArrowDownIcon aria-hidden />
                </button>
              </span>
            </li>
          ))}
        </ul>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">{t("Save")}</button>
          <button type="button" onClick={() => void reset()}>
            {t("Reset")}
          </button>
        </div>
      </form>
    </section>
  );
}

function Profile({ user, onChanged }: { user: User; onChanged: () => void }) {
  const [name, setName] = useState(user.displayName);
  const [code, setCode] = useState(user.language);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      await api.patch("/api/v1/me", { displayName: name, ...(code ? { language: code } : {}) });
      if (code) await setLanguage(code);
      setNote(t("Saved."));
      onChanged();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>{t("Profile")}</h2>
      <form onSubmit={save}>
        <Field label={t("Display name")} hint={t("You sign in as {username}.", { username: user.username })}>
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
        </Field>
        <Field label={t("Language")} hint={t("For menus, and for titles and descriptions where they are translated.")}>
          <select value={code} onChange={(e) => setCode(e.target.value)}>
            {!code && <option value="">—</option>}
            {UI_LANGUAGES.map((l) => (
              <option key={l.code} value={l.code} lang={l.code}>
                {l.name === l.english ? l.name : `${l.name} (${l.english})`}
              </option>
            ))}
          </select>
        </Field>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          {t("Save")}
        </button>
      </form>
    </section>
  );
}

function Password() {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setNote("");
    try {
      await api.post("/api/v1/me/password", { currentPassword: current, newPassword: next });
      setCurrent("");
      setNext("");
      setNote(t("Password changed. Your other devices were signed out."));
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>{t("Password")}</h2>
      <form onSubmit={save}>
        <Field label={t("Current password")}>
          <input type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
        </Field>
        <Field label={t("New password")} hint={t("At least 10 characters. Your other devices will be signed out.")}>
          <input type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} required minLength={10} />
        </Field>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          {t("Change password")}
        </button>
      </form>
    </section>
  );
}

const LANGUAGES: [string, string][] = [
  ["", N_("The file's default")],
  ["en", N_("English")],
  ["sk", N_("Slovak")],
  ["cs", N_("Czech")],
  ["de", N_("German")],
  ["fr", N_("French")],
  ["es", N_("Spanish")],
  ["it", N_("Italian")],
  ["pl", N_("Polish")],
  ["hu", N_("Hungarian")],
  ["ja", N_("Japanese")],
];

function Preferences() {
  const [prefs, setPrefs] = useState<Prefs | null>(null);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    api.get<Prefs>("/api/v1/me/prefs").then(setPrefs).catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      setPrefs(await api.put<Prefs>("/api/v1/me/prefs", prefs));
      setNote(t("Saved. Used the next time you press play."));
    } catch (err) {
      setError(message(err));
    }
  }
  if (!prefs) return <Alert>{error}</Alert>;
  return (
    <section className="panel">
      <h2>{t("Playback")}</h2>
      <form onSubmit={save}>
        <Field label={t("Audio language")}>
          <select value={prefs.audioLanguage} onChange={(e) => setPrefs({ ...prefs, audioLanguage: e.target.value })}>
            {LANGUAGES.map(([code, name]) => (
              <option key={code} value={code}>
                {t(name)}
              </option>
            ))}
          </select>
        </Field>
        <div className="grid2">
          <Field label={t("Subtitles")}>
            <select value={prefs.subtitleMode} onChange={(e) => setPrefs({ ...prefs, subtitleMode: e.target.value as Prefs["subtitleMode"] })}>
              <option value="off">{t("Off")}</option>
              <option value="forced">{t("Only forced (signs, foreign dialogue)")}</option>
              <option value="always">{t("Always")}</option>
            </select>
          </Field>
          <Field label={t("Subtitle language")}>
            <select value={prefs.subtitleLanguage} onChange={(e) => setPrefs({ ...prefs, subtitleLanguage: e.target.value })}>
              {LANGUAGES.map(([code, name]) => (
                <option key={code} value={code}>
                  {code === "" ? t("Any") : t(name)}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field label={t("Subtitle look")}>
          <select
            value={prefs.subtitleStyle ? "own" : "server"}
            onChange={(e) =>
              setPrefs({ ...prefs, subtitleStyle: e.target.value === "own" ? { ...(prefs.serverSubtitleStyle ?? DEFAULT_SUBTITLE_STYLE) } : null })
            }
          >
            <option value="server">{t("As set on this server")}</option>
            <option value="own">{t("My own")}</option>
          </select>
        </Field>
        {prefs.subtitleStyle && <SubtitleStyleEditor value={prefs.subtitleStyle} onChange={(s) => setPrefs({ ...prefs, subtitleStyle: s })} />}
        <h3 className="subhead">{t("Intros and credits")}</h3>
        <p className="muted small">
          {t("Skipping by itself happens only where the server is sure; elsewhere you get a button. Credits of an episode lead to the next one.")}
        </p>
        <div className="grid2">
          {SEGMENT_CHOICES.map(({ kind, label }) => (
            <Field key={kind} label={t(label)}>
              <select
                value={prefs.segmentSkip?.[kind] ?? "ask"}
                onChange={(e) =>
                  setPrefs({
                    ...prefs,
                    segmentSkip: { intro: "ask", recap: "ask", credits: "ask", preview: "ask", ...prefs.segmentSkip, [kind]: e.target.value as "auto" | "ask" | "off" },
                  })
                }
              >
                <option value="ask">{t("Show a skip button")}</option>
                <option value="auto">{t("Skip by itself")}</option>
                <option value="off">{t("Do nothing")}</option>
              </select>
            </Field>
          ))}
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

function Devices() {
  const [devices, setDevices] = useState<Device[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<Device[]>("/api/v1/me/devices")
      .then(setDevices)
      .catch((e) => setError(String(e.message ?? e)));
  }, []);
  useEffect(load, [load]);

  async function remove(d: Device) {
    if (!(await ask(t("Sign out \"{name}\"? It will need to sign in again.", { name: d.name })))) return;
    try {
      await api.del(`/api/v1/me/devices/${encodeURIComponent(d.id)}`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Your devices")}</h2>
        <Link to="/link" className="button small">
          {t("Link a TV")}
        </Link>
      </div>
      <Alert>{error}</Alert>
      {devices === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : (
        <ul className="list">
          {devices.map((d) => (
            <li key={d.id}>
              <div className="grow">
                <strong>{d.name}</strong>
                {d.current && <span className="badge">{t("This device")}</span>}
                <div className="muted small">
                  {d.client} {d.clientVersion} · {t("last seen {when} from {ip}", { when: when(d.lastSeenAt), ip: d.lastIp })}
                </div>
              </div>
              {!d.current && (
                <button className="small" onClick={() => void remove(d)}>
                  {t("Sign out")}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

type Play = { id: string; itemId: string; itemTitle: string; showTitle?: string; startedAt: string; method: string };

function History() {
  const [plays, setPlays] = useState<Play[] | null>(null);
  useEffect(() => {
    api
      .get<Play[]>("/api/v1/me/history?limit=50")
      .then(setPlays)
      .catch(() => setPlays([]));
  }, []);
  if (plays === null) return <p className="muted">{t("Loading…")}</p>;
  if (plays.length === 0) return <p className="muted">{t("Nothing yet.")}</p>;
  return (
    <section className="panel">
      <ul className="list compact">
        {plays.map((p) => (
          <li key={p.id}>
            <span className="grow">
              <Link to={`/item/${p.itemId}`}>{p.showTitle ? `${p.showTitle} · ${p.itemTitle}` : p.itemTitle}</Link>
            </span>
            <span className="muted small">{relative(p.startedAt)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
