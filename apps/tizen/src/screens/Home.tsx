import { useState } from "react";
import type { Card } from "../api";
import { CardView, Rail, useApp, useData, useRestoreFocus } from "../app";
import { duration, episodeCode, timeLeft } from "../format";

type Row = { title: string; cards: Card[]; wide?: boolean };

/**
 * Home: the focused title's artwork and details on top, then Continue watching (one row across
 * all libraries) and what was added to each library. Nothing plays by itself.
 */
export function HomeScreen() {
  const { api, go } = useApp();
  const { data: rows, error } = useData<Row[]>("home", async () => {
    const [home, libs] = await Promise.all([api.home(), api.libraries()]);
    const video = libs.filter((l) => ["movie", "show", "anime", "documentary"].indexOf(l.kind) >= 0);
    const added = await Promise.all(video.map(async (l) => ({ title: `Recently added in ${l.name}`, cards: (await api.libraryItems(l.id, "added", 0, 20)).items })));
    const rows: Row[] = [];
    if (home.continueWatching?.length) rows.push({ title: "Continue watching", cards: home.continueWatching, wide: true });
    return rows.concat(added.filter((r) => r.cards.length > 0));
  });
  const [hero, setHero] = useState<Card | null>(null);
  useRestoreFocus(!!rows && rows.length > 0);
  const shown = hero ?? rows?.[0]?.cards[0] ?? null;

  const open = (c: Card) => {
    if (c.kind === "movie" || c.kind === "episode") {
      // Continue watching plays straight away; elsewhere a title opens its page.
      go({ name: "play", id: c.id, startMs: c.positionMs ?? 0 });
    } else {
      go({ name: "item", id: c.id });
    }
  };

  return (
    <>
      <Rail current="home" />
      <div className="screen" data-main="" data-group="main">
        {shown && <Hero card={shown} />}
        {error && <p className="body error" style={{ position: "absolute", left: 56, top: 120 }}>Can't load Home: {error}</p>}
        {rows && rows.length === 0 && (
          <p className="body" style={{ position: "absolute", left: 56, top: 560 }}>
            Nothing here yet. Add a library on the web under Server → Libraries.
          </p>
        )}
        <div className="rows" data-scroll-y="560">
          {rows?.map((row, ri) => (
            <section key={row.title} style={{ marginBottom: 40 }}>
              <h2 className="row-heading">{row.title}</h2>
              <div className="row" data-scroll-x="" data-group={`row-${ri}`}>
                {row.cards.map((c, ci) => (
                  <CardView
                    key={c.id}
                    card={c}
                    wide={row.wide}
                    image={api.imageUrl(row.wide ? c.backdropId ?? c.posterId : c.posterId)}
                    focusKey={`${row.title}/${c.id}`}
                    isDefault={ri === 0 && ci === 0}
                    onFocus={() => setHero(c)}
                    onOpen={() => (row.wide ? open(c) : go({ name: "item", id: c.id }))}
                  />
                ))}
              </div>
            </section>
          ))}
        </div>
      </div>
    </>
  );
}

function Hero({ card }: { card: Card }) {
  const { api } = useApp();
  const img = api.imageUrl(card.backdropId ?? card.posterId);
  const line = [
    card.kind === "episode" ? card.title : null,
    episodeCode(card),
    card.year ? String(card.year) : null,
    card.runtimeMs && !card.positionMs ? duration(card.runtimeMs) : null,
    timeLeft(card),
  ].filter(Boolean);
  return (
    <div className="hero">
      {img && <div className="backdrop" style={{ backgroundImage: `url("${img}")` }} />}
      <div className="shade-x" />
      <div className="shade-y" />
      <div className="text">
        <h1 className="title">{card.showTitle ?? card.title}</h1>
        <div className="meta">{line.map((t) => <span key={t!}>{t}</span>)}</div>
      </div>
    </div>
  );
}
