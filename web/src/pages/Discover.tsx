import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type DiscoverCard, type DiscoverPage, type DiscoverTitle, type RequestLimits } from "../api";
import { Alert, Backdrop, Field, Needs, needs } from "../components";
import { useLiveEvent } from "../events";
import { Portrait, Poster } from "../media";
import { count } from "../format";
import { N_, t } from "../i18n";
import { Link, navigate } from "../router";
import { RequestRow, StatusBadge } from "./Requests";
import { loadWatchlist, watchlistTmdb } from "../watching";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const LISTS: [string, string][] = [
  ["trending", N_("Trending")],
  ["movies", N_("Popular movies")],
  ["shows", N_("Popular shows")],
  ["upcoming", N_("Upcoming")],
  ["top-movies", N_("Top movies")],
  ["top-shows", N_("Top shows")],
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
  if (c.library === "available") return <span className={cls}>{t("In library")}</span>;
  if (c.library === "partial") return <span className={cls}>{t("Partly here")}</span>;
  if (c.requestStatus) return <StatusBadge status={c.requestStatus} className={inline ? "" : "mark"} />;
  return null;
}

function DiscoverCardLink({ c }: { c: DiscoverCard }) {
  const kind = c.mediaType === "show" ? t("Show") : t("Movie");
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
  if (l.movieQuota > 0) parts.push(t("{n} of {total} movies left (every {days} days)", { n: Math.max(0, l.movieQuota - l.moviesUsed), total: l.movieQuota, days: l.movieDays }));
  if (l.showQuota > 0) parts.push(t("{n} of {total} seasons left (every {days} days)", { n: Math.max(0, l.showQuota - l.seasonsUsed), total: l.showQuota, days: l.showDays }));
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
        <h1>{t("Discover")}</h1>
        <form className="inline-form" onSubmit={search} role="search">
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("Find a movie or show")} aria-label={t("Find a movie or show")} />
          <button>{t("Search")}</button>
        </form>
      </div>
      <nav className="tabs" aria-label={t("Lists")}>
        {LISTS.map(([key, label]) => (
          <Link key={key} to={`/discover?list=${key}`} className={!query && list === key ? "tab active" : "tab"}>
            {t(label)}
          </Link>
        ))}
        {query && <span className="tab active">{t("Results for “{query}”", { query })}</span>}
      </nav>
      {limits && quotaLine(limits) && <p className="muted small">{quotaLine(limits)}</p>}
      <Alert>{error}</Alert>
      {!busy && results.length === 0 && !error && <p className="muted">{t("Nothing found.")}</p>}
      <div className="grid">
        {results.map((c) => (
          <DiscoverCardLink key={`${c.mediaType}-${c.tmdbId}`} c={c} />
        ))}
      </div>
      {last && last.page < last.totalPages && (
        <div className="actions center">
          <button disabled={busy} onClick={() => void load(last.page + 1)}>
            {busy ? t("Loading…") : t("Show more")}
          </button>
        </div>
      )}
    </>
  );
}

function seasonLabel(s: { here: number; episodeCount: number; status?: string }) {
  if (s.status === "available") return <span className="badge ok-badge">{t("In library")}</span>;
  if (s.status === "partial") return <span className="badge ok-badge">{t("{n} of {total} here", { n: s.here, total: s.episodeCount })}</span>;
  if (s.status) return <StatusBadge status={s.status} />;
  return null;
}

export function DiscoverTitlePage({ mediaType, tmdbId, isAdmin }: { mediaType: string; tmdbId: string; isAdmin: boolean }) {
  const [d, setT] = useState<DiscoverTitle | null>(null);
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
  // Whether this title is on the person's watchlist (a library title or one waiting for it).
  const [onList, setOnList] = useState(false);
  useEffect(() => {
    loadWatchlist()
      .then((l) => setOnList(l.some((e) => e.tmdbId === Number(tmdbId) && e.kind === mediaType)))
      .catch(() => setOnList(false));
  }, [mediaType, tmdbId]);
  async function toggleList() {
    try {
      await watchlistTmdb(mediaType === "show" ? "show" : "movie", Number(tmdbId), !onList);
      setOnList(!onList);
    } catch (e) {
      setError(message(e));
    }
  }

  if (error) return <Alert>{error}</Alert>;
  if (!d) return <p className="muted">{t("Loading…")}</p>;

  const show = d.mediaType === "show";
  const open = ["pending", "approved", "processing", "partial", "failed"];
  const canAskSeasons = show && (d.seasons ?? []).some((s) => s.number > 0 && !s.status);
  const movieOpen = !show && d.requests.some((r) => !r.is4k && open.includes(r.status));
  const canAsk =
    !!limits?.enabled && !!limits.canRequest && (show ? canAskSeasons : d.library !== "available" && !movieOpen && d.requestStatus !== "pending");
  const facts = [
    d.year,
    d.runtimeMin
      ? Math.floor(d.runtimeMin / 60)
        ? t("{h} h {m} min", { h: Math.floor(d.runtimeMin / 60), m: d.runtimeMin % 60 })
        : t("{m} min", { m: d.runtimeMin % 60 })
      : "",
    d.contentRating,
    d.rating ? `★ ${d.rating.toFixed(1)}` : "",
    show ? d.status : d.releaseDate,
  ].filter(Boolean);
  return (
    <>
      {d.backdropUrl && (
        <div className="backdrop" aria-hidden>
          <img src={d.backdropUrl} alt="" />
        </div>
      )}
      <div className="detail">
        <Poster title={d.title} src={d.posterUrl} />
        <div className="detail-body">
          <div className="muted">
            <Link to="/discover" className="crumb">
              {t("Discover")}
            </Link>{" "}
            · {show ? t("Show") : t("Movie")}
          </div>
          <h1>{d.title}</h1>
          {d.originalTitle && <div className="muted original">{d.originalTitle}</div>}
          {d.tagline && <p className="tagline">{d.tagline}</p>}
          <div className="facts muted">
            {facts.join(" · ")} {markLabel({ library: d.library, requestStatus: d.requestStatus }, true)}
          </div>
          {d.genres.length > 0 && (
            <div className="chips">
              {d.genres.map((g) => (
                <span key={g} className="chip">
                  {g}
                </span>
              ))}
            </div>
          )}
          {d.overview && <p>{d.overview}</p>}
          <div className="actions">
            {d.itemId && (
              <button className="primary" onClick={() => navigate(`/item/${d.itemId}`)}>
                {t("Open in library")}
              </button>
            )}
            {canAsk && (
              <button className={d.itemId ? "" : "primary"} onClick={() => setAsking("normal")}>
                {show ? (d.library ? t("Request more seasons") : t("Request")) : t("Request")}
              </button>
            )}
            {!show && limits?.can4k && limits.movie4k && !d.requests.some((r) => r.is4k && open.includes(r.status)) && (
              <button onClick={() => setAsking("4k")}>{t("Request in 4K")}</button>
            )}
            <button onClick={() => void toggleList()}>{onList ? t("On your watchlist") : t("Add to watchlist")}</button>
            <a
              className="button"
              href={`https://www.themoviedb.org/${show ? "tv" : "movie"}/${d.tmdbId}`}
              target="_blank"
              rel="noopener noreferrer"
            >
              TMDb
            </a>
          </div>
          {limits && !limits.canRequest && <p className="muted small">{t("Your account cannot request titles.")}</p>}

          {show && (d.seasons?.length ?? 0) > 0 && (
            <ul className="list seasons-list">
              {d.seasons!.map((s) => (
                <li key={s.number}>
                  <div className="grow">
                    <strong>{s.name || t("Season {n}", { n: s.number })}</strong>{" "}
                    <span className="muted small">
                      {[s.airDate?.slice(0, 4), count(s.episodeCount, "episode")].filter(Boolean).join(" · ")}
                    </span>
                  </div>
                  {seasonLabel(s)}
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>

      {d.requests.length > 0 && (
        <section className="row">
          <h2>{isAdmin ? t("Requests") : t("Your requests")}</h2>
          <ul className="list requests">
            {d.requests.map((r) => (
              <RequestRow key={r.id} r={r} isAdmin={isAdmin} onChanged={load} compact />
            ))}
          </ul>
        </section>
      )}

      {d.cast.length > 0 && (
        <section className="row">
          <h2>{t("Cast")}</h2>
          <div className="row-scroll people">
            {d.cast.map((c) => (
              <div key={c.name + (c.character ?? "")} className="person-link">
                <Portrait name={c.name} src={c.profileUrl} />
                <div className="card-title">{c.name}</div>
                {c.character && <div className="card-sub muted">{c.character}</div>}
              </div>
            ))}
          </div>
        </section>
      )}

      {d.recommended.length > 0 && (
        <section className="row">
          <h2>{t("More like this")}</h2>
          <div className="row-scroll">
            {d.recommended.map((c) => (
              <DiscoverCardLink key={`${c.mediaType}-${c.tmdbId}`} c={c} />
            ))}
          </div>
        </section>
      )}

      {asking && limits && (
        <RequestDialog
          title={d}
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
  const { title: d, limits } = props;
  const show = d.mediaType === "show";
  const askable = (d.seasons ?? []).filter((s) => !s.status);
  const [seasons, setSeasons] = useState<number[]>(askable.filter((s) => s.number > 0).map((s) => s.number));
  const missing = needs(show && seasons.length === 0 && t("Pick at least one season."));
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
      await api.post("/api/v1/requests", { mediaType: d.mediaType, tmdbId: d.tmdbId, seasons: show ? seasons : [], is4k, note: note.trim() });
      props.onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Backdrop onClose={props.onClose}>
      <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={t("Request {title}", { title: d.title })}>
        <h2>{is4k ? t("Request {title} in 4K", { title: d.title }) : t("Request {title}", { title: d.title })}</h2>
        {show && (
          <div className="field">
            <span className="field-label">{t("Seasons")}</span>
            {askable.map((s) => (
              <label key={s.number} className="check">
                <input
                  type="checkbox"
                  checked={seasons.includes(s.number)}
                  onChange={(e) => setSeasons(e.target.checked ? [...seasons, s.number].sort((a, b) => a - b) : seasons.filter((n) => n !== s.number))}
                />{" "}
                {s.name || t("Season {n}", { n: s.number })} <span className="muted small">({count(s.episodeCount, "episode")})</span>
              </label>
            ))}
          </div>
        )}
        {fourK && !props.only4k && (
          <label className="check">
            <input type="checkbox" checked={is4k} onChange={(e) => setIs4k(e.target.checked)} /> {t("In 4K")}
          </label>
        )}
        <Field label={t("Note for the admins (optional)")}>
          <input value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
        </Field>
        <p className="muted small">
          {limits.autoApprove ? t("Your requests are approved at once.") : t("An admin looks at your request first.")}{" "}
          {quotaLine(limits)}
        </p>
        <Alert>{error}</Alert>
        <Needs list={missing} />
        <div className="actions">
          <button className="primary" disabled={busy || missing.length > 0}>
            {busy ? t("Sending…") : show ? t("Request {seasons}", { seasons: count(seasons.length, "season") }) : t("Request")}
          </button>
          <button type="button" onClick={props.onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Backdrop>
  );
}
