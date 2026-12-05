import { useCallback, useEffect, useState } from "react";
import { api, type Card, type Library, type RecRow } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { features } from "../features";
import { t } from "../i18n";
import { Row } from "../media";
import { RecommendationRows } from "../recommend";
import { Link } from "../router";
import { ContinueRow, loadWatchlist, WatchlistRow, type WatchlistEntry } from "../watching";

export function Home({ libraries, isAdmin }: { libraries: Library[]; isAdmin: boolean }) {
  const [rows, setRows] = useState<{ continueWatching: Card[]; recentlyAdded: Card[] } | null>(null);
  const [recs, setRecs] = useState<RecRow[]>([]);
  const [error, setError] = useState("");

  const loadRecs = useCallback(() => {
    if (!features().recommendations) return setRecs([]);
    api
      .get<{ rows: RecRow[] }>("/api/v1/recommendations")
      .then((r) => setRecs(r.rows))
      .catch(() => setRecs([])); // the rest of Home still works
  }, []);
  const [watchlist, setWatchlist] = useState<WatchlistEntry[]>([]);
  const load = useCallback(() => {
    loadWatchlist()
      .then(setWatchlist)
      .catch(() => setWatchlist([])); // the rest of Home still works
    api
      .get<{ continueWatching: Card[]; recentlyAdded: Card[] }>("/api/v1/home")
      .then(setRows)
      .catch((e) => setError(String(e.message ?? e)));
    loadRecs();
  }, [loadRecs]);
  useEffect(load, [load]);
  useLiveEvent("library.updated", load);
  useLiveEvent("resync", load);

  if (libraries.length === 0) {
    return (
      <section className="empty-hero">
        <h1>{t("Nothing to munch on yet")}</h1>
        {isAdmin ? (
          <>
            <p className="muted">{t("Add a library: point Muncher at a folder of movies or TV shows.")}</p>
            <p>
              <Link to="/admin/libraries" className="button primary">
                {t("Add a library")}
              </Link>
            </p>
          </>
        ) : (
          <p className="muted">{t("The server has no libraries yet. Ask its owner to add some.")}</p>
        )}
      </section>
    );
  }

  return (
    <>
      <Alert>{error}</Alert>
      {rows && (
        <>
          <ContinueRow cards={rows.continueWatching} onChanged={load} />
          <WatchlistRow entries={watchlist} />
          <RecommendationRows rows={recs.slice(0, 1)} onChanged={loadRecs} />
          <Row title={t("Recently added")} cards={rows.recentlyAdded} />
          <RecommendationRows rows={recs.slice(1)} onChanged={loadRecs} />
          {rows.continueWatching.length === 0 && rows.recentlyAdded.length === 0 && (
            <p className="muted">{t("Your libraries are being scanned. New titles appear here as they are found.")}</p>
          )}
        </>
      )}
    </>
  );
}
