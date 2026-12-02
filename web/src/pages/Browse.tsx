import { useEffect, useState, type FormEvent } from "react";
import { api, imageUrl, type Card, type PersonHit } from "../api";
import { Alert } from "../components";
import { count } from "../format";
import { t } from "../i18n";
import { Grid, Portrait, Poster } from "../media";
import { Link, navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Person = {
  id: string;
  name: string;
  birthday?: string;
  biography?: string;
  imageId?: string;
  externalIds?: Record<string, string>;
  items: Card[];
};

export function PersonPage({ id }: { id: string }) {
  const [p, setP] = useState<Person | null>(null);
  const [error, setError] = useState("");
  const [more, setMore] = useState(false);
  useEffect(() => {
    api
      .get<Person>(`/api/v1/people/${id}`)
      .then(setP)
      .catch((e) => setError(message(e)));
  }, [id]);
  if (error) return <Alert>{error}</Alert>;
  if (!p) return <p className="muted">{t("Loading…")}</p>;
  const bio = p.biography ?? "";
  const long = bio.length > 600;
  return (
    <>
      <div className="detail person">
        <Portrait name={p.name} imageId={p.imageId} />
        <div className="detail-body">
          <h1>{p.name}</h1>
          {p.birthday && <div className="facts muted">{t("Born {date}", { date: p.birthday })}</div>}
          {bio && <p className="bio">{long && !more ? bio.slice(0, 600).replace(/\s+\S*$/, "") + "…" : bio}</p>}
          {long && (
            <button className="link" onClick={() => setMore(!more)}>
              {more ? t("Show less") : t("Read more")}
            </button>
          )}
        </div>
      </div>
      <section className="row">
        <h2>{t("In your libraries")}</h2>
        {p.items.length === 0 ? <p className="muted">{t("Nothing available right now.")}</p> : <Grid cards={p.items} />}
      </section>
    </>
  );
}

type Collection = {
  id: string;
  title: string;
  overview?: string;
  posterId?: string;
  backdropId?: string;
  items: Card[];
};

export function CollectionPage({ id }: { id: string }) {
  const [c, setC] = useState<Collection | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api
      .get<Collection>(`/api/v1/collections/${id}`)
      .then(setC)
      .catch((e) => setError(message(e)));
  }, [id]);
  if (error) return <Alert>{error}</Alert>;
  if (!c) return <p className="muted">{t("Loading…")}</p>;
  return (
    <>
      {c.backdropId && (
        <div className="backdrop" aria-hidden>
          <img src={imageUrl(c.backdropId)} alt="" />
        </div>
      )}
      <div className="detail">
        <Poster title={c.title} imageId={c.posterId} />
        <div className="detail-body">
          <div className="muted">{t("Collection")}</div>
          <h1>{c.title}</h1>
          <div className="facts muted">
            {t("{movies} in your library", { movies: count(c.items.length, "movie") })}
          </div>
          {c.overview && <p>{c.overview}</p>}
        </div>
      </div>
      <Grid cards={c.items} />
    </>
  );
}

/** The search box in the top bar. */
export function SearchBox({ initial = "" }: { initial?: string }) {
  const [q, setQ] = useState(initial);
  useEffect(() => setQ(initial), [initial]);
  function submit(e: FormEvent) {
    e.preventDefault();
    const term = q.trim();
    if (term) navigate(`/search?q=${encodeURIComponent(term)}`);
  }
  return (
    <form className="searchbox" role="search" onSubmit={submit}>
      <input
        type="search"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        placeholder={t("Search")}
        aria-label={t("Search titles and people")}
        maxLength={200}
      />
    </form>
  );
}

export function SearchPage({ query }: { query: string }) {
  const [res, setRes] = useState<{ items: Card[]; people: PersonHit[] } | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    setRes(null);
    setError("");
    if (!query.trim()) return setRes({ items: [], people: [] });
    const ctl = new AbortController();
    api
      .get<{ items: Card[]; people: PersonHit[] }>(`/api/v1/search?q=${encodeURIComponent(query)}&limit=60`)
      .then((r) => !ctl.signal.aborted && setRes(r))
      .catch((e) => !ctl.signal.aborted && setError(message(e)));
    return () => ctl.abort();
  }, [query]);

  const titles = res?.items.filter((c) => c.kind !== "episode") ?? [];
  const episodes = res?.items.filter((c) => c.kind === "episode") ?? [];
  return (
    <>
      <div className="page-head">
        <h1>{query ? t("Results for “{query}”", { query }) : t("Search")}</h1>
      </div>
      <Alert>{error}</Alert>
      {res === null && !error && <p className="muted">{t("Searching…")}</p>}
      {res && res.items.length === 0 && res.people.length === 0 && (
        <p className="muted">{t("Nothing matches. Search looks at the start of words: “bla run” finds Blade Runner.")}</p>
      )}
      {titles.length > 0 && (
        <section className="row">
          <h2>{t("Movies and shows")}</h2>
          <Grid cards={titles} />
        </section>
      )}
      {res && res.people.length > 0 && (
        <section className="row">
          <h2>{t("Cast and crew")}</h2>
          <div className="row-scroll people">
            {res.people.map((p) => (
              <Link key={p.id} to={`/person/${p.id}`} className="person-link">
                <Portrait name={p.name} imageId={p.imageId} />
                <div className="card-title">{p.name}</div>
                <div className="card-sub muted">
                  {count(p.credits, "title")}
                </div>
              </Link>
            ))}
          </div>
        </section>
      )}
      {episodes.length > 0 && (
        <section className="row">
          <h2>{t("Episodes")}</h2>
          <Grid cards={episodes} wide />
        </section>
      )}
    </>
  );
}
