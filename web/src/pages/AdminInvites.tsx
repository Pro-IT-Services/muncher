import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Library } from "../api";
import { copyText, selectText } from "../clipboard";
import { Alert, Backdrop, Field, ask } from "../components";
import { when } from "../format";
import { N_, t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Invite = {
  id: string;
  note: string;
  role: "admin" | "user" | "child";
  allLibraries: boolean;
  libraryIds: string[];
  maxAge: number | null;
  blockUnrated: boolean;
  canDownload: boolean | null;
  canRequest: boolean | null;
  requireTwoFactor: boolean;
  maxUses: number;
  uses: number;
  createdAt: string;
  expiresAt: string;
  revokedAt?: string;
  state: "active" | "expired" | "used" | "revoked";
  createdBy?: { id: string; username: string };
  joined: { id: string; username: string; at?: string }[];
};
type AgeLimit = { age: number; label: string };

const ROLE: Record<string, string> = { admin: N_("Admin"), user: N_("Adult"), child: N_("Child") };
const STATE: Record<string, string> = { active: N_("Active"), expired: N_("Expired"), used: N_("Used up"), revoked: N_("Withdrawn") };
const LASTS: [number, string][] = [
  [24, N_("1 day")],
  [7 * 24, N_("7 days")],
  [30 * 24, N_("30 days")],
  [90 * 24, N_("90 days")],
];

/** Invite links: admins make a link with access chosen in advance; the
 *  person it is sent to makes their own account with it. */
export function InvitesPanel({ libraries, me }: { libraries: Library[]; me: { role: string } }) {
  const [invites, setInvites] = useState<Invite[] | null>(null);
  const [limits, setLimits] = useState<AgeLimit[]>([]);
  const [making, setMaking] = useState(false);
  const [made, setMade] = useState("");
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<{ invites: Invite[]; ageLimits: AgeLimit[] }>("/api/v1/admin/invites")
      .then((r) => {
        setInvites(r.invites);
        setLimits(r.ageLimits);
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);

  async function revoke(i: Invite) {
    if (!(await ask(t("Withdraw this invite link? Accounts already made with it stay.")))) return;
    try {
      await api.post(`/api/v1/admin/invites/${i.id}/revoke`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  const libName = (id: string) => libraries.find((l) => l.id === id)?.name ?? "?";
  const isOwner = me.role === "owner";
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Invite links")}</h2>
        <button className="small primary" onClick={() => setMaking(true)}>
          {t("New invite link")}
        </button>
      </div>
      <p className="muted small">{t("Send a link to someone, and they make their own account with the access you chose here.")}</p>
      <Alert>{error}</Alert>
      {made && (
        <div className="stack">
          <Alert kind="ok">{t("Send this link to the person you invite. It is shown only now.")}</Alert>
          <div className="inline-form">
            <input id="invite-made" readOnly value={made} onFocus={(e) => e.target.select()} aria-label={t("Invite link")} />
            <button
              type="button"
              className="small"
              onClick={() => void copyText(made).then((ok) => ok || selectText(document.getElementById("invite-made")))}
            >
              {t("Copy")}
            </button>
            <button type="button" className="small" onClick={() => setMade("")}>
              {t("Done")}
            </button>
          </div>
        </div>
      )}
      {invites && invites.length === 0 && <p className="muted">{t("No invite links yet.")}</p>}
      <ul className="list">
        {(invites ?? []).map((i) => (
          <li key={i.id}>
            <div className="grow">
              <strong>{i.note || t(ROLE[i.role])}</strong>{" "}
              <span className={i.state === "active" ? "badge ok-badge" : "badge muted-badge"}>{t(STATE[i.state])}</span>{" "}
              {i.note && <span className="badge muted-badge">{t(ROLE[i.role])}</span>}
              <div className="muted small">
                {[
                  i.role === "admin"
                    ? t("Sees everything")
                    : i.allLibraries
                      ? t("All libraries")
                      : i.libraryIds.map(libName).join(", ") || t("No libraries"),
                  i.maxAge !== null ? t("age {age}", { age: i.maxAge }) : "",
                  i.requireTwoFactor ? t("Two-factor sign-in") : "",
                  t("used {n} of {max}", { n: i.uses, max: i.maxUses }),
                  i.state === "active" ? t("until {when}", { when: when(i.expiresAt) }) : "",
                  i.createdBy ? t("by {name}", { name: i.createdBy.username }) : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </div>
              {i.joined.length > 0 && (
                <div className="small">{t("Joined: {names}", { names: i.joined.map((j) => j.username).join(", ") })}</div>
              )}
            </div>
            {i.state === "active" && (i.role !== "admin" || isOwner) && (
              <button className="small" onClick={() => void revoke(i)}>
                {t("Withdraw")}
              </button>
            )}
          </li>
        ))}
      </ul>
      {making && (
        <InviteDialog
          libraries={libraries}
          limits={limits}
          isOwner={isOwner}
          onClose={() => setMaking(false)}
          onMade={(url) => {
            setMaking(false);
            setMade(url);
            load();
          }}
        />
      )}
    </section>
  );
}

/** A choice that can follow the server's rule for the role. */
function RuleSelect(props: { label: string; value: boolean | null; onChange: (v: boolean | null) => void }) {
  return (
    <Field label={props.label}>
      <select
        value={props.value === null ? "" : props.value ? "yes" : "no"}
        onChange={(e) => props.onChange(e.target.value === "" ? null : e.target.value === "yes")}
      >
        <option value="">{t("As the server's settings say")}</option>
        <option value="yes">{t("Yes")}</option>
        <option value="no">{t("No")}</option>
      </select>
    </Field>
  );
}

function InviteDialog(props: { libraries: Library[]; limits: AgeLimit[]; isOwner: boolean; onClose: () => void; onMade: (url: string) => void }) {
  const [role, setRole] = useState<Invite["role"]>("user");
  const [allLibraries, setAllLibraries] = useState(true);
  const [libraryIds, setLibraryIds] = useState<string[]>([]);
  const [maxAge, setMaxAge] = useState("");
  const [blockUnrated, setBlockUnrated] = useState(false);
  const [canDownload, setCanDownload] = useState<boolean | null>(null);
  const [canRequest, setCanRequest] = useState<boolean | null>(null);
  const [requireTwoFactor, setRequireTwoFactor] = useState(false);
  const [hours, setHours] = useState(7 * 24);
  const [maxUses, setMaxUses] = useState(1);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const admin = role === "admin";

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api.post<{ url: string }>("/api/v1/admin/invites", {
        role,
        allLibraries,
        libraryIds: allLibraries ? [] : libraryIds,
        maxAge: maxAge === "" ? null : Number(maxAge),
        blockUnrated,
        canDownload,
        canRequest,
        requireTwoFactor,
        expiresInHours: hours,
        maxUses,
        note,
      });
      props.onMade(r.url);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }

  return (
    <Backdrop onClose={props.onClose}>
      <form className="card modal modal-wide" onSubmit={submit} onClick={(e) => e.stopPropagation()} aria-label={t("New invite link")}>
        <h2>{t("New invite link")}</h2>
        <div className="grid2">
          <Field label={t("Kind of account")}>
            <select
              value={role}
              onChange={(e) => {
                const r = e.target.value as Invite["role"];
                setRole(r);
                if (r === "child") {
                  setMaxAge("10");
                  setBlockUnrated(true);
                }
              }}
            >
              {props.isOwner && <option value="admin">{t("Admin: manages the server")}</option>}
              <option value="user">{t("Adult")}</option>
              <option value="child">{t("Child")}</option>
            </select>
          </Field>
          <Field label={t("Note")} hint={t("Only admins see it, e.g. who the link is for")}>
            <input value={note} onChange={(e) => setNote(e.target.value)} maxLength={200} />
          </Field>
          <Field label={t("The link works for")}>
            <select value={hours} onChange={(e) => setHours(Number(e.target.value))}>
              {LASTS.map(([h, label]) => (
                <option key={h} value={h}>
                  {t(label)}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t("Number of accounts it can make")}>
            <input type="number" min={1} max={100} value={maxUses} onChange={(e) => setMaxUses(Number(e.target.value))} required />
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
            <div className="grid2">
              <RuleSelect label={t("May download")} value={canDownload} onChange={setCanDownload} />
              <RuleSelect label={t("May request titles")} value={canRequest} onChange={setCanRequest} />
            </div>
          </>
        )}
        <label className="check">
          <input type="checkbox" checked={requireTwoFactor} onChange={(e) => setRequireTwoFactor(e.target.checked)} />{" "}
          {t("Two-factor sign-in must be turned on before the account can be used")}
        </label>

        <Alert>{error}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? t("Saving…") : t("Make the link")}
          </button>
          <button type="button" onClick={props.onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Backdrop>
  );
}
