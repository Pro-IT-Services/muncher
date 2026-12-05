import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Device, type User } from "../api";
import { Alert, Field, ask } from "../components";
import { relative, when } from "../format";
import { LANGUAGES as UI_LANGUAGES, setLanguage, t, N_ } from "../i18n";
import { Link } from "../router";
import { DownloadsPanel } from "./Downloads";
import { NotifyPrefsPanel } from "./NotifyPrefs";
import { AppPasswordsPanel } from "./AppPasswords";
import { arrange, type Place } from "../nav";
import { ArrowDownIcon, ArrowUpIcon } from "@phosphor-icons/react";
import { DEFAULT_SUBTITLE_STYLE, type SubtitleStyle } from "../subtitleStyle";
import { SubtitleStyleEditor } from "./SubtitleStyleEditor";
import { qrMatrix, qrSVGPath } from "../qr";
import { allowedQualities, QUALITIES, qualityIndex } from "../quality";
import { SSOAccountPanel, SSOConfirm, useSSOStatus } from "./SSO";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** A whole number in a range; anything else is the nearer end. */
const clampInt = (s: string, lo: number, hi: number) => Math.min(hi, Math.max(lo, Math.round(Number(s)) || lo));

/** A number field that can be typed into: what is typed stays as it is until
 *  the field is left, while the form already holds the value clamped to the
 *  range (so Enter saves something valid). */
function IntInput({ value, min, max, onChange }: { value: number; min: number; max: number; onChange: (n: number) => void }) {
  const [text, setText] = useState(String(value));
  useEffect(() => setText((old) => (clampInt(old, min, max) === value ? old : String(value))), [value, min, max]);
  return (
    <input
      type="number"
      min={min}
      max={max}
      value={text}
      onChange={(e) => {
        setText(e.target.value);
        onChange(clampInt(e.target.value, min, max));
      }}
      onBlur={() => setText(String(clampInt(text, min, max)))}
    />
  );
}

export type Prefs = {
  audioLanguage: string;
  subtitleLanguage: string;
  subtitleMode: "off" | "forced" | "always";
  subtitleStyle: SubtitleStyle | null; // null: the server's look
  serverSubtitleStyle?: SubtitleStyle;
  /** What the player does in intros, recaps, credits and previews. */
  segmentSkip?: Record<"intro" | "recap" | "credits" | "preview", "auto" | "ask" | "off">;
  /** The whole watch order on anime pages; null: the server's default. */
  watchOrderList?: boolean | null;
  serverWatchOrderList?: boolean;
  /** Unwatched episodes show only their number, with a blurred still. */
  hideSpoilers?: boolean;
  /** Show pages list the episodes that aired and are not in the library. */
  showMissingEpisodes?: boolean;
  /** Episodes in a row before "Are you still watching?"; 0 never asks. */
  stillWatchingAfter?: number;
  /** Lengths of the jump buttons and keys, 5 to 60 s. */
  skipBackSeconds?: number;
  skipForwardSeconds?: number;
  /** Quality levels playback starts at, at home and outside ("" is original). */
  defaultQualityHome?: string;
  defaultQualityAway?: string;
  /** Ceilings an admin set for this person (read only; "" for none). */
  maxQualityHome?: string;
  maxQualityAway?: string;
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
          <TwoFactorPanel />
          <SSOAccountPanel />
        </div>
        <div className="stack">
          <Preferences />
          <NotifyPrefsPanel />
          <Devices />
          <AppPasswordsPanel />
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
  // An account single sign-on made has no password until one is set here.
  const sso = useSSOStatus();
  const first = sso.status?.hasPassword === false;
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setNote("");
    try {
      await api.post("/api/v1/me/password", { currentPassword: first ? "" : current, newPassword: next });
      setCurrent("");
      setNext("");
      setNote(first ? t("Password set. Your other devices were signed out.") : t("Password changed. Your other devices were signed out, and any single sign-on links removed."));
      sso.reload();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel">
      <h2>{t("Password")}</h2>
      <form onSubmit={save}>
        {first && sso.status ? (
          <SSOConfirm status={sso.status} />
        ) : (
          <Field label={t("Current password")}>
            <input type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} required />
          </Field>
        )}
        <Field
          label={t("New password")}
          hint={first ? t("At least 10 characters. Your other devices will be signed out.") : t("At least 10 characters. Your other devices will be signed out, and single sign-on links removed.")}
        >
          <input type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} required minLength={10} />
        </Field>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <button type="submit" className="primary">
          {first ? t("Set a password") : t("Change password")}
        </button>
      </form>
    </section>
  );
}

export type TwoFactorStatus = {
  enabled: boolean;
  recoveryCodesLeft: number;
  setupStarted: boolean;
  required: boolean;
  available: boolean;
};

/** Two-factor sign-in: a code from an authenticator app at each sign-in. */
export function TwoFactorPanel({ onChanged }: { onChanged?: () => void }) {
  const [st, setSt] = useState<TwoFactorStatus | null>(null);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [setup, setSetup] = useState<{ secret: string; uri: string } | null>(null);
  const [codes, setCodes] = useState<string[]>([]);
  const [error, setError] = useState("");
  // Without a password (an account single sign-on made), a confirmation at
  // the provider stands in for it.
  const sso = useSSOStatus();
  const noPassword = sso.status?.hasPassword === false;
  const passwordField = (required: boolean) =>
    noPassword && sso.status ? (
      <SSOConfirm status={sso.status} />
    ) : (
      <Field label={t("Password")}>
        <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required={required} />
      </Field>
    );
  const load = useCallback(() => {
    api
      .get<TwoFactorStatus>("/api/v1/me/2fa")
      .then(setSt)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);

  async function run(f: () => Promise<void>) {
    setError("");
    try {
      await f();
    } catch (err) {
      setError(message(err));
    }
  }
  const begin = (e: FormEvent) => {
    e.preventDefault();
    void run(async () => {
      setSetup(await api.post<{ secret: string; uri: string }>("/api/v1/me/2fa/setup", { password }));
      setPassword("");
      setCodes([]);
    });
  };
  const confirm = (e: FormEvent) => {
    e.preventDefault();
    void run(async () => {
      const r = await api.post<{ recoveryCodes: string[] }>("/api/v1/me/2fa/enable", { code });
      setCodes(r.recoveryCodes);
      setSetup(null);
      setCode("");
      load();
      onChanged?.();
    });
  };
  const renew = () =>
    run(async () => {
      const r = await api.post<{ recoveryCodes: string[] }>("/api/v1/me/2fa/recovery", { password, code });
      setCodes(r.recoveryCodes);
      setPassword("");
      setCode("");
      load();
    });
  const turnOff = () =>
    run(async () => {
      await api.post("/api/v1/me/2fa/disable", { password, code });
      setPassword("");
      setCode("");
      setCodes([]);
      load();
      onChanged?.();
    });

  if (!st) return <Alert>{error}</Alert>;
  const qr = setup ? qrMatrix(setup.uri) : null;
  return (
    <section className="panel">
      <h2>{t("Two-factor sign-in")}</h2>
      <p className="muted small">{t("When you sign in, Muncher also asks for a code from an authenticator app on your phone.")}</p>
      {st.required && !st.enabled && <Alert kind="info">{t("Administrators must turn it on to use the admin pages.")}</Alert>}
      {!st.available && <Alert kind="info">{t("This server cannot offer two-factor sign-in: it has no secret key.")}</Alert>}
      {codes.length > 0 && (
        <>
          <Alert kind="ok">{t("Keep these recovery codes somewhere safe. Each one signs you in once, if you lose your phone.")}</Alert>
          <pre className="recovery-codes">{codes.join("\n")}</pre>
        </>
      )}
      {st.available && !st.enabled && !setup && (
        <form onSubmit={begin}>
          {passwordField(true)}
          <Alert>{error}</Alert>
          <button type="submit" className="primary">
            {t("Set up")}
          </button>
        </form>
      )}
      {setup && (
        <form onSubmit={confirm}>
          <p>{t("Scan this with your authenticator app, or type in the key:")}</p>
          {qr && (
            <a href={setup.uri} className="qr" aria-label={t("Two-factor sign-in")}>
              <svg viewBox={`0 0 ${qr.length + 8} ${qr.length + 8}`} width={(qr.length + 8) * 5} role="img">
                <rect width="100%" height="100%" fill="#fff" />
                <path d={qrSVGPath(qr)} fill="#000" />
              </svg>
            </a>
          )}
          <p>
            <code className="secret">{setup.secret.replace(/(.{4})/g, "$1 ").trim()}</code>
          </p>
          <Field label={t("Code from the app")}>
            <input inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} required />
          </Field>
          <Alert>{error}</Alert>
          <div className="actions">
            <button type="button" onClick={() => setSetup(null)}>
              {t("Cancel")}
            </button>
            <button type="submit" className="primary">
              {t("Turn on")}
            </button>
          </div>
        </form>
      )}
      {st.enabled && (
        <form onSubmit={(e) => e.preventDefault()}>
          <p>
            {t("Two-factor sign-in is on.")} {t("Recovery codes left: {n}", { n: st.recoveryCodesLeft })}
          </p>
          {passwordField(false)}
          <Field label={t("Code from the app, or a recovery code")}>
            <input autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} />
          </Field>
          <Alert>{error}</Alert>
          <div className="actions">
            <button type="button" onClick={() => void renew()} disabled={(!password && !noPassword) || !code}>
              {t("New recovery codes")}
            </button>
            <button type="button" className="danger" onClick={() => void turnOff()} disabled={(!password && !noPassword) || !code}>
              {t("Turn off")}
            </button>
          </div>
        </form>
      )}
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
        <h3 className="subhead">{t("Shows")}</h3>
        <label className="check">
          <input type="checkbox" checked={!!prefs.hideSpoilers} onChange={(e) => setPrefs({ ...prefs, hideSpoilers: e.target.checked })} />{" "}
          {t("Hide spoilers")}
        </label>
        <p className="muted small">
          {t("Episodes you have not watched show only their number, and their picture is blurred.")}
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={!!prefs.showMissingEpisodes}
            onChange={(e) => setPrefs({ ...prefs, showMissingEpisodes: e.target.checked })}
          />{" "}
          {t("Show missing episodes")}
        </label>
        <p className="muted small">{t("Show pages list the episodes that have aired but are not in the library.")}</p>
        <h3 className="subhead">{t("Player")}</h3>
        <div className="grid2">
          <Field label={t("Ask “Are you still watching?” after this many episodes in a row (0: never)")}>
            <IntInput min={0} max={20} value={prefs.stillWatchingAfter ?? 3} onChange={(n) => setPrefs({ ...prefs, stillWatchingAfter: n })} />
          </Field>
        </div>
        <div className="grid2">
          <Field label={t("Skip back (seconds)")}>
            <IntInput min={5} max={60} value={prefs.skipBackSeconds ?? 10} onChange={(n) => setPrefs({ ...prefs, skipBackSeconds: n })} />
          </Field>
          <Field label={t("Skip forward (seconds)")}>
            <IntInput min={5} max={60} value={prefs.skipForwardSeconds ?? 10} onChange={(n) => setPrefs({ ...prefs, skipForwardSeconds: n })} />
          </Field>
        </div>
        <div className="grid2">
          {(
            [
              { label: N_("Quality at home"), key: "defaultQualityHome", ceiling: prefs.maxQualityHome },
              { label: N_("Quality away from home"), key: "defaultQualityAway", ceiling: prefs.maxQualityAway },
            ] as const
          ).map(({ label, key, ceiling }) => (
            <Field key={key} label={t(label)} hint={ceiling ? t("The most the admin allows you here: {level}", { level: t(QUALITIES[qualityIndex(ceiling)].label) }) : undefined}>
              <select value={qualityIndex(prefs[key]) < qualityIndex(ceiling) ? ceiling || "original" : prefs[key] || "original"} onChange={(e) => setPrefs({ ...prefs, [key]: e.target.value === "original" ? "" : e.target.value })}>
                {allowedQualities(ceiling).map((q) => (
                  <option key={q.id} value={q.id}>
                    {t(q.label)}
                  </option>
                ))}
              </select>
            </Field>
          ))}
        </div>
        <p className="muted small">{t("Home is the local network. Playback starts at this quality; you can change it in the player.")}</p>
        <h3 className="subhead">{t("Anime")}</h3>
        <Field label={t("Full watch order on anime pages")}>
          <select
            value={prefs.watchOrderList == null ? "server" : prefs.watchOrderList ? "on" : "off"}
            onChange={(e) => setPrefs({ ...prefs, watchOrderList: e.target.value === "server" ? null : e.target.value === "on" })}
          >
            <option value="server">
              {prefs.serverWatchOrderList ? t("As set on this server (shown)") : t("As set on this server (hidden)")}
            </option>
            <option value="on">{t("Show")}</option>
            <option value="off">{t("Hide")}</option>
          </select>
        </Field>
        <p className="muted small">
          {t("Every series, film and special of the story in the order it came out, also the ones not in the library. The seasons row follows this order either way.")}
        </p>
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
