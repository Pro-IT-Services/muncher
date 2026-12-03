// Titles the server has more than once: where each copy is and how the
// copies differ. Muncher never deletes a copy; this is for the admin to look
// at and tidy up the folders themselves.
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { api } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { bytes, day } from "../format";
import { count, N_, t } from "../i18n";
import { duration } from "../media";
import { Link } from "../router";

export type DuplicateCopy = {
  itemId: string;
  versionId?: string;
  libraryId: string;
  library: string;
  title: string;
  paths: string[];
  size: number;
  container?: string;
  durationMs?: number;
  resolution?: string;
  videoCodec?: string;
  hdr?: string;
  bitrate?: number;
  edition?: string;
  audio: string[];
  subtitles: string[];
  episodes?: number;
  seasons?: number[];
  only?: string[];
  modified: string;
  added: string;
  missing: boolean;
};

export type DuplicateGroup = {
  kind: "versions" | "titles";
  itemKind: "movie" | "episode" | "show";
  title: string;
  itemId: string;
  reason?: string;
  identical: boolean;
  differences: string[];
  newest: string;
  copies: DuplicateCopy[];
};

const REASONS: Record<string, string> = {
  tmdb: N_("same TMDb title"),
  tvdb: N_("same TheTVDB title"),
  imdb: N_("same IMDb title"),
  anilist: N_("same AniList title"),
  name: N_("same name and year"),
};

const FILTERS = [
  { key: "all", label: N_("All") },
  { key: "versions", label: N_("Several files of one title") },
  { key: "titles", label: N_("One title in several places") },
] as const;

export function DuplicatesPanel() {
  const [groups, setGroups] = useState<DuplicateGroup[] | null>(null);
  const [filter, setFilter] = useState<(typeof FILTERS)[number]["key"]>("all");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    setBusy(true);
    setError("");
    api
      .get<{ groups: DuplicateGroup[] }>("/api/v1/admin/duplicates")
      .then((r) => setGroups(r.groups))
      .catch((e) => setError(e instanceof Error ? e.message : String(e)))
      .finally(() => setBusy(false));
  }, []);
  useEffect(load, [load]);
  useLiveEvent("resync", load);

  const shown = (groups ?? []).filter((g) => filter === "all" || g.kind === filter);
  return (
    <section className="panel duplicates">
      <div className="panel-head">
        <h2>{t("Duplicates")}</h2>
        <button className="small" onClick={load} disabled={busy}>
          {busy ? t("Checking…") : t("Check again")}
        </button>
      </div>
      <p className="muted small">
        {t(
          "Movies and episodes with more than one file, and titles that are in two libraries or two folders. Differences are highlighted. Muncher never deletes a copy: to keep one, remove the others from the folder yourself.",
        )}
      </p>
      <Alert>{error}</Alert>
      {groups !== null && (
        <div className="segmented" role="radiogroup" aria-label={t("Duplicates")}>
          {FILTERS.map((f) => (
            <button
              key={f.key}
              type="button"
              role="radio"
              aria-checked={filter === f.key}
              className={filter === f.key ? "selected" : ""}
              onClick={() => setFilter(f.key)}
            >
              {t(f.label)} <span className="muted small">{(f.key === "all" ? groups : groups.filter((g) => g.kind === f.key)).length}</span>
            </button>
          ))}
        </div>
      )}
      {groups === null && !error && <p className="muted">{t("Loading…")}</p>}
      {groups !== null && shown.length === 0 && <p className="muted">{t("Nothing is on the server more than once.")}</p>}
      {shown.map((g) => (
        <details key={g.kind + g.itemId} className="duplicate" open={shown.length <= 5}>
          <summary>
            <Link to={`/item/${g.itemId}`}>{g.title}</Link>{" "}
            <span className="badge muted-badge">{count(g.copies.length, "copy")}</span>{" "}
            {g.kind === "titles" && g.reason && <span className="badge muted-badge">{t(REASONS[g.reason] ?? g.reason)}</span>}{" "}
            {g.identical ? (
              <span className="badge warn-badge">{t("Identical files")}</span>
            ) : (
              g.differences.length > 0 && (
                <span className="muted small">
                  {t("Differ in: {fields}", { fields: g.differences.map((d) => t(FIELD_LABELS[d] ?? d)).join(", ") })}
                </span>
              )
            )}
          </summary>
          <CompareCopies group={g} />
        </details>
      ))}
    </section>
  );
}

const FIELD_LABELS: Record<string, string> = {
  paths: N_("Path"),
  library: N_("Library"),
  size: N_("Size"),
  container: N_("Container"),
  duration: N_("Running time"),
  resolution: N_("Resolution"),
  videoCodec: N_("Video"),
  hdr: N_("HDR"),
  bitrate: N_("Bitrate"),
  edition: N_("Edition"),
  audio: N_("Audio"),
  subtitles: N_("Subtitles"),
  episodes: N_("Episodes"),
  modified: N_("Changed"),
  added: N_("Added"),
};

const kbps = (b?: number) => (b ? `${Math.round(b / 1000).toLocaleString()} kb/s` : "");

/** The copies side by side, one column each; rows that differ are marked. */
export function CompareCopies({ group }: { group: DuplicateGroup }) {
  const differs = new Set(group.differences);
  const show = group.itemKind === "show";
  const rows: { key: string; diffKey?: string; cell: (c: DuplicateCopy) => ReactNode }[] = [
    {
      key: "paths",
      cell: (c) => (
        <>
          {c.paths.map((p) => (
            <div key={p} className="path">
              {p}
            </div>
          ))}
        </>
      ),
    },
    { key: "library", cell: (c) => c.library },
    { key: "size", cell: (c) => bytes(c.size) },
    { key: "edition", cell: (c) => c.edition ?? "" },
    { key: "container", cell: (c) => (c.container ?? "").toUpperCase() },
    { key: "duration", cell: (c) => (c.durationMs ? duration(c.durationMs) : "") },
    { key: "resolution", cell: (c) => c.resolution ?? "" },
    { key: "videoCodec", cell: (c) => (c.videoCodec ?? "").toUpperCase() },
    { key: "hdr", cell: (c) => c.hdr ?? "" },
    { key: "bitrate", cell: (c) => kbps(c.bitrate) },
    { key: "audio", cell: (c) => c.audio.map((a) => <div key={a}>{a}</div>) },
    { key: "subtitles", cell: (c) => c.subtitles.join(", ") },
    {
      key: "episodes",
      cell: (c) =>
        show ? (
          <>
            <div>
              {c.episodes ?? 0}
              {c.seasons?.length ? ` · ${t("seasons {list}", { list: c.seasons.join(", ") })}` : ""}
            </div>
            {(c.only?.length ?? 0) > 0 && (
              <div className="small">{t("Only here: {episodes}", { episodes: c.only!.join(", ") })}</div>
            )}
          </>
        ) : (
          ""
        ),
    },
    { key: "modified", cell: (c) => (c.modified && !c.modified.startsWith("0001") ? day(c.modified) : "") },
    { key: "added", cell: (c) => day(c.added) },
  ];
  // A row nobody has a value for is left out.
  const visible = rows.filter((r) =>
    group.copies.some((c) => {
      const v = r.cell(c);
      return !(v === "" || v === null || (Array.isArray(v) && v.length === 0));
    }),
  );
  return (
    <div className="compare-scroll">
      <table className="compare">
        <thead>
          <tr>
            <th scope="col" />
            {group.copies.map((c, i) => (
              <th scope="col" key={(c.versionId ?? c.itemId) + i}>
                {group.kind === "titles" && c.itemId !== group.itemId ? (
                  <Link to={`/item/${c.itemId}`}>{t("Copy {n}", { n: i + 1 })}</Link>
                ) : (
                  t("Copy {n}", { n: i + 1 })
                )}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {visible.map((r) => {
            const marked = differs.has(r.diffKey ?? r.key);
            return (
              <tr key={r.key} className={marked ? "differs" : ""}>
                <th scope="row">
                  {t(FIELD_LABELS[r.key] ?? r.key)}
                  {marked && <span className="sr-only"> ({t("differs")})</span>}
                </th>
                {group.copies.map((c, i) => (
                  <td key={(c.versionId ?? c.itemId) + i}>{r.cell(c)}</td>
                ))}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** On a title's page (admins): its copies on disk compared, when it has
 *  more than one. */
export function TitleCopies({ itemId, enabled }: { itemId: string; enabled: boolean }) {
  const [group, setGroup] = useState<DuplicateGroup | null>(null);
  useEffect(() => {
    setGroup(null);
    if (!enabled) return;
    let live = true;
    api
      .get<{ group: DuplicateGroup | null }>(`/api/v1/admin/items/${itemId}/copies`)
      .then((r) => live && setGroup(r.group))
      .catch(() => live && setGroup(null));
    return () => {
      live = false;
    };
  }, [itemId, enabled]);
  if (!group) return null;
  return (
    <section className="row duplicates">
      <h2>{t("Copies on disk")}</h2>
      <p className="muted small">
        {group.identical
          ? t("These files are identical. Muncher never deletes a copy: remove the one you do not need from the folder yourself.")
          : t("This title has more than one file. Differences are highlighted. Muncher never deletes a copy.")}
      </p>
      <CompareCopies group={group} />
    </section>
  );
}
