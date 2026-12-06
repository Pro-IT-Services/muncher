import { useEffect, useState } from "react";
import type { Card } from "../api";
import { CardView, Rail, useApp, useData, useRestoreFocus } from "../app";
import { SearchBox, useSearch } from "../search";

/** Each sort's name first one way (newest, A, highest), then reversed. */
const sorts: [string, string, string][] = [
  ["added", "Recently added", "Oldest added"],
  ["title", "A to Z", "Z to A"],
  ["year", "Newest year", "Oldest year"],
  ["rating", "Highest rated", "Lowest rated"],
];

// Each library's search, kept for coming Back to it.
const queries = new Map<string, string>();

/**
 * A library as a poster grid with a search box and sort choices; choosing the current sort
 * again turns it round. More titles load as focus nears the end. While searching, the grid
 * shows the library's matches, best first; choosing a sort ends the search.
 */
export function LibraryScreen({ id, title }: { id: string; title: string }) {
  const { api, go, route } = useApp();
  const [sort, setSort] = useState("added");
  const [reverse, setReverse] = useState(false);
  const [q, setQ] = useState(() => (route.focusKey !== undefined ? queries.get(id) ?? "" : ""));
  const searching = q.trim() !== "";
  const found = useSearch(api, q, id);
  const change = (v: string) => {
    setQ(v);
    queries.set(id, v);
  };
  const { data: first } = useData(`library/${id}/${sort}/${reverse}`, () => api.libraryItems(id, sort, 0, 120, reverse));
  const [more, setMore] = useState<Card[]>([]);
  const [loading, setLoading] = useState(false);
  useEffect(() => setMore([]), [id, sort, reverse]);
  const choose = (key: string) => {
    if (searching) {
      // Ends the search and lists the library this way (as it was, if it is the current sort).
      change("");
      if (key !== sort) {
        setSort(key);
        setReverse(false);
      }
    } else if (key === sort) setReverse(!reverse);
    else {
      setSort(key);
      setReverse(false);
    }
  };
  const all = (first?.items ?? []).concat(more);
  const total = first?.total ?? -1;
  const cards = searching ? found.result?.items ?? [] : all;
  useRestoreFocus(cards.length > 0 || (searching && !!found.result));

  const loadMore = () => {
    if (searching || loading || total < 0 || all.length >= total) return;
    setLoading(true);
    api.libraryItems(id, sort, all.length, 120, reverse).then(
      (page) => {
        setMore((m) => m.concat(page.items));
        setLoading(false);
      },
      () => setLoading(false),
    );
  };

  return (
    <>
      <Rail current={id} />
      <div className="screen" data-main="" data-group="main">
        <div className="library">
          <div className="heading">
            <h1 className="page-heading">{title}</h1>
            {searching ? (
              found.result && !found.waiting && <span className="caption">{count(cards.length, "match", "matches")}</span>
            ) : (
              total >= 0 && <span className="caption">{count(total, "title", "titles")}</span>
            )}
          </div>
          <div className="sorts" data-group="sorts">
            <SearchBox value={q} onChange={change} placeholder={`Search ${title}`} focusKey="library-search" className="small" />
            {sorts.map(([key, label, reversed]) => (
              <div
                key={key}
                className={`btn${key === sort && !searching ? " on" : ""}`}
                data-focus=""
                data-key={`sort-${key}`}
                tabIndex={-1}
                onClick={() => choose(key)}
              >
                {key === sort && !searching ? (
                  <>
                    <span className="arrow">{reverse ? "↑" : "↓"}</span>
                    {reverse ? reversed : label}
                  </>
                ) : (
                  label
                )}
              </div>
            ))}
          </div>
          {searching && found.error && <p className="body error">Can't search: {found.error}</p>}
          {searching && found.result && !found.waiting && cards.length === 0 && <p className="body">Nothing in {title} matches “{q.trim()}”.</p>}
          <div className="grid" data-scroll-y="40" data-group="grid">
            {cards.map((c, i) => (
              <CardView
                key={c.id}
                card={c}
                image={api.imageUrl(c.posterId)}
                focusKey={searching ? `s-${c.id}` : c.id}
                isDefault={i === 0}
                onFocus={() => i > cards.length - 22 && loadMore()}
                onOpen={() => go({ name: "item", id: c.id })}
              />
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

function count(n: number, one: string, many: string): string {
  return n === 1 ? `1 ${one}` : `${n} ${many}`;
}
