import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Library, type RequestRules } from "../api";
import { Alert, Backdrop, Field, ask } from "../components";
import { count, relative, reasonName } from "../format";
import { N_, t } from "../i18n";
import { Link } from "../router";
import { QUALITIES } from "../quality";
import { UserAppPasswords } from "./AppPasswords";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type AdminUser = {
  id: string;
  username: string;
  displayName: string;
  role: "owner" | "admin" | "user" | "child";
  disabled: boolean;
  allLibraries: boolean;
  libraryIds: string[];
  maxAge: number | null;
  maxContentRating?: string;
  blockUnrated: boolean;
  /** Ceilings on streaming quality, at home and outside; "" for none. */
  maxQualityHome?: string;
  maxQualityAway?: string;
  lastLoginAt?: string;
  devices: number;
  twoFactor?: boolean; // two-factor sign-in is on
};
/** canDownload: null follows the server's rule for the person's role. */
type UserRights = { canDownload: boolean | null; requireTwoFactor: boolean };
type AgeLimit = { age: number; label: string };

const ROLE: Record<string, string> = { owner: N_("Owner"), admin: N_("Admin"), user: N_("Adult"), child: N_("Child") };

export function PeoplePanel({ libraries, me }: { libraries: Library[]; me: { id: string; role: string } }) {
  const [users, setUsers] = useState<AdminUser[] | null>(null);
  const [limits, setLimits] = useState<AgeLimit[]>([]);
  const [editing, setEditing] = useState<AdminUser | "new" | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<{ users: AdminUser[]; ageLimits: AgeLimit[] }>("/api/v1/admin/users")
      .then((r) => {
        setUsers(r.users);
        setLimits(r.ageLimits);
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);

  const libName = (id: string) => libraries.find((l) => l.id === id)?.name ?? "?";
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("People")}</h2>
        <button className="small primary" onClick={() => setEditing("new")}>
          {t("Add person")}
        </button>
      </div>
      <Alert>{error}</Alert>
      <ul className="list">
        {(users ?? []).map((u) => (
          <li key={u.id}>
            <div className="grow">
              <strong>{u.displayName || u.username}</strong>
              <span className={u.role === "child" ? "badge" : "badge muted-badge"}>{t(ROLE[u.role])}</span>
              {u.disabled && <span className="badge warn-badge">{t("Disabled")}</span>}
              <div className="muted small">
                {u.role === "owner" || u.role === "admin"
                  ? t("Sees everything")
                  : [
                      u.allLibraries ? t("All libraries") : u.libraryIds.map(libName).join(", ") || t("No libraries"),
                      u.maxAge !== null ? t("up to {limit}", { limit: u.maxContentRating || t("age {age}", { age: u.maxAge }) }) : "",
                      u.maxAge !== null && u.blockUnrated ? t("no unrated titles") : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                {" · "}
                {u.lastLoginAt ? t("last signed in {when}", { when: relative(u.lastLoginAt) }) : t("never signed in")}
                {u.devices > 0 ? ` · ${count(u.devices, "device")}` : ""}
                {u.twoFactor ? ` · ${t("Two-factor sign-in")}` : ""}
              </div>
            </div>
            <button className="small" onClick={() => setEditing(u)}>
              {t("Edit")}
            </button>
          </li>
        ))}
      </ul>
      {editing && (
        <UserDialog
          user={editing === "new" ? null : editing}
          me={me}
          libraries={libraries}
          limits={limits}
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

function UserDialog(props: {
  user: AdminUser | null;
  me: { id: string; role: string };
  libraries: Library[];
  limits: AgeLimit[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const u = props.user;
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState(u?.displayName ?? "");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState(u?.role ?? "user");
  const [disabled, setDisabled] = useState(u?.disabled ?? false);
  const [allLibraries, setAllLibraries] = useState(u?.allLibraries ?? true);
  const [libraryIds, setLibraryIds] = useState<string[]>(u?.libraryIds ?? []);
  const [maxAge, setMaxAge] = useState<string>(u?.maxAge != null ? String(u.maxAge) : role === "child" ? "10" : "");
  const [blockUnrated, setBlockUnrated] = useState(u?.blockUnrated ?? role === "child");
  const [maxQualityHome, setMaxQualityHome] = useState(u?.maxQualityHome ?? "");
  const [maxQualityAway, setMaxQualityAway] = useState(u?.maxQualityAway ?? "");
  const [devices, setDevices] = useState<{ id: string; name: string; client: string; lastSeenAt: string }[]>([]);
  const [rules, setRules] = useState<RequestRules | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const isOwner = props.me.role === "owner";
  const self = u?.id === props.me.id;
  // Rights follow the API's rules: not the owner (unless you are), not other admins (unless you are the owner).
  const canEditRights = !!u && (self || (u.role !== "owner" && (u.role !== "admin" || isOwner)));
  const [rights, setRights] = useState<UserRights | null>(null);
  const [rightsDirty, setRightsDirty] = useState(false);
  const [serverCan, setServerCan] = useState<boolean | null>(null);
  const admin = role === "owner" || role === "admin";
  const lockedRole = u?.role === "owner" || self || (u?.role === "admin" && !isOwner);

  useEffect(() => {
    if (u) {
      api
        .get<typeof devices>(`/api/v1/admin/users/${u.id}/devices`)
        .then(setDevices)
        .catch(() => undefined);
      api
        .get<{ rules: RequestRules }>(`/api/v1/admin/users/${u.id}/request-rules`)
        .then((r) => setRules(r.rules))
        .catch(() => undefined);
    }
  }, [u]);

  useEffect(() => {
    if (!u || !canEditRights) return;
    api
      .get<UserRights>(`/api/v1/admin/users/${encodeURIComponent(u.id)}/rights`)
      .then(setRights)
      .catch((e) => setError(message(e)));
    if (u.role !== "owner" && u.role !== "admin") {
      api
        .get<{ settings: { enabled: boolean; usersCan: boolean; childrenCan: boolean } }>("/api/v1/admin/settings/downloads")
        .then((r) => setServerCan(r.settings.enabled && (u.role === "child" ? r.settings.childrenCan : r.settings.usersCan)))
        .catch(() => undefined);
    }
  }, [u, canEditRights]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const body: Record<string, unknown> = {
      displayName,
      allLibraries,
      libraryIds: allLibraries ? [] : libraryIds,
      maxAge: maxAge === "" ? null : Number(maxAge),
      blockUnrated,
      maxQualityHome: admin ? "" : maxQualityHome,
      maxQualityAway: admin ? "" : maxQualityAway,
    };
    if (!lockedRole) body.role = role;
    if (u && !self && u.role !== "owner") body.disabled = disabled;
    if (password) body.password = password;
    try {
      if (u) {
        await api.patch(`/api/v1/admin/users/${u.id}`, body);
        if (rules && !admin) await api.put(`/api/v1/admin/users/${u.id}/request-rules`, rules);
        if (rights && rightsDirty) await api.put(`/api/v1/admin/users/${encodeURIComponent(u.id)}/rights`, rights);
      } else await api.post("/api/v1/admin/users", { ...body, username, password });
      props.onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!u || !(await ask(t("Delete {name}? Their watch history and devices go with them. This cannot be undone.", { name: u.username })))) return;
    try {
      await api.del(`/api/v1/admin/users/${u.id}`);
      props.onSaved();
    } catch (err) {
      setError(message(err));
    }
  }

  const [twoFactor, setTwoFactor] = useState(!!u?.twoFactor);
  async function resetTwoFactor() {
    if (!u || !(await ask(t("Turn off {name}'s two-factor sign-in? They sign in with just their password until they set it up again, and their single sign-on links are removed.", { name: u.username })))) return;
    try {
      await api.del(`/api/v1/admin/users/${u.id}/2fa`);
      setTwoFactor(false);
    } catch (err) {
      setError(message(err));
    }
  }

  async function signOut(id: string) {
    await api.del(`/api/v1/admin/users/${u!.id}/devices/${id}`).catch((e) => setError(message(e)));
    setDevices(devices.filter((d) => d.id !== id));
  }

  return (
    <Backdrop onClose={props.onClose}>
      <form className="card modal modal-wide" onSubmit={submit} onClick={(e) => e.stopPropagation()} aria-label={t("Person")}>
        <h2>{u ? t("Edit {name}", { name: u.username }) : t("Add a person")}</h2>
        <div className="grid2">
          {!u && (
            <Field label={t("Username")} hint={t("Used to sign in")}>
              <input value={username} onChange={(e) => setUsername(e.target.value)} required autoComplete="off" />
            </Field>
          )}
          <Field label={t("Display name")}>
            <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} maxLength={100} />
          </Field>
          <Field label={u ? t("New password") : t("Password")} hint={u ? t("Leave empty to keep it. Setting one signs them out everywhere and removes their single sign-on links.") : t("At least 10 characters")}>
            <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" required={!u} minLength={10} />
          </Field>
          <Field
            label={t("Kind of account")}
            hint={
              u?.role === "owner"
                ? t("The owner stays the owner.")
                : self
                  ? t("You cannot change your own kind of account.")
                  : lockedRole
                    ? t("Only the owner changes an admin's account.")
                    : undefined
            }
          >
            <select
              value={role}
              disabled={lockedRole}
              onChange={(e) => {
                const r = e.target.value as AdminUser["role"];
                setRole(r);
                if (r === "child" && !u) {
                  setMaxAge("10");
                  setBlockUnrated(true);
                }
              }}
            >
              {u?.role === "owner" && <option value="owner">{t("Owner")}</option>}
              {(isOwner || u?.role === "admin") && <option value="admin">{t("Admin: manages the server")}</option>}
              <option value="user">{t("Adult")}</option>
              <option value="child">{t("Child")}</option>
            </select>
          </Field>
        </div>

        {admin ? (
          <p className="muted small">{t("Admins see every library without limits.")}</p>
        ) : (
          <>
            <h3 className="subhead">{t("Libraries")}</h3>
            <label className="check">
              <input type="checkbox" checked={allLibraries} onChange={(e) => setAllLibraries(e.target.checked)} />{" "}
              {t("All libraries, including ones added later")}
            </label>
            {!allLibraries &&
              props.libraries.map((l) => (
                <label key={l.id} className="check indent">
                  <input
                    type="checkbox"
                    checked={libraryIds.includes(l.id)}
                    onChange={(e) => setLibraryIds(e.target.checked ? [...libraryIds, l.id] : libraryIds.filter((x) => x !== l.id))}
                  />{" "}
                  {l.name}
                </label>
              ))}
            <h3 className="subhead">{t("Age limit")}</h3>
            <div className="grid2">
              <Field label={t("Titles rated for")}>
                <select value={maxAge} onChange={(e) => setMaxAge(e.target.value)}>
                  <option value="">{t("Any age (no limit)")}</option>
                  {props.limits.map((l) => (
                    <option key={l.age} value={String(l.age)}>
                      {l.label}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            {maxAge !== "" && (
              <label className="check">
                <input type="checkbox" checked={blockUnrated} onChange={(e) => setBlockUnrated(e.target.checked)} />{" "}
                {t("Also hide titles without a rating")}
              </label>
            )}
            <h3 className="subhead">{t("Streaming quality")}</h3>
            <div className="grid2">
              {(
                [
                  { label: N_("Highest quality at home"), value: maxQualityHome, set: setMaxQualityHome },
                  { label: N_("Highest quality away from home"), value: maxQualityAway, set: setMaxQualityAway },
                ] as const
              ).map(({ label, value, set }) => (
                <Field key={label} label={t(label)}>
                  <select value={value} onChange={(e) => set(e.target.value)}>
                    <option value="">{t("No limit")}</option>
                    {QUALITIES.slice(1).map((q) => (
                      <option key={q.id} value={q.id}>
                        {t(q.label)}
                      </option>
                    ))}
                  </select>
                </Field>
              ))}
            </div>
            <p className="muted small">
              {t("They can choose lower. Home means the local network as the server sees it, through the reverse proxies it trusts.")}
            </p>
          </>
        )}

        {rules && !admin && <RulesEditor rules={rules} onChange={setRules} />}

        {u && !self && u.role !== "owner" && (
          <label className="check">
            <input type="checkbox" checked={disabled} onChange={(e) => setDisabled(e.target.checked)} />{" "}
            {t("Disabled: cannot sign in, and is signed out everywhere")}
          </label>
        )}

        {devices.length > 0 && (
          <>
            <h3 className="subhead">{t("Devices")}</h3>
            <ul className="list compact">
              {devices.map((d) => (
                <li key={d.id}>
                  <span className="grow">
                    {d.name} <span className="muted small">· {d.client} · {relative(d.lastSeenAt)}</span>
                  </span>
                  <button type="button" className="small" onClick={() => void signOut(d.id)}>
                    {t("Sign out")}
                  </button>
                </li>
              ))}
            </ul>
          </>
        )}

        {rights && (
          <>
            <h3 className="subhead">{t("Rights")}</h3>
            {!admin && (
              <Field label={t("Downloads")}>
                <select
                  value={rights.canDownload === null ? "" : rights.canDownload ? "yes" : "no"}
                  onChange={(e) => {
                    setRights({ ...rights, canDownload: e.target.value === "" ? null : e.target.value === "yes" });
                    setRightsDirty(true);
                  }}
                >
                  <option value="">
                    {serverCan === null ? t("Server default") : serverCan ? t("Server default: allowed") : t("Server default: not allowed")}
                  </option>
                  <option value="yes">{t("Allowed")}</option>
                  <option value="no">{t("Not allowed")}</option>
                </select>
              </Field>
            )}
            <label className="check">
              <input
                type="checkbox"
                checked={rights.requireTwoFactor}
                onChange={(e) => {
                  setRights({ ...rights, requireTwoFactor: e.target.checked });
                  setRightsDirty(true);
                }}
              />{" "}
              {t("Require two-factor sign-in")}
            </label>
            <p className="muted small">
              {t("Until it is on, they can only set up two-factor sign-in. It takes effect at once: open sessions are cut off at their next request.")}
            </p>
          </>
        )}

        {u && !self && <UserAppPasswords userId={u.id} />}
        {u && !self && twoFactor && (
          <p>
            {t("Two-factor sign-in is on.")}{" "}
            <button type="button" className="small" onClick={() => void resetTwoFactor()}>
              {t("Turn off")}
            </button>
          </p>
        )}

        <Alert>{error}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? t("Saving…") : u ? t("Save") : t("Add")}
          </button>
          <button type="button" onClick={props.onClose}>
            {t("Cancel")}
          </button>
          <span className="spacer" />
          {u && !self && u.role !== "owner" && (
            <button type="button" className="danger" onClick={() => void remove()}>
              {t("Delete")}
            </button>
          )}
        </div>
      </form>
    </Backdrop>
  );
}

/** One person's exceptions to the request rules; "Default" follows the server's settings. */
function RulesEditor({ rules, onChange }: { rules: RequestRules; onChange: (r: RequestRules) => void }) {
  const yesNo = (field: "canRequest" | "autoApprove" | "can4k", label: string) => (
    <Field label={label}>
      <select
        value={rules[field] === null ? "" : rules[field] ? "yes" : "no"}
        onChange={(e) => onChange({ ...rules, [field]: e.target.value === "" ? null : e.target.value === "yes" })}
      >
        <option value="">{t("Default")}</option>
        <option value="yes">{t("Yes")}</option>
        <option value="no">{t("No")}</option>
      </select>
    </Field>
  );
  const num = (field: "movieQuota" | "movieDays" | "showQuota" | "showDays", label: string, min: number) => (
    <Field label={label}>
      <input
        type="number"
        min={min}
        max={field.endsWith("Days") ? 365 : 1000}
        value={rules[field] ?? ""}
        placeholder={t("Default")}
        onChange={(e) => onChange({ ...rules, [field]: e.target.value === "" ? null : Math.floor(Number(e.target.value)) })}
      />
    </Field>
  );
  return (
    <>
      <h3 className="subhead">{t("Requests")}</h3>
      <div className="grid2">
        {yesNo("canRequest", t("May request"))}
        {yesNo("autoApprove", t("Approved at once"))}
        {yesNo("can4k", t("May request 4K"))}
        <span />
        {num("movieQuota", t("Movies (0 is unlimited)"), 0)}
        {num("movieDays", t("… every so many days"), 1)}
        {num("showQuota", t("Seasons (0 is unlimited)"), 0)}
        {num("showDays", t("… every so many days"), 1)}
      </div>
    </>
  );
}

// ── statistics ───────────────────────────────────────────────────────────

type Stats = {
  days: number;
  plays: number;
  hours: number;
  methods: Record<string, number>;
  reasons: Record<string, number>;
  byDay: { date: string; plays: number }[];
  topTitles: { id: string; name: string; plays: number; hours: number }[];
  users: { id: string; name: string; plays: number; hours: number }[];
};

const METHOD: Record<string, string> = { direct: N_("Direct play"), remux: N_("Direct stream"), transcode: N_("Converted") };

export function StatsPanel() {
  const [days, setDays] = useState(30);
  const [s, setS] = useState<Stats | null>(null);
  useEffect(() => {
    api
      .get<Stats>(`/api/v1/admin/stats?days=${days}`)
      .then(setS)
      .catch(() => undefined);
  }, [days]);
  if (!s) return null;
  const peak = Math.max(1, ...s.byDay.map((d) => d.plays));
  const total = Math.max(1, s.plays);
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Statistics")}</h2>
        <select value={days} onChange={(e) => setDays(Number(e.target.value))} aria-label={t("Period")}>
          <option value={7}>{t("Last 7 days")}</option>
          <option value={30}>{t("Last 30 days")}</option>
          <option value={90}>{t("Last 90 days")}</option>
          <option value={365}>{t("Last year")}</option>
        </select>
      </div>
      <div className="stat-row">
        <div>
          <div className="stat-big">{s.plays}</div>
          <div className="muted small">{t("plays")}</div>
        </div>
        <div>
          <div className="stat-big">{s.hours}</div>
          <div className="muted small">{t("hours watched")}</div>
        </div>
        <div className="grow">
          {["direct", "remux", "transcode"].map((m) => (
            <div key={m} className="bar-line">
              <span className="small">{t(METHOD[m])}</span>
              <div className="bar">
                <div style={{ width: `${((s.methods[m] ?? 0) / total) * 100}%` }} className={`bar-${m}`} />
              </div>
              <span className="small muted">{s.methods[m] ?? 0}</span>
            </div>
          ))}
        </div>
      </div>
      <div className="spark" aria-label={t("Plays per day")}>
        {s.byDay.map((d) => (
          <div key={d.date} title={`${d.date}: ${d.plays}`} style={{ height: `${(d.plays / peak) * 100}%` }} />
        ))}
      </div>
      <div className="grid2 stat-lists">
        <div>
          <h3 className="subhead">{t("Most watched")}</h3>
          {s.topTitles.length === 0 && <p className="muted small">{t("Nothing played in this period.")}</p>}
          <ol className="small">
            {s.topTitles.map((x) => (
              <li key={x.id}>
                <Link to={`/item/${x.id}`}>{x.name || t("Removed title")}</Link> <span className="muted">· {x.plays}</span>
              </li>
            ))}
          </ol>
        </div>
        <div>
          <h3 className="subhead">{t("People")}</h3>
          <ul className="small plain-list">
            {s.users.map((u) => (
              <li key={u.id}>
                {u.name} <span className="muted">{count(u.plays, "play")}, {t("{hours} h", { hours: u.hours })}</span>
              </li>
            ))}
          </ul>
          {Object.keys(s.reasons).length > 0 && (
            <>
              <h3 className="subhead">{t("Why videos were converted")}</h3>
              <ul className="small plain-list">
                {Object.entries(s.reasons)
                  .sort((a, b) => b[1] - a[1])
                  .map(([r, n]) => (
                    <li key={r}>
                      {reasonName(r)} <span className="muted">· {n}</span>
                    </li>
                  ))}
              </ul>
            </>
          )}
        </div>
      </div>
    </section>
  );
}
