import { useCallback, useEffect, useState } from "react";
import { Alert } from "../components";
import { t } from "../i18n";
import { loadWatchlist, watchlistItem, watchlistTmdb, WatchlistCard, type WatchlistEntry } from "../watching";

/** The person's watchlist: titles in the library, and Discover titles
 *  waiting for it (open one to request it). */
export function WatchlistPage() {
  const [entries, setEntries] = useState<WatchlistEntry[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    loadWatchlist()
      .then(setEntries)
      .catch((e) => setError(String(e.message ?? e)));
  }, []);
  useEffect(load, [load]);

  async function remove(e: WatchlistEntry) {
    setError("");
    try {
      if (e.itemId) await watchlistItem(e.itemId, false);
      else if (e.tmdbId) await watchlistTmdb(e.kind, e.tmdbId, false);
      load();
    } catch (err) {
      setError(String((err as Error).message ?? err));
    }
  }

  if (!entries) return error ? <Alert>{error}</Alert> : <p className="muted">{t("Loading…")}</p>;
  const here = entries.filter((e) => e.card);
  const waiting = entries.filter((e) => !e.card);
  return (
    <>
      <h1>{t("Your watchlist")}</h1>
      <Alert>{error}</Alert>
      {entries.length === 0 && (
        <p className="muted">{t("Nothing on your watchlist yet. Add titles from their pages or from Discover.")}</p>
      )}
      {here.length > 0 && (
        <section className="row">
          <h2>{t("In the library")}</h2>
          <div className="grid">
            {here.map((e) => (
              <WatchlistCard key={e.id} entry={e} onRemove={(x) => void remove(x)} />
            ))}
          </div>
        </section>
      )}
      {waiting.length > 0 && (
        <section className="row">
          <h2>{t("Waiting for the library")}</h2>
          <p className="muted small">{t("You are told when one of these arrives. Open one to request it.")}</p>
          <div className="grid">
            {waiting.map((e) => (
              <WatchlistCard key={e.id} entry={e} onRemove={(x) => void remove(x)} />
            ))}
          </div>
        </section>
      )}
    </>
  );
}
