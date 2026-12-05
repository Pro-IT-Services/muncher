import { useState } from "react";
import { EyeSlashIcon, ThumbsDownIcon, ThumbsUpIcon, XIcon } from "@phosphor-icons/react";
import { api, type Card } from "./api";
import { count } from "./format";
import { t } from "./i18n";
import { displayTitle, MediaCard, Poster } from "./media";
import { Link } from "./router";

// Home and watching: hiding from Continue Watching, the watchlist, thumbs
// and the show-page switches. Every call acts on the signed-in person only.

/** A watchlist entry: a library title (card) or a Discover title still
 *  waiting for the library (tmdbId). */
export type WatchlistEntry = {
  id: string;
  kind: "movie" | "show";
  title: string;
  itemId?: string;
  card?: Card;
  tmdbId?: number;
  year?: number;
  posterUrl?: string;
  addedAt: string;
  /** It was waiting for the library and has come. */
  arrived?: boolean;
};

export type MissingEpisodes = {
  enabled: boolean;
  unavailable?: boolean;
  seasons: { season: number; episodes: { number: number; title?: string; airDate?: string }[] }[];
};

export const hideFromContinue = (id: string, hidden: boolean) => api.put(`/api/v1/items/${id}/continue-hidden`, { hidden });
export const rateTitle = (id: string, rating: -1 | 0 | 1) => api.put<{ rating: number }>(`/api/v1/items/${id}/rating`, { rating });
/** Thumbs up and down for a title or a song: pressing the one that is on takes it back. */
export function Thumbs({ rating, onRate, compact = false }: { rating: number; onRate: (v: -1 | 0 | 1) => void; compact?: boolean }) {
  const cls = compact ? "icon-btn" : undefined;
  return (
    <span className="thumbs">
      <button className={cls} aria-pressed={rating === 1} title={t("I like this")} aria-label={t("I like this")} onClick={() => onRate(rating === 1 ? 0 : 1)}>
        <ThumbsUpIcon weight={rating === 1 ? "fill" : "regular"} aria-hidden />
      </button>
      <button className={cls} aria-pressed={rating === -1} title={t("I don't like this")} aria-label={t("I don't like this")} onClick={() => onRate(rating === -1 ? 0 : -1)}>
        <ThumbsDownIcon weight={rating === -1 ? "fill" : "regular"} aria-hidden />
      </button>
    </span>
  );
}

export const watchlistItem = (id: string, on: boolean) => api.put(`/api/v1/items/${id}/watchlist`, { watchlist: on });
export const watchlistTmdb = (kind: "movie" | "show", tmdbId: number, on: boolean) =>
  on ? api.put(`/api/v1/watchlist/tmdb/${kind}/${tmdbId}`, {}) : api.del(`/api/v1/watchlist/tmdb/${kind}/${tmdbId}`);
export const loadWatchlist = () => api.get<{ items: WatchlistEntry[] }>("/api/v1/watchlist").then((r) => r.items);

/** Continue Watching with Next Up: each card can be hidden, with an undo.
 *  Progress is kept; playing the title again shows it again. */
export function ContinueRow({ cards, onChanged }: { cards: Card[]; onChanged: () => void }) {
  const [hidden, setHidden] = useState<Card | null>(null);
  const [gone, setGone] = useState<Set<string>>(new Set());
  const [error, setError] = useState("");
  // An episode card stands for its show.
  const target = (c: Card) => (c.kind === "episode" && c.showId ? c.showId : c.id);

  async function hide(c: Card) {
    setError("");
    try {
      await hideFromContinue(target(c), true);
      setGone((g) => new Set(g).add(c.id));
      setHidden(c);
    } catch (e) {
      setError(String((e as Error).message ?? e));
    }
  }
  async function undo() {
    if (!hidden) return;
    const c = hidden;
    setHidden(null);
    try {
      await hideFromContinue(target(c), false);
      setGone((g) => {
        const n = new Set(g);
        n.delete(c.id);
        return n;
      });
      onChanged();
    } catch (e) {
      setError(String((e as Error).message ?? e));
    }
  }

  const shownCards = cards.filter((c) => !gone.has(c.id));
  if (shownCards.length === 0 && !hidden && !error) return null;
  const name = hidden ? (hidden.kind === "episode" && hidden.showTitle ? hidden.showTitle : displayTitle(hidden.title)) : "";
  return (
    <section className="row">
      <h2>{t("Continue watching")}</h2>
      {hidden && (
        <div className="alert alert-info rec-undo" role="status">
          <span>{t("{title} is hidden from Continue Watching. Your progress is kept.", { title: name })}</span>
          <button className="link" onClick={() => void undo()}>
            {t("Undo")}
          </button>
        </div>
      )}
      {error && (
        <div className="alert alert-error" role="alert">
          {error}
        </div>
      )}
      <div className="row-scroll wide">
        {shownCards.map((c) => (
          <div key={c.id} className="rec-card">
            <MediaCard card={c} wide />
            <button
              className="rec-dismiss"
              title={t("Hide from Continue Watching")}
              aria-label={t("Hide {title} from Continue Watching", { title: c.kind === "episode" && c.showTitle ? c.showTitle : displayTitle(c.title) })}
              onClick={() => void hide(c)}
            >
              <EyeSlashIcon weight="bold" aria-hidden />
            </button>
          </div>
        ))}
      </div>
    </section>
  );
}

/** A watchlist entry as a card: library titles open their page, titles
 *  still waiting open their Discover page, where they can be requested. */
export function WatchlistCard({ entry, onRemove }: { entry: WatchlistEntry; onRemove?: (e: WatchlistEntry) => void }) {
  return (
    <div className="rec-card">
      {entry.card ? (
        <MediaCard card={entry.card} note={entry.arrived ? t("Now in the library") : undefined} />
      ) : (
        <Link to={`/discover/${entry.kind}/${entry.tmdbId}`} className="card-link" title={entry.title}>
          <div className="card-art">
            <Poster title={entry.title} src={entry.posterUrl} />
          </div>
          <div className="card-title">{entry.title}</div>
          <div className="card-sub muted">{entry.year ?? ""}</div>
          <div className="card-sub card-note">{t("Waiting for the library")}</div>
        </Link>
      )}
      {onRemove && (
        <button
          className="rec-dismiss"
          title={t("Remove from watchlist")}
          aria-label={t("Remove {title} from watchlist", { title: entry.title })}
          onClick={() => onRemove(entry)}
        >
          <XIcon weight="bold" aria-hidden />
        </button>
      )}
    </div>
  );
}

/** A row of the watchlist for Home. */
export function WatchlistRow({ entries }: { entries: WatchlistEntry[] }) {
  if (entries.length === 0) return null;
  return (
    <section className="row">
      <h2>
        <Link to="/watchlist" className="crumb">
          {t("Your watchlist")}
        </Link>{" "}
        <span className="muted small">{count(entries.length, "title")}</span>
      </h2>
      <div className="row-scroll">
        {entries.slice(0, 20).map((e) => (
          <WatchlistCard key={e.id} entry={e} />
        ))}
      </div>
    </section>
  );
}
