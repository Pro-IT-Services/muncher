// Watch order of an anime on its page: series, films, OVAs and specials in
// the order they came out (AniList), linked to what is in the library.
import { useEffect, useState } from "react";
import { api, type Card } from "./api";
import { count, N_, t } from "./i18n";
import { Link } from "./router";

export type WatchEntry = {
  anilistId: number;
  title: string;
  format: string;
  year?: number;
  episodes?: number;
  side: boolean;
  itemId?: string;
  seasonId?: string;
  seasonNumber?: number;
  current: boolean;
};

const FORMATS: Record<string, string> = {
  TV: N_("TV series"),
  TV_SHORT: N_("Short series"),
  MOVIE: N_("Movie"),
  OVA: N_("OVA"),
  ONA: N_("Web series"),
  SPECIAL: N_("Special"),
};

export type WatchOrderData = {
  entries: WatchEntry[];
  /** A series' seasons and films in the library, in watch order. */
  shelf: Card[];
  /** Whether this person sees the whole list (their choice or the server's). */
  showList: boolean;
};

const EMPTY: WatchOrderData = { entries: [], shelf: [], showList: false };

/** The watch order of an anime series, season or film; empty for anything
 *  else, and while AniList is asked (the first time can take a few seconds). */
export function useWatchOrder(id: string, enabled: boolean): WatchOrderData {
  const [data, setData] = useState<WatchOrderData>(EMPTY);
  useEffect(() => {
    setData(EMPTY);
    if (!enabled) return;
    let live = true;
    api
      .get<WatchOrderData>(`/api/v1/items/${id}/watch-order`)
      .then((r) => live && setData({ ...EMPTY, ...r }))
      .catch(() => live && setData(EMPTY));
    return () => {
      live = false;
    };
  }, [id, enabled]);
  return data;
}

/** A series' seasons row in watch order: its seasons and the films (and
 *  other series) of the story that are in the library; seasons the watch
 *  order does not know (specials) after them. */
export function seasonsInWatchOrder(children: Card[], shelf: Card[]): Card[] {
  if (shelf.length === 0) return children;
  const inShelf = new Set(shelf.map((c) => c.id));
  return [...shelf, ...children.filter((c) => !inShelf.has(c.id))];
}

/** The whole watch order, titles not in the library included. */
export function WatchOrder({ data }: { data: WatchOrderData }) {
  const { entries } = data;
  if (!data.showList || entries.length < 2) return null;
  return (
    <section className="row watch-order">
      <h2>{t("Watch order")}</h2>
      <p className="muted small">{t("Everything in this story, in the order it came out (from AniList).")}</p>
      <ol>
        {entries.map((e) => {
          const to = e.seasonId ? `/item/${e.seasonId}` : e.itemId ? `/item/${e.itemId}` : "";
          const facts = [
            t(FORMATS[e.format] ?? e.format),
            e.seasonNumber ? t("Season {n}", { n: e.seasonNumber }) : "",
            e.year ? String(e.year) : "",
            e.episodes && e.format !== "MOVIE" ? count(e.episodes, "episode") : "",
          ].filter(Boolean);
          return (
            <li key={e.anilistId} className={[e.current ? "current" : "", to ? "" : "absent"].join(" ").trim()}>
              <span className="grow">
                {to ? <Link to={to}>{e.title}</Link> : <span>{e.title}</span>}
                <span className="muted small"> · {facts.join(" · ")}</span>
              </span>
              {e.side && <span className="badge">{t("Side story")}</span>}
              {!to && <span className="muted small">{t("Not in your library")}</span>}
            </li>
          );
        })}
      </ol>
    </section>
  );
}
