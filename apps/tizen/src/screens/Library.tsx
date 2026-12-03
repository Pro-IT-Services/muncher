import { useEffect, useState } from "react";
import type { Card } from "../api";
import { CardView, Rail, useApp, useData, useRestoreFocus } from "../app";

const sorts: [string, string][] = [
  ["added", "Recently added"],
  ["title", "A to Z"],
  ["year", "Year"],
  ["rating", "Rating"],
];

/** A library as a poster grid with sort choices; more titles load as focus nears the end. */
export function LibraryScreen({ id, title }: { id: string; title: string }) {
  const { api, go } = useApp();
  const [sort, setSort] = useState("added");
  const { data: first } = useData(`library/${id}/${sort}`, () => api.libraryItems(id, sort, 0, 120));
  const [more, setMore] = useState<Card[]>([]);
  const [loading, setLoading] = useState(false);
  useEffect(() => setMore([]), [id, sort]);
  const cards = (first?.items ?? []).concat(more);
  const total = first?.total ?? -1;
  useRestoreFocus(cards.length > 0);

  const loadMore = () => {
    if (loading || total < 0 || cards.length >= total) return;
    setLoading(true);
    api.libraryItems(id, sort, cards.length, 120).then(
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
            {total >= 0 && <span className="caption">{total === 1 ? "1 title" : `${total} titles`}</span>}
          </div>
          <div className="sorts" data-group="sorts">
            {sorts.map(([key, label]) => (
              <div key={key} className="btn" data-focus="" data-key={`sort-${key}`} tabIndex={-1} onClick={() => setSort(key)}>
                {key === sort ? `✓ ${label}` : label}
              </div>
            ))}
          </div>
          <div className="grid" data-scroll-y="40" data-group="grid">
            {cards.map((c, i) => (
              <CardView
                key={c.id}
                card={c}
                image={api.imageUrl(c.posterId)}
                focusKey={c.id}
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
