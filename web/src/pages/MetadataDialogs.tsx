import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  api,
  imageUrl,
  type EditableField,
  type ItemDetail,
  type ItemImage,
  type MatchCandidate,
} from "../api";
import { Alert, Backdrop, Field, ask } from "../components";
import { N_, t } from "../i18n";
import { displayTitle } from "../media";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

function Modal(props: { title: string; onClose: () => void; children: ReactNode; wide?: boolean }) {
  return (
    <Backdrop onClose={props.onClose}>
      <div
        className={props.wide ? "card modal modal-wide" : "card modal"}
        role="dialog"
        aria-modal="true"
        aria-label={props.title}
        onClick={(e) => e.stopPropagation()}
      >
        <h2>{props.title}</h2>
        {props.children}
      </div>
    </Backdrop>
  );
}

// ── edit metadata ────────────────────────────────────────────────────────

type Draft = {
  title: string;
  sortTitle: string;
  originalTitle: string;
  year: string;
  overview: string;
  tagline: string;
  contentRating: string;
  premiereDate: string;
  genres: string;
};

function draftOf(item: ItemDetail): Draft {
  return {
    title: item.ownText?.title ?? item.title,
    sortTitle: item.sortTitle ?? "",
    originalTitle: item.originalTitle ?? "",
    year: item.year ? String(item.year) : "",
    overview: item.ownText?.overview ?? item.overview ?? "",
    tagline: item.ownText?.tagline ?? item.tagline ?? "",
    contentRating: item.contentRating ?? "",
    premiereDate: item.premiereDate ?? "",
    genres: (item.genres ?? []).join(", "),
  };
}

/** Edits the descriptive fields. Changed fields are locked so refreshes keep
 *  them; a lock can be released to hand the field back to the providers. */
export function EditDialog({ item, onClose, onSaved }: { item: ItemDetail; onClose: () => void; onSaved: () => void }) {
  const initial = draftOf(item);
  const [draft, setDraft] = useState<Draft>(initial);
  const [unlock, setUnlock] = useState<EditableField[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const locked = new Set(item.lockedFields ?? []);
  const topLevel = item.kind === "movie" || item.kind === "show";

  const set = (k: keyof Draft) => (e: { target: { value: string } }) => setDraft({ ...draft, [k]: e.target.value });

  async function submit(e: FormEvent) {
    e.preventDefault();
    const body: Record<string, unknown> = {};
    for (const k of Object.keys(draft) as (keyof Draft)[]) {
      if (draft[k] === initial[k]) continue;
      if (k === "year") body.year = draft.year.trim() === "" ? undefined : Number(draft.year);
      else if (k === "genres")
        body.genres = draft.genres
          .split(",")
          .map((g) => g.trim())
          .filter(Boolean);
      else body[k] = draft[k];
    }
    if (unlock.length > 0) body.unlock = unlock;
    if (Object.keys(body).length === 0) return onClose();
    if (body.year !== undefined && !Number.isInteger(body.year)) return setError(t("Year must be a number."));
    setBusy(true);
    setError("");
    try {
      await api.patch(`/api/v1/admin/items/${item.id}`, body);
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  const lockNote = (f: EditableField) =>
    locked.has(f) ? (
      <label className="lock">
        <input
          type="checkbox"
          checked={unlock.includes(f)}
          onChange={(e) => setUnlock(e.target.checked ? [...unlock, f] : unlock.filter((x) => x !== f))}
        />{" "}
        {t("Locked. Tick to let metadata refreshes change it again")}
      </label>
    ) : undefined;

  return (
    <Modal title={t("Edit {title}", { title: displayTitle(item.title) })} onClose={onClose} wide>
      <form onSubmit={submit}>
        <p className="muted small">{t("Fields you change are kept when metadata is refreshed.")}</p>
        <Field label={t("Title")} hint={lockNote("title")}>
          <input value={draft.title} onChange={set("title")} required maxLength={300} />
        </Field>
        <div className="grid2">
          <Field label={t("Sort title")} hint={lockNote("sortTitle") ?? t("Leave empty to sort by the title")}>
            <input value={draft.sortTitle} onChange={set("sortTitle")} maxLength={300} />
          </Field>
          <Field label={t("Original title")} hint={lockNote("originalTitle")}>
            <input value={draft.originalTitle} onChange={set("originalTitle")} maxLength={300} />
          </Field>
          <Field label={t("Year")} hint={lockNote("year")}>
            <input value={draft.year} onChange={set("year")} inputMode="numeric" pattern="[0-9]{4}" />
          </Field>
          <Field label={t("Release date")} hint={lockNote("premiereDate") ?? "YYYY-MM-DD"}>
            <input value={draft.premiereDate} onChange={set("premiereDate")} pattern="\d{4}-\d{2}-\d{2}" />
          </Field>
          {topLevel && (
            <Field label={t("Content rating")} hint={lockNote("contentRating")}>
              <input value={draft.contentRating} onChange={set("contentRating")} maxLength={20} />
            </Field>
          )}
          {topLevel && (
            <Field label={t("Genres")} hint={lockNote("genres") ?? t("Separated by commas")}>
              <input value={draft.genres} onChange={set("genres")} />
            </Field>
          )}
        </div>
        {topLevel && (
          <Field label={t("Tagline")} hint={lockNote("tagline")}>
            <input value={draft.tagline} onChange={set("tagline")} maxLength={500} />
          </Field>
        )}
        <Field label={t("Description")} hint={lockNote("overview")}>
          <textarea value={draft.overview} onChange={set("overview")} rows={5} maxLength={10000} />
        </Field>
        <Alert>{error}</Alert>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? t("Saving…") : t("Save")}
          </button>
          <button type="button" onClick={onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** The name of the service a picture comes from. */
function providerName(p?: string): string {
  return ({ tmdb: "TMDb", fanart: "fanart.tv", anilist: "AniList", coverart: "Cover Art Archive" } as Record<string, string>)[p ?? ""] ?? "TMDb";
}

// ── fix match ────────────────────────────────────────────────────────────

export function MatchDialog(props: { item: ItemDetail; onClose: () => void; onMatched: (id: string) => void }) {
  const { item } = props;
  const [query, setQuery] = useState(item.title);
  const [year, setYear] = useState(item.year ? String(item.year) : "");
  const [results, setResults] = useState<MatchCandidate[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState<string | null>(null);

  async function search(e?: FormEvent) {
    e?.preventDefault();
    setError("");
    setResults(null);
    setBusy("search");
    try {
      const q = new URLSearchParams({ q: query });
      if (year.trim()) q.set("year", year.trim());
      setResults(await api.get<MatchCandidate[]>(`/api/v1/admin/items/${item.id}/match?${q}`));
    } catch (e) {
      setError(message(e));
      setResults([]);
    } finally {
      setBusy(null);
    }
  }
  useEffect(() => {
    void search();
  }, []);

  async function choose(c: MatchCandidate) {
    setBusy(c.id);
    setError("");
    try {
      const body = c.provider === "anilist" ? { anilistId: c.id } : { tmdbId: c.id };
      const r = await api.post<{ id: string }>(`/api/v1/admin/items/${item.id}/match`, body);
      props.onMatched(r.id);
      props.onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(null);
    }
  }

  async function unmatch() {
    if (!(await ask(t("Remove the match? {title} goes back to what its file names and NFO files say.", { title: displayTitle(item.title) })))) return;
    setBusy("unmatch");
    try {
      const r = await api.del<{ id: string }>(`/api/v1/admin/items/${item.id}/match`);
      props.onMatched(r.id);
      props.onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(null);
    }
  }

  return (
    <Modal title={t("Fix match: {title}", { title: displayTitle(item.title) })} onClose={props.onClose} wide>
      <form className="search-row" onSubmit={search}>
        <input value={query} onChange={(e) => setQuery(e.target.value)} aria-label={t("Title")} placeholder={t("Title")} maxLength={200} />
        <input
          value={year}
          onChange={(e) => setYear(e.target.value)}
          aria-label={t("Year")}
          placeholder={t("Year")}
          inputMode="numeric"
          className="year-input"
        />
        <button type="submit" disabled={busy !== null}>
          {t("Search")}
        </button>
      </form>
      <Alert>{error}</Alert>
      {results === null && <p className="muted">{t("Searching…")}</p>}
      {results?.length === 0 && !error && <p className="muted">{t("Nothing found. Try another spelling or remove the year.")}</p>}
      <ul className="candidates">
        {results?.map((c) => {
          const current = item.externalIds?.[c.provider === "anilist" ? "anilist" : "tmdb"] === c.id;
          return (
            <li key={c.id}>
              <div className="cand-art">{c.posterUrl && <img src={c.posterUrl} alt="" loading="lazy" referrerPolicy="no-referrer" />}</div>
              <div className="grow">
                <strong>{c.title}</strong> {c.year ? <span className="muted">({c.year})</span> : null}
                {c.originalTitle && c.originalTitle !== c.title && <div className="muted small">{c.originalTitle}</div>}
                {c.overview && <div className="small clamp">{c.overview}</div>}
              </div>
              <button className={current ? "small" : "small primary"} disabled={busy !== null || current} onClick={() => void choose(c)}>
                {current ? t("Current") : busy === c.id ? t("Matching…") : t("Use this")}
              </button>
            </li>
          );
        })}
      </ul>
      <div className="actions">
        {item.matchState !== "unmatched" && (
          <button className="danger" disabled={busy !== null} onClick={() => void unmatch()}>
            {t("Remove match")}
          </button>
        )}
        <span className="spacer" />
        <button onClick={props.onClose}>{t("Close")}</button>
      </div>
    </Modal>
  );
}

// ── artwork ──────────────────────────────────────────────────────────────

const KIND_NAMES: Record<string, string> = {
  poster: N_("Poster"),
  backdrop: N_("Backdrop"),
  logo: N_("Logo"),
  still: N_("Still"),
  thumb: N_("Thumbnail"),
};

export function ArtworkDialog(props: { item: ItemDetail; onClose: () => void; onChanged: () => void }) {
  const { item } = props;
  const [images, setImages] = useState<ItemImage[] | null>(null);
  const [error, setError] = useState("");

  function load() {
    api
      .get<ItemImage[]>(`/api/v1/admin/items/${item.id}/images`)
      .then(setImages)
      .catch((e) => setError(message(e)));
  }
  useEffect(load, [item.id]);

  async function choose(img: ItemImage) {
    try {
      await api.put(`/api/v1/admin/items/${item.id}/images/${img.kind}`, { imageId: img.id });
      load();
      props.onChanged();
    } catch (e) {
      setError(message(e));
    }
  }

  const kinds = [...new Set((images ?? []).map((i) => i.kind))];
  return (
    <Modal title={t("Artwork: {title}", { title: displayTitle(item.title) })} onClose={props.onClose} wide>
      <Alert>{error}</Alert>
      {images === null && <p className="muted">{t("Loading…")}</p>}
      {images?.length === 0 && <p className="muted">{t("No artwork found for this title.")}</p>}
      {kinds.map((k) => (
        <section key={k} className="art-section">
          <h3>{KIND_NAMES[k] ? t(KIND_NAMES[k]) : k}</h3>
          <div className={k === "poster" ? "art-grid" : "art-grid wide"}>
            {images!
              .filter((i) => i.kind === k)
              .map((i) => (
                <button
                  key={i.id}
                  className={i.selected ? "art-choice selected" : "art-choice"}
                  onClick={() => void choose(i)}
                  aria-pressed={i.selected}
                  title={[i.source === "local" ? t("From the media folder") : t("From {provider}", { provider: providerName(i.provider) }), i.language?.toUpperCase(), i.width && `${i.width}×${i.height}`]
                    .filter(Boolean)
                    .join(" · ")}
                >
                  <img src={imageUrl(i.id)} alt="" loading="lazy" />
                  <span className="art-label small">
                    {i.source === "local" ? t("Local") : providerName(i.provider)}
                    {i.language ? ` · ${i.language.toUpperCase()}` : ""}
                  </span>
                </button>
              ))}
          </div>
        </section>
      ))}
      <div className="actions">
        <span className="spacer" />
        <button onClick={props.onClose}>{t("Close")}</button>
      </div>
    </Modal>
  );
}
