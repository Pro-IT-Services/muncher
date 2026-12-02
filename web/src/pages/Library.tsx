import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Card, type Library } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { Grid } from "../media";
import { count } from "../format";
import { navigate } from "../router";
import { MusicLibrary } from "./Music";
import { BooksLibrary } from "./Books";
import { PhotosLibrary } from "./Photos";

type Sort = "title" | "added" | "year" | "rating";

const PAGE = 120;

export function LibraryPage(props: {
  id: string;
  libraries: Library[];
  genre: string;
  isAdmin: boolean;
  view: string;
  album?: string;
  place?: string;
}) {
  const lib = props.libraries.find((l) => l.id === props.id);
  if (lib?.kind === "photo") {
    const v = props.view;
    const view = v === "albums" || v === "places" || v === "videos" || v === "favorites" ? v : "timeline";
    return <PhotosLibrary lib={lib} view={view} album={props.album ?? ""} place={props.place ?? ""} />;
  }
  if (lib?.kind === "book") {
    const v = props.view;
    const view = v === "books" || v === "audiobooks" || v === "authors" || v === "series" ? v : "all";
    return <BooksLibrary lib={lib} view={view} genre={props.genre} />;
  }
  if (lib?.kind === "music") {
    const view = props.view === "artists" || props.view === "tracks" ? props.view : "albums";
    return <MusicLibrary lib={lib} view={view} genre={props.genre} />;
  }
  return <VideoLibrary {...props} />;
}

function VideoLibrary({ id, libraries, genre, view, isAdmin }: { id: string; libraries: Library[]; genre: string; view: string; isAdmin: boolean }) {
  const lib = libraries.find((l) => l.id === id);
  // Anime and documentary libraries hold movies and shows together.
  const mixed = lib?.kind === "anime" || lib?.kind === "documentary";
  const type = mixed && (view === "movies" || view === "shows") ? view.slice(0, -1) : "";
  const [sort, setSort] = useState<Sort>(() => (localStorage.getItem(`muncher.sort.${id}`) as Sort) ?? "title");
  const [genres, setGenres] = useState<{ name: string; items: number }[]>([]);
  const [items, setItems] = useState<Card[] | null>(null);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState("");
  const [selecting, setSelecting] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  const load = useCallback(
    (offset = 0) => {
      api
        .get<{ total: number; items: Card[] }>(
          `/api/v1/libraries/${id}/items?sort=${sort}&limit=${PAGE}&offset=${offset}` +
            (genre ? `&genre=${encodeURIComponent(genre)}` : "") +
            (type ? `&type=${type}` : ""),
        )
        .then((r) => {
          setTotal(r.total);
          setItems((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
        })
        .catch((e) => setError(String(e.message ?? e)));
    },
    [id, sort, genre, type],
  );
  useEffect(() => load(0), [load]);
  const loadGenres = useCallback(() => {
    api
      .get<{ name: string; items: number }[]>(`/api/v1/libraries/${id}/genres`)
      .then(setGenres)
      .catch(() => undefined);
  }, [id]);
  useEffect(loadGenres, [loadGenres]);
  useLiveEvent<{ libraryId: string }>("library.updated", (e) => {
    if (e.libraryId === id) {
      load(0);
      loadGenres();
    }
  });

  function go(v: string, g = genre) {
    const q = new URLSearchParams();
    if (v) q.set("view", v);
    if (g) q.set("genre", g);
    const qs = q.toString();
    navigate(`/library/${id}${qs ? `?${qs}` : ""}`, true);
  }

  function changeGenre(g: string) {
    go(type ? `${type}s` : "", g);
  }

  function changeSort(s: Sort) {
    localStorage.setItem(`muncher.sort.${id}`, s);
    setSort(s);
  }

  return (
    <>
      <div className="page-head">
        <h1>{lib?.name ?? "Library"}</h1>
        <span className="muted">
          {mixed && lib
            ? `${count(lib.counts.movies, "movie")}, ${count(lib.counts.shows, "show")}`
            : total > 0 && count(total, lib?.kind === "show" ? "show" : "movie")}
        </span>
        <span className="spacer" />
        {(genres.length > 0 || genre) && (
          <label className="sort">
            <span className="muted small">Genre</span>
            <select value={genre} onChange={(e) => changeGenre(e.target.value)}>
              <option value="">All</option>
              {genre && !genres.some((g) => g.name === genre) && <option value={genre}>{genre}</option>}
              {genres.map((g) => (
                <option key={g.name} value={g.name}>
                  {g.name} ({g.items})
                </option>
              ))}
            </select>
          </label>
        )}
        {isAdmin && (
          <button
            className="small"
            onClick={() => {
              setSelecting(!selecting);
              setSelected(new Set());
            }}
          >
            {selecting ? "Done" : "Edit several"}
          </button>
        )}
        <label className="sort">
          <span className="muted small">Sort</span>
          <select value={sort} onChange={(e) => changeSort(e.target.value as Sort)}>
            <option value="title">Title</option>
            <option value="added">Recently added</option>
            <option value="year">Year</option>
            <option value="rating">Rating</option>
          </select>
        </label>
      </div>
      {mixed && (
        <nav className="tabs" aria-label={lib?.name}>
          {[
            ["", "All"],
            ["movies", "Movies"],
            ["shows", "Shows"],
          ].map(([v, label]) => (
            <a
              key={v}
              href={`/library/${id}${v ? `?view=${v}` : ""}`}
              className={(type ? `${type}s` : "") === v ? "tab active" : "tab"}
              aria-current={(type ? `${type}s` : "") === v ? "page" : undefined}
              onClick={(e) => {
                e.preventDefault();
                go(v);
              }}
            >
              {label}
            </a>
          ))}
        </nav>
      )}
      <Alert>{error}</Alert>
      {items === null ? (
        <p className="muted">Loading…</p>
      ) : items.length === 0 ? (
        <p className="muted">
          {genre ? `No titles with the genre ${genre}.` : "Nothing here yet. If the library was just added, its first scan is still running."}
        </p>
      ) : (
        <>
          {selecting ? (
            <>
              <BulkBar
                ids={[...selected]}
                onDone={() => {
                  load(0);
                  loadGenres();
                }}
              />
              <div className="actions">
                <button className="small" onClick={() => setSelected(new Set(items.map((c) => c.id)))}>
                  Select all {items.length < total ? `${items.length} shown` : ""}
                </button>
                <button className="small" onClick={() => setSelected(new Set())}>
                  Select none
                </button>
                <span className="muted small">{selected.size} selected</span>
              </div>
              <ul className="list select-list">
                {items.map((c) => (
                  <li key={c.id}>
                    <label className="check grow">
                      <input
                        type="checkbox"
                        checked={selected.has(c.id)}
                        onChange={(e) => {
                          const next = new Set(selected);
                          if (e.target.checked) next.add(c.id);
                          else next.delete(c.id);
                          setSelected(next);
                        }}
                      />
                      <span>
                        {c.title} {c.year && <span className="muted">({c.year})</span>}
                      </span>
                    </label>
                  </li>
                ))}
              </ul>
            </>
          ) : (
            <Grid cards={items} />
          )}
          {items.length < total && (
            <div className="actions center-row">
              <button onClick={() => load(items.length)}>Show more</button>
            </div>
          )}
        </>
      )}
    </>
  );
}

const split = (v: string) =>
  v
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

/** Changes the selected titles at once. Changed fields are kept on refresh, as with single edits. */
function BulkBar({ ids, onDone }: { ids: string[]; onDone: () => void }) {
  const [add, setAdd] = useState("");
  const [remove, setRemove] = useState("");
  const [rating, setRating] = useState("");
  const [unlock, setUnlock] = useState(false);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNote("");
    const body: Record<string, unknown> = { itemIds: ids, addGenres: split(add), removeGenres: split(remove) };
    if (rating.trim()) body.contentRating = rating.trim();
    if (unlock) body.unlock = ["genres", "contentRating"];
    try {
      const r = await api.post<{ updated: number }>("/api/v1/admin/items/bulk", body);
      setNote(`${r.updated} title(s) changed.`);
      setAdd("");
      setRemove("");
      setRating("");
      onDone();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const nothing = !add.trim() && !remove.trim() && !rating.trim() && !unlock;
  return (
    <form className="panel bulk-bar" onSubmit={submit}>
      <div className="inline-form">
        <label>
          <span className="muted small">Add genres</span> <input value={add} onChange={(e) => setAdd(e.target.value)} placeholder="Classic, Noir" />
        </label>
        <label>
          <span className="muted small">Remove genres</span> <input value={remove} onChange={(e) => setRemove(e.target.value)} />
        </label>
        <label>
          <span className="muted small">Age rating</span> <input value={rating} onChange={(e) => setRating(e.target.value)} size={6} placeholder="PG-13" />
        </label>
        <label className="check" title="Let the next metadata refresh replace genres and the age rating again">
          <input type="checkbox" checked={unlock} onChange={(e) => setUnlock(e.target.checked)} /> Unlock genres and rating
        </label>
        <button className="primary" disabled={busy || ids.length === 0 || nothing}>
          Change {ids.length} title(s)
        </button>
      </div>
      <Alert>{error}</Alert>
      <Alert kind="ok">{note}</Alert>
    </form>
  );
}
