import { useCallback, useEffect, useState } from "react";
import { api, type Card, type Library } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { Grid } from "../media";
import { navigate } from "../router";

type Sort = "title" | "added" | "year" | "rating";

const PAGE = 120;

export function LibraryPage({ id, libraries, genre }: { id: string; libraries: Library[]; genre: string }) {
  const lib = libraries.find((l) => l.id === id);
  const [sort, setSort] = useState<Sort>(() => (localStorage.getItem(`muncher.sort.${id}`) as Sort) ?? "title");
  const [genres, setGenres] = useState<{ name: string; items: number }[]>([]);
  const [items, setItems] = useState<Card[] | null>(null);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState("");

  const load = useCallback(
    (offset = 0) => {
      api
        .get<{ total: number; items: Card[] }>(
          `/api/v1/libraries/${id}/items?sort=${sort}&limit=${PAGE}&offset=${offset}` +
            (genre ? `&genre=${encodeURIComponent(genre)}` : ""),
        )
        .then((r) => {
          setTotal(r.total);
          setItems((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
        })
        .catch((e) => setError(String(e.message ?? e)));
    },
    [id, sort, genre],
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

  function changeGenre(g: string) {
    navigate(g ? `/library/${id}?genre=${encodeURIComponent(g)}` : `/library/${id}`, true);
  }

  function changeSort(s: Sort) {
    localStorage.setItem(`muncher.sort.${id}`, s);
    setSort(s);
  }

  return (
    <>
      <div className="page-head">
        <h1>{lib?.name ?? "Library"}</h1>
        <span className="muted">{total > 0 && `${total} ${lib?.kind === "show" ? "shows" : "movies"}`}</span>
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
      <Alert>{error}</Alert>
      {items === null ? (
        <p className="muted">Loading…</p>
      ) : items.length === 0 ? (
        <p className="muted">
          {genre ? `No titles with the genre ${genre}.` : "Nothing here yet. If the library was just added, its first scan is still running."}
        </p>
      ) : (
        <>
          <Grid cards={items} />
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
