import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type DiscoverCard, type DiscoverPage, type DiscoverTitle, type RequestLimits } from "../api";
import { Alert, Backdrop, Field } from "../components";
import { useLiveEvent } from "../events";
import { Portrait, Poster } from "../media";
import { count } from "../format";
import { Link, navigate } from "../router";
import { RequestRow, StatusBadge } from "./Requests";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const LISTS: [string, string][] = [
  ["trending", "Trending"],
  ["movies", "Popular movies"],
  ["shows", "Popular shows"],
  ["upcoming", "Upcoming"],
  ["top-movies", "Top movies"],
  ["top-shows", "Top shows"],
];

export function useRequestLimits() {
  const [limits, setLimits] = useState<RequestLimits | null>(null);
  const load = useCallback(() => {
    api
      .get<RequestLimits>("/api/v1/me/request-limits")
      .then(setLimits)
      .catch(() => undefined);
  }, []);
  useEffect(load, [load]);
  useLiveEvent("request", load);
  return limits;
}

/** What the server knows about a title: a label on its card, or a badge inline. */
function markLabel(c: { library?: string; requestStatus?: string }, inline = false) {
  const cls = inline ? "badge ok-badge" : "mark mark-ok";
  if (c.library === "available") return <span className={cls}>In library</span>;
  if (c.library === "partial") return <span className={cls}>Partly here</span>;
  if (c.requestStatus) return <StatusBadge status={c.requestStatus} className={inline ? "" : "mark"} />;
  return null;
}

function DiscoverCardLink({ c }: { c: DiscoverCard }) {
  const kind = c.mediaType === "show" ? "Show" : "Movie";
  return (
    <Link to={`/discover/${c.mediaType}/${c.tmdbId}`} className="card-link" title={c.title}>
      <div className="card-art">
        <Poster title={c.title} src={c.posterUrl} />
        {markLabel(c)}
      </div>
      <div className="card-title">{c.title}</div>
      <div className="card-sub muted">{[c.year, kind, c.rating ? `★ ${c.rating.toFixed(1)}` : ""].filter(Boolean).join(" · ")}</div>
    </Link>
  );
}

export function quotaLine(l: RequestLimits) {
  const parts: string[] = [];
  if (l.movieQuota > 0) parts.push(`${Math.max(0, l.movieQuota - l.moviesUsed)} of ${l.movieQuota} movies left (every ${l.movieDays} days)`);
  if (l.showQuota > 0) parts.push(`${Math.max(0, l.showQuota - l.seasonsUsed)} of ${l.showQuota} seasons left (every ${l.showDays} days)`);
  return parts.join(" · ");
}

export function DiscoverHome({ list, query }: { list: string; query: string }) {
  const [pages, setPages] = useState<DiscoverPage[]>([]);
  const [error, setError] = useState("");
  const [q, setQ] = useState(query);
  const [busy, setBusy] = useState(false);
  const limits = useRequestLimits();

  const load = useCallback(
    async (page: number) => {
      setBusy(true);
      setError("");
      try {
        const path = query
          ? `/api/v1/discover/search?q=${encodeURIComponent(query)}&page=${page}`
          : `/api/v1/discover/${encodeURIComponent(list)}?page=${page}`;
        const p = await api.get<DiscoverPage>(path);
        setPages((prev) => (page === 1 ? [p] : [...prev, p]));
      } catch (e) {
        setError(message(e));
      } finally {
        setBusy(false);
      }
    },
    [list, query],
  );
  useEffect(() => {
    setPages([]);
    void load(1);
  }, [load]);
  useEffect(() => setQ(query), [query]);

  function search(e: FormEvent) {
    e.preventDefault();
    navigate(q.trim() ? `/discover?q=${encodeURIComponent(q.trim())}` : "/discover");
  }

  const results = pages.flatMap((p) => p.results);
  const last = pages[pages.length - 1];
  return (
    <>
      <div className="page-head">
        <h1>Discover</h1>
        <form className="inline-form" onSubmit={search} role="search">
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Find a movie or show" aria-label="Find a movie or show" />
          <button>Search</button>
        </form>
      </div>
      <nav className="tabs" aria-label="Lists">
        {LISTS.map(([key, label]) => (
          <Link key={key} to={`/discover?list=${key}`} className={!query && list === key ? "tab active" : "tab"}>
            {label}
          </Link>
        ))}
        {query && <span className="tab active">Results for “{query}”</span>}
      </nav>
      {limits && quotaLine(limits) && <p className="muted small">{quotaLine(limits)}</p>}
      <Alert>{error}</Alert>
      {!busy && results.length === 0 && !error && <p className="muted">Nothing found.</p>}
      <div className="grid">
        {results.map((c) => (
          <DiscoverCardLink key={`${c.mediaType}-${c.tmdbId}`} c={c} />
        ))}
      </div>
      {last && last.page < last.totalPages && (
        <div className="actions center">
          <button disabled={busy} onClick={() => void load(last.page + 1)}>
            {busy ? "Loading…" : "More"}
          </button>
        </div>
      )}
    </>
  );
}

function seasonLabel(s: { here: number; episodeCount: number; status?: string }) {
  if (s.status === "available") return <span className="badge ok-badge">In library</span>;
  if (s.status === "partial") return <span className="badge ok-badge">{`${s.here} of ${s.episodeCount} here`}</span>;
  if (s.status) return <StatusBadge status={s.status} />;
  return null;
}

export function DiscoverTitlePage({ mediaType, tmdbId, isAdmin }: { mediaType: string; tmdbId: string; isAdmin: boolean }) {
  const [t, setT] = useState<DiscoverTitle | null>(null);
  const [error, setError] = useState("");
  const [asking, setAsking] = useState<"normal" | "4k" | null>(null);
  const limits = useRequestLimits();

  const load = useCallback(() => {
    api
      .get<DiscoverTitle>(`/api/v1/discover/${mediaType}/${tmdbId}`)
      .then(setT)
      .catch((e) => setError(message(e)));
  }, [mediaType, tmdbId]);
  useEffect(load, [load]);
  useLiveEvent("request", load);

  if (error) return <Alert>{error}</Alert>;
  if (!t) return <p className="muted">Loading…</p>;

  const show = t.mediaType === "show";
  const open = ["pending", "approved", "processing", "partial", "failed"];
  const canAskSeasons = show && (t.seasons ?? []).some((s) => s.number > 0 && !s.status);
  const movieOpen = !show && t.requests.some((r) => !r.is4k && open.includes(r.status));
  const canAsk =
    !!limits?.enabled && !!limits.canRequest && (show ? canAskSeasons : t.library !== "available" && !movieOpen && t.requestStatus !== "pending");
  const facts = [
    t.year,
    t.runtimeMin ? `${Math.floor(t.runtimeMin / 60) ? `${Math.floor(t.runtimeMin / 60)} h ` : ""}${t.runtimeMin % 60} min` : "",
    t.contentRating,
    t.rating ? `★ ${t.rating.toFixed(1)}` : "",
    show ? t.status : t.releaseDate,
  ].filter(Boolean);
  return (
    <>
      {t.backdropUrl && (
        <div className="backdrop" aria-hidden>
          <img src={t.backdropUrl} alt="" />
        </div>
      )}
      <div className="detail">
        <Poster title={t.title} src={t.posterUrl} />
        <div className="detail-body">
          <div className="muted">
            <Link to="/discover" className="crumb">
              Discover
            </Link>{" "}
            · {show ? "Show" : "Movie"}
          </div>
          <h1>{t.title}</h1>
          {t.originalTitle && <div className="muted original">{t.originalTitle}</div>}
          {t.tagline && <p className="tagline">{t.tagline}</p>}
          <div className="facts muted">
            {facts.join(" · ")} {markLabel({ library: t.library, requestStatus: t.requestStatus }, true)}
          </div>
          {t.genres.length > 0 && (
            <div className="chips">
              {t.genres.map((g) => (
                <span key={g} className="chip">
                  {g}
                </span>
              ))}
            </div>
          )}
          {t.overview && <p>{t.overview}</p>}
          <div className="actions">
            {t.itemId && (
              <button className="primary" onClick={() => navigate(`/item/${t.itemId}`)}>
                Open in library
              </button>
            )}
            {canAsk && (
              <button className={t.itemId ? "" : "primary"} onClick={() => setAsking("normal")}>
                {show ? (t.library ? "Request more seasons" : "Request") : "Request"}
              </button>
            )}
            {!show && limits?.can4k && limits.movie4k && !t.requests.some((r) => r.is4k && open.includes(r.status)) && (
              <button onClick={() => setAsking("4k")}>Request in 4K</button>
            )}
            <a
              className="button"
              href={`https://www.themoviedb.org/${show ? "tv" : "movie"}/${t.tmdbId}`}
              target="_blank"
              rel="noopener noreferrer"
            >
              TMDb
            </a>
          </div>
          {limits && !limits.canRequest && <p className="muted small">Your account cannot request titles.</p>}

          {show && (t.seasons?.length ?? 0) > 0 && (
            <ul className="list seasons-list">
              {t.seasons!.map((s) => (
                <li key={s.number}>
                  <div className="grow">
                    <strong>{s.name || `Season ${s.number}`}</strong>{" "}
                    <span className="muted small">
                      {[s.airDate?.slice(0, 4), `${s.episodeCount} episode${s.episodeCount === 1 ? "" : "s"}`].filter(Boolean).join(" · ")}
                    </span>
                  </div>
                  {seasonLabel(s)}
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>

      {t.requests.length > 0 && (
        <section className="row">
          <h2>{isAdmin ? "Requests" : "Your requests"}</h2>
          <ul className="list requests">
            {t.requests.map((r) => (
              <RequestRow key={r.id} r={r} isAdmin={isAdmin} onChanged={load} compact />
            ))}
          </ul>
        </section>
      )}

      {t.cast.length > 0 && (
        <section className="row">
          <h2>Cast</h2>
          <div className="row-scroll people">
            {t.cast.map((c) => (
              <div key={c.name + (c.character ?? "")} className="person-link">
                <Portrait name={c.name} src={c.profileUrl} />
                <div className="card-title">{c.name}</div>
                {c.character && <div className="card-sub muted">{c.character}</div>}
              </div>
            ))}
          </div>
        </section>
      )}

      {t.recommended.length > 0 && (
        <section className="row">
          <h2>More like this</h2>
          <div className="row-scroll">
            {t.recommended.map((c) => (
              <DiscoverCardLink key={`${c.mediaType}-${c.tmdbId}`} c={c} />
            ))}
          </div>
        </section>
      )}

      {asking && limits && (
        <RequestDialog
          title={t}
          limits={limits}
          only4k={asking === "4k"}
          onClose={() => setAsking(null)}
          onDone={() => {
            setAsking(null);
            load();
          }}
        />
      )}
    </>
  );
}

function RequestDialog(props: { title: DiscoverTitle; limits: RequestLimits; only4k: boolean; onClose: () => void; onDone: () => void }) {
  const { title: t, limits } = props;
  const show = t.mediaType === "show";
  const askable = (t.seasons ?? []).filter((s) => !s.status);
  const [seasons, setSeasons] = useState<number[]>(askable.filter((s) => s.number > 0).map((s) => s.number));
  const [is4k, setIs4k] = useState(props.only4k);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const fourK = limits.can4k && (show ? limits.show4k : limits.movie4k);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/api/v1/requests", { mediaType: t.mediaType, tmdbId: t.tmdbId, seasons: show ? seasons : [], is4k, note: note.trim() });
      props.onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Backdrop onClose={props.onClose}>
      <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={`Request ${t.title}`}>
        <h2>
          Request {t.title}
          {is4k ? " in 4K" : ""}
        </h2>
        {show && (
          <div className="field">
            <span className="field-label">Seasons</span>
            {askable.map((s) => (
              <label key={s.number} className="check">
                <input
                  type="checkbox"
                  checked={seasons.includes(s.number)}
                  onChange={(e) => setSeasons(e.target.checked ? [...seasons, s.number].sort((a, b) => a - b) : seasons.filter((n) => n !== s.number))}
                />{" "}
                {s.name || `Season ${s.number}`} <span className="muted small">({count(s.episodeCount, "episode")})</span>
              </label>
            ))}
          </div>
        )}
        {fourK && !props.only4k && (
          <label className="check">
            <input type="checkbox" checked={is4k} onChange={(e) => setIs4k(e.target.checked)} /> In 4K
          </label>
        )}
        <Field label="Note for the admins (optional)">
          <input value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
        </Field>
        <p className="muted small">
          {limits.autoApprove ? "Your requests are approved at once." : "An admin looks at your request first."}{" "}
          {quotaLine(limits)}
        </p>
        <Alert>{error}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy || (show && seasons.length === 0)}>
            {busy ? "Sending…" : show ? `Request ${seasons.length} season${seasons.length === 1 ? "" : "s"}` : "Request"}
          </button>
          <button type="button" onClick={props.onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Backdrop>
  );
}
