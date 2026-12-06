import { useState } from "react";
import type { Card, PersonHit } from "../api";
import { CardView, Rail, useApp, useRestoreFocus } from "../app";
import { useImage } from "../images";
import { SearchBox, useSearch, watchable } from "../search";

// What was searched for last, shown again when coming Back to this screen.
let lastQuery = "";

/**
 * Search across every library: movies and shows, episodes, and people, as you type. Opened
 * from the rail it starts empty; coming Back to it keeps the search.
 */
export function SearchScreen() {
  const { api, go, route } = useApp();
  const [q, setQ] = useState(() => (route.focusKey !== undefined ? lastQuery : ""));
  const { result, waiting, error } = useSearch(api, q);
  const items = (result?.items ?? []).filter((c) => watchable.indexOf(c.kind) >= 0);
  const titles = items.filter((c) => c.kind !== "episode");
  const episodes = items.filter((c) => c.kind === "episode");
  const people = result?.people ?? [];
  useRestoreFocus(!q.trim() || !!result);
  const change = (v: string) => {
    setQ(v);
    lastQuery = v;
  };

  let note = "";
  if (!q.trim()) note = "Type a title, an episode's name or a person.";
  else if (error) note = `Can't search: ${error}`;
  else if (result && !waiting && titles.length + episodes.length + people.length === 0) note = `Nothing matches “${q.trim()}”.`;

  return (
    <>
      <Rail current="search" />
      <div className="screen" data-main="" data-group="main">
        <div className="search">
          <div className="search-top">
            <h1 className="page-heading">Search</h1>
            <SearchBox value={q} onChange={change} placeholder="Titles, episodes, people" focusKey="search-input" isDefault autoFocus={route.focusKey === undefined} />
          </div>
          <div className="results" data-scroll-y="40">
            {note && <p className={`body${error ? " error" : ""}`} style={{ marginLeft: 48 }}>{note}</p>}
            {titles.length > 0 && (
              <section>
                <h2 className="row-heading">Movies and shows</h2>
                <div className="row" data-scroll-x="" data-group="found-titles">
                  {titles.map((c) => (
                    <CardView key={c.id} card={c} image={api.imageUrl(c.posterId)} focusKey={`t-${c.id}`} onOpen={() => go({ name: "item", id: c.id })} />
                  ))}
                </div>
              </section>
            )}
            {episodes.length > 0 && (
              <section>
                <h2 className="row-heading">Episodes</h2>
                <div className="row" data-scroll-x="" data-group="found-episodes">
                  {episodes.map((c: Card) => (
                    <CardView
                      key={c.id}
                      card={c}
                      wide
                      image={api.imageUrl(c.backdropId ?? c.posterId)}
                      focusKey={`e-${c.id}`}
                      onOpen={() => go({ name: "item", id: c.id })}
                    />
                  ))}
                </div>
              </section>
            )}
            {people.length > 0 && (
              <section>
                <h2 className="row-heading">People</h2>
                <div className="people row" data-scroll-x="" data-group="found-people">
                  {people.map((p) => (
                    <PersonCard key={p.id} p={p} onOpen={() => go({ name: "person", id: p.id })} />
                  ))}
                </div>
              </section>
            )}
          </div>
        </div>
      </div>
    </>
  );
}

function PersonCard({ p, onOpen }: { p: PersonHit; onOpen: () => void }) {
  const { api } = useApp();
  const src = useImage(api.imageUrl(p.imageId), api.token);
  return (
    <div className="person" data-focus="" data-key={`p-${p.id}`} tabIndex={-1} onClick={onOpen}>
      <div className="face">{src ? <img src={src} alt="" /> : initials(p.name)}</div>
      <div className="n">{p.name}</div>
      {!!p.credits && <div className="c">{p.credits === 1 ? "1 title" : `${p.credits} titles`}</div>}
    </div>
  );
}

export function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0])
    .join("");
}
