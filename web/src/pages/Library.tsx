import { useCallback, useEffect, useState } from "react";
import { api, type Card, type Library } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { Grid } from "../media";

const PAGE = 120;

export function LibraryPage({ id, libraries }: { id: string; libraries: Library[] }) {
  const lib = libraries.find((l) => l.id === id);
  const [sort, setSort] = useState<"title" | "added" | "year">(
    () => (localStorage.getItem(`muncher.sort.${id}`) as "title" | "added" | "year") ?? "title",
  );
  const [items, setItems] = useState<Card[] | null>(null);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState("");

  const load = useCallback(
    (offset = 0) => {
      api
        .get<{ total: number; items: Card[] }>(`/api/v1/libraries/${id}/items?sort=${sort}&limit=${PAGE}&offset=${offset}`)
        .then((r) => {
          setTotal(r.total);
          setItems((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
        })
        .catch((e) => setError(String(e.message ?? e)));
    },
    [id, sort],
  );
  useEffect(() => load(0), [load]);
  useLiveEvent<{ libraryId: string }>("library.updated", (e) => {
    if (e.libraryId === id) load(0);
  });

  function changeSort(s: "title" | "added" | "year") {
    localStorage.setItem(`muncher.sort.${id}`, s);
    setSort(s);
  }

  return (
    <>
      <div className="page-head">
        <h1>{lib?.name ?? "Library"}</h1>
        <span className="muted">{total > 0 && `${total} ${lib?.kind === "show" ? "shows" : "movies"}`}</span>
        <span className="spacer" />
        <label className="sort">
          <span className="muted small">Sort</span>
          <select value={sort} onChange={(e) => changeSort(e.target.value as "title" | "added" | "year")}>
            <option value="title">Title</option>
            <option value="added">Recently added</option>
            <option value="year">Year</option>
          </select>
        </label>
      </div>
      <Alert>{error}</Alert>
      {items === null ? (
        <p className="muted">Loading…</p>
      ) : items.length === 0 ? (
        <p className="muted">Nothing here yet. If the library was just added, its first scan is still running.</p>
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
