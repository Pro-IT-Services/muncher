import { useCallback, useEffect, useState } from "react";
import { api, type Card, type Library } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { Row } from "../media";
import { Link } from "../router";

export function Home({ libraries, isAdmin }: { libraries: Library[]; isAdmin: boolean }) {
  const [rows, setRows] = useState<{ continueWatching: Card[]; recentlyAdded: Card[] } | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<{ continueWatching: Card[]; recentlyAdded: Card[] }>("/api/v1/home")
      .then(setRows)
      .catch((e) => setError(String(e.message ?? e)));
  }, []);
  useEffect(load, [load]);
  useLiveEvent("library.updated", load);
  useLiveEvent("resync", load);

  if (libraries.length === 0) {
    return (
      <section className="empty-hero">
        <h1>Nothing to munch on yet</h1>
        {isAdmin ? (
          <>
            <p className="muted">Add a library: point Muncher at a folder of movies or TV shows.</p>
            <p>
              <Link to="/admin/libraries" className="button primary">
                Add a library
              </Link>
            </p>
          </>
        ) : (
          <p className="muted">The server has no libraries yet. Ask its owner to add some.</p>
        )}
      </section>
    );
  }

  return (
    <>
      <Alert>{error}</Alert>
      {rows && (
        <>
          <Row title="Continue watching" cards={rows.continueWatching} wide />
          <Row title="Recently added" cards={rows.recentlyAdded} />
          {rows.continueWatching.length === 0 && rows.recentlyAdded.length === 0 && (
            <p className="muted">Your libraries are being scanned. New titles appear here as they are found.</p>
          )}
        </>
      )}
    </>
  );
}
