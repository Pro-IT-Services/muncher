import { useEffect, useRef, useState, type FormEvent } from "react";
import { PlusIcon, XIcon } from "@phosphor-icons/react";
import { api, type Playlist, type SmartRule, type SmartRules } from "../api";
import { Alert, Backdrop, Field } from "../components";
import { count } from "../format";
import { duration } from "../media";
import { t } from "../i18n";

// The rule editor for smart playlists: what the server accepts (see
// internal/smartpl) is the list below, so a rule that is not here cannot be
// made. The server checks everything again.

const MAX_RULES = 20;

type Kind = "text" | "num" | "days" | "bool" | "rate";

type FieldDef = { id: string; label: string; kind: Kind; hint?: string };

function fieldDefs(): FieldDef[] {
  return [
    { id: "genre", label: t("Genre"), kind: "text" },
    { id: "artist", label: t("Artist"), kind: "text" },
    { id: "album_artist", label: t("Album artist"), kind: "text" },
    { id: "album", label: t("Album"), kind: "text" },
    { id: "year", label: t("Year"), kind: "num" },
    { id: "added", label: t("Added"), kind: "days" },
    { id: "played", label: t("Played"), kind: "days" },
    { id: "play_count", label: t("Play count"), kind: "num" },
    { id: "favorite", label: t("Favourite"), kind: "bool" },
    { id: "rating", label: t("Rating"), kind: "rate" },
    { id: "length", label: t("Length (seconds)"), kind: "num" },
  ];
}

function opsFor(kind: Kind): { id: string; label: string }[] {
  switch (kind) {
    case "text":
      return [
        { id: "is", label: t("is") },
        { id: "is_not", label: t("is not") },
        { id: "contains", label: t("contains") },
        { id: "not_contains", label: t("does not contain") },
      ];
    case "num":
      return [
        { id: "eq", label: "=" },
        { id: "ne", label: "≠" },
        { id: "lt", label: "<" },
        { id: "lte", label: "≤" },
        { id: "gt", label: ">" },
        { id: "gte", label: "≥" },
        { id: "between", label: t("between") },
      ];
    case "days":
      return [
        { id: "within", label: t("in the last") },
        { id: "not_within", label: t("not in the last (or never)") },
      ];
    case "bool":
      return [{ id: "is", label: t("is") }];
    case "rate":
      return [
        { id: "is", label: t("is") },
        { id: "is_not", label: t("is not") },
      ];
  }
}

/** The values of a rating rule: the playlist owner's own thumbs. */
function ratingValues(): { id: string; label: string }[] {
  return [
    { id: "up", label: t("Thumbs up") },
    { id: "down", label: t("Thumbs down") },
    { id: "none", label: t("Not rated") },
  ];
}

function sortNames(): [string, string][] {
  return [
    ["title", t("Title")],
    ["artist", t("Artist")],
    ["year", t("Year")],
    ["added", t("Date added")],
    ["played", t("Last played")],
    ["play_count", t("Play count")],
    ["random", t("Random")],
  ];
}

/** A rule as the form holds it: every value is text until it is sent. */
type Row = { key: number; field: string; op: string; value: string; value2: string };

let rowKey = 0;
const startValue = (field: string) => (field === "favorite" ? "true" : field === "rating" ? "up" : "");
const newRow = (field = "genre"): Row => ({ key: ++rowKey, field, op: opsFor(kindOf(field))[0].id, value: startValue(field), value2: "" });
const kindOf = (field: string): Kind => fieldDefs().find((f) => f.id === field)?.kind ?? "text";

function rowsOf(rules: SmartRule[]): Row[] {
  return rules.map((r) => ({ key: ++rowKey, field: r.field, op: r.op, value: String(r.value), value2: r.value2 === undefined ? "" : String(r.value2) }));
}

/** The rules to send, or what is wrong with them. */
function build(rows: Row[], match: "all" | "any", sort: string, desc: boolean, limitKind: string, limitN: string): SmartRules | string {
  const rules: SmartRule[] = [];
  for (const [i, r] of rows.entries()) {
    const kind = kindOf(r.field);
    const where = t("Rule {n}: ", { n: i + 1 });
    if (kind === "text") {
      if (!r.value.trim()) return where + t("enter a value.");
      rules.push({ field: r.field, op: r.op, value: r.value.trim() });
    } else if (kind === "rate") {
      rules.push({ field: r.field, op: r.op, value: r.value });
    } else if (kind === "bool") {
      rules.push({ field: r.field, op: r.op, value: r.value === "true" });
    } else {
      const n = Number(r.value);
      if (r.value.trim() === "" || !Number.isInteger(n)) return where + t("enter a whole number.");
      const rule: SmartRule = { field: r.field, op: r.op, value: n };
      if (r.op === "between") {
        const n2 = Number(r.value2);
        if (r.value2.trim() === "" || !Number.isInteger(n2)) return where + t("enter a whole number for the end of the range.");
        rule.value2 = n2;
      }
      rules.push(rule);
    }
  }
  const limit: SmartRules["limit"] = {};
  if (limitKind !== "none") {
    const n = Number(limitN);
    if (limitN.trim() === "" || !Number.isInteger(n) || n < 1) return t("Enter a whole number for the limit.");
    if (limitKind === "songs") limit.count = n;
    else limit.minutes = n;
  }
  return { kind: "song", match, rules, sort, desc, limit };
}

export function SmartPlaylistEditor({
  initial,
  initialName,
  askName,
  saveLabel,
  onSave,
  onClose,
}: {
  initial?: SmartRules;
  initialName?: string;
  /** a new playlist is named here */
  askName: boolean;
  saveLabel: string;
  onSave: (name: string, rules: SmartRules) => Promise<void>;
  onClose: () => void;
}) {
  const [name, setName] = useState(initialName ?? "");
  const [match, setMatch] = useState<"all" | "any">(initial?.match ?? "all");
  const [rows, setRows] = useState<Row[]>(() => (initial ? rowsOf(initial.rules ?? []) : [newRow()]));
  const [sort, setSort] = useState(initial?.sort ?? "title");
  const [desc, setDesc] = useState(initial?.desc ?? false);
  const [limitKind, setLimitKind] = useState(initial?.limit?.count ? "songs" : initial?.limit?.minutes ? "minutes" : "none");
  const [limitN, setLimitN] = useState(String(initial?.limit?.count ?? initial?.limit?.minutes ?? "50"));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<Playlist | null>(null);
  const [previewError, setPreviewError] = useState("");

  const rules = build(rows, match, sort, desc, limitKind, limitN);
  const problem = typeof rules === "string" ? rules : "";
  const sent = typeof rules === "string" ? "" : JSON.stringify(rules);

  // What the rules pick now, a moment after the last change.
  const latest = useRef(0);
  useEffect(() => {
    if (!sent) {
      setPreview(null);
      setPreviewError("");
      return;
    }
    const mine = ++latest.current;
    const timer = window.setTimeout(() => {
      api
        .post<Playlist>("/api/v1/playlists/preview", JSON.parse(sent))
        .then((p) => {
          if (mine === latest.current) {
            setPreview(p);
            setPreviewError("");
          }
        })
        .catch((e) => {
          if (mine === latest.current) {
            setPreview(null);
            setPreviewError(e instanceof Error ? e.message : String(e));
          }
        });
    }, 400);
    return () => window.clearTimeout(timer);
  }, [sent]);

  const change = (key: number, patch: Partial<Row>) => setRows(rows.map((r) => (r.key === key ? { ...r, ...patch } : r)));

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (typeof rules === "string") return setError(rules);
    setBusy(true);
    setError("");
    try {
      await onSave(name.trim(), rules);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  const fields = fieldDefs();
  return (
    <Backdrop onClose={onClose}>
      <form className="modal panel smart-editor" role="dialog" aria-modal="true" aria-labelledby="smart-title" onSubmit={submit}>
        <h2 id="smart-title">{askName ? t("New smart playlist") : t("Edit rules")}</h2>
        <Alert>{error}</Alert>
        {askName && (
          <Field label={t("Name")}>
            <input value={name} onChange={(e) => setName(e.target.value)} maxLength={200} required pattern=".*\S.*" title={t("Enter a name.")} autoFocus />
          </Field>
        )}
        <div className="inline-form smart-match">
          <span>{t("Songs that match")}</span>
          <select value={match} onChange={(e) => setMatch(e.target.value as "all" | "any")} aria-label={t("Match all or any rule")}>
            <option value="all">{t("all")}</option>
            <option value="any">{t("any")}</option>
          </select>
          <span>{t("of these rules:")}</span>
        </div>
        {rows.length === 0 && <p className="muted small">{t("No rules: every song in your libraries.")}</p>}
        {rows.map((r, i) => {
          const kind = kindOf(r.field);
          return (
            <div className="smart-rule" key={r.key} role="group" aria-label={t("Rule {n}", { n: i + 1 })}>
              <select
                value={r.field}
                aria-label={t("Field")}
                onChange={(e) => {
                  const k = kindOf(e.target.value);
                  change(r.key, { field: e.target.value, op: opsFor(k)[0].id, value: startValue(e.target.value), value2: "" });
                }}
              >
                {fields.map((f) => (
                  <option key={f.id} value={f.id}>
                    {f.label}
                  </option>
                ))}
              </select>
              <select value={r.op} aria-label={t("Condition")} onChange={(e) => change(r.key, { op: e.target.value })}>
                {opsFor(kind).map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.label}
                  </option>
                ))}
              </select>
              {kind === "rate" ? (
                <select value={r.value} aria-label={t("Value")} onChange={(e) => change(r.key, { value: e.target.value })}>
                  {ratingValues().map((o) => (
                    <option key={o.id} value={o.id}>
                      {o.label}
                    </option>
                  ))}
                </select>
              ) : kind === "bool" ? (
                <select value={r.value} aria-label={t("Value")} onChange={(e) => change(r.key, { value: e.target.value })}>
                  <option value="true">{t("yes")}</option>
                  <option value="false">{t("no")}</option>
                </select>
              ) : kind === "text" ? (
                <input value={r.value} aria-label={t("Value")} maxLength={200} onChange={(e) => change(r.key, { value: e.target.value })} />
              ) : (
                <>
                  <input type="number" min={0} step={1} value={r.value} aria-label={t("Value")} onChange={(e) => change(r.key, { value: e.target.value })} />
                  {r.op === "between" && (
                    <>
                      <span className="muted">{t("and")}</span>
                      <input type="number" min={0} step={1} value={r.value2} aria-label={t("End of the range")} onChange={(e) => change(r.key, { value2: e.target.value })} />
                    </>
                  )}
                  {kind === "days" && <span className="muted">{t("days")}</span>}
                </>
              )}
              <button type="button" className="icon-btn" aria-label={t("Remove rule {n}", { n: i + 1 })} onClick={() => setRows(rows.filter((x) => x.key !== r.key))}>
                <XIcon aria-hidden />
              </button>
            </div>
          );
        })}
        <div className="actions">
          <button type="button" disabled={rows.length >= MAX_RULES} onClick={() => setRows([...rows, newRow()])}>
            <PlusIcon aria-hidden /> {t("Add rule")}
          </button>
        </div>

        <div className="grid2 smart-order">
          <Field label={t("Order")}>
            <select value={sort} onChange={(e) => setSort(e.target.value)}>
              {sortNames().map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <label className="check">
            <input type="checkbox" checked={desc} disabled={sort === "random"} onChange={(e) => setDesc(e.target.checked)} /> {t("Reverse the order")}
          </label>
        </div>
        <div className="inline-form smart-limit">
          <span>{t("Limit to")}</span>
          <select value={limitKind} onChange={(e) => setLimitKind(e.target.value)} aria-label={t("Limit")}>
            <option value="none">{t("no limit")}</option>
            <option value="songs">{t("songs")}</option>
            <option value="minutes">{t("minutes of music")}</option>
          </select>
          {limitKind !== "none" && <input type="number" min={1} step={1} value={limitN} aria-label={t("Limit")} onChange={(e) => setLimitN(e.target.value)} />}
        </div>

        <div className="smart-preview" aria-live="polite">
          {problem ? (
            <p className="muted small">{problem}</p>
          ) : previewError ? (
            <p className="error small">{previewError}</p>
          ) : preview ? (
            <>
              <p className="small">{[count(preview.count, "song"), duration(preview.durationMs)].filter(Boolean).join(" · ")}</p>
              <ol className="small muted">
                {(preview.tracks ?? []).map((tr) => (
                  <li key={tr.id}>
                    {tr.title} <span className="muted">{tr.artists.join(", ")}</span>
                  </li>
                ))}
              </ol>
              {preview.count > (preview.tracks ?? []).length && <p className="muted small">{t("…and more.")}</p>}
            </>
          ) : (
            <p className="muted small">{t("Loading…")}</p>
          )}
        </div>

        <div className="actions">
          <button className="primary" disabled={busy || !!problem}>
            {saveLabel}
          </button>
          <button type="button" onClick={onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Backdrop>
  );
}

/** A line saying what a smart playlist picks, for its page. */
export function rulesSummary(r: SmartRules): string {
  const fields = fieldDefs();
  const parts = (r.rules ?? []).map((x) => {
    const f = fields.find((d) => d.id === x.field);
    const op = opsFor(f?.kind ?? "text").find((o) => o.id === x.op)?.label ?? x.op;
    const v = f?.kind === "rate" ? (ratingValues().find((o) => o.id === x.value)?.label ?? String(x.value)) : f?.kind === "bool" ? (x.value ? t("yes") : t("no")) : String(x.value) + (x.value2 !== undefined ? ` – ${x.value2}` : "") + (f?.kind === "days" ? ` ${t("days")}` : "");
    return `${f?.label ?? x.field} ${op} ${v}`;
  });
  const joined = parts.length === 0 ? t("every song") : parts.join(r.match === "all" ? ` ${t("and")} ` : ` ${t("or")} `);
  const limit = r.limit?.count ? " · " + t("at most {n} songs", { n: r.limit.count }) : r.limit?.minutes ? " · " + t("at most {n} minutes", { n: r.limit.minutes }) : "";
  return joined + limit;
}
