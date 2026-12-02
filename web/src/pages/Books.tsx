import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowClockwiseIcon, ArrowCounterClockwiseIcon, ArrowLeftIcon, CaretLeftIcon, CaretRightIcon, CheckIcon, CircleNotchIcon, HeadphonesIcon, PauseIcon, PlayIcon, SkipBackIcon, SkipForwardIcon, XIcon } from "@phosphor-icons/react";
import { api, type Audiobook, type Card, type ItemDetail, type Library, type ReadInfo } from "../api";
import { chapterAt, chapterStep, closeBook, playBook, seekBook, setRate, setSleep, skipBook, toggleBook, useBook } from "../audiobook";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { count } from "../format";
import { t } from "../i18n";
import { clock, duration, Portrait, Poster } from "../media";
import { Link, navigate } from "../router";
import { AdminTools } from "./Music";

// Books: a book library's books, audiobooks, authors and series; a book's
// page; the reader (EPUB, comics, PDF); and the audiobook player bar.

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));
const PAGE = 120;

function BookCard({ card }: { card: Card }) {
  const audio = card.kind === "audiobook";
  const progress = audio && card.positionMs > 0 && card.runtimeMs ? Math.min(1, card.positionMs / card.runtimeMs) : 0;
  return (
    <Link to={`/item/${card.id}`} className="card-link" title={card.title}>
      <div className="card-art">
        <Poster title={card.title} imageId={card.posterId} square={audio} />
        {audio && (
          <span className="badge-kind" title={t("Audiobook")}>
            <HeadphonesIcon aria-hidden />
          </span>
        )}
        {card.played && (
          <span className="watched" title={t("Finished")}>
            <CheckIcon aria-hidden />
          </span>
        )}
        {progress > 0 && (
          <div className="card-progress">
            <div style={{ width: `${progress * 100}%` }} />
          </div>
        )}
      </div>
      <div className="card-title">{card.title}</div>
      <div className="card-sub muted">{[card.year, audio ? duration(card.runtimeMs) : ""].filter(Boolean).join(" · ")}</div>
    </Link>
  );
}

type View = "all" | "books" | "audiobooks" | "authors" | "series";
type Named = { id: string; name?: string; title?: string; count: number; imageId?: string; posterId?: string };

export function BooksLibrary({ lib, view, genre }: { lib: Library; view: View; genre: string }) {
  const [sort, setSort] = useState(() => localStorage.getItem(`muncher.sort.${lib.id}`) ?? "added");
  const [cards, setCards] = useState<Card[] | null>(null);
  const [named, setNamed] = useState<Named[] | null>(null);
  const [total, setTotal] = useState(0);
  const [genres, setGenres] = useState<{ name: string; label?: string; items: number }[]>([]);
  const [error, setError] = useState("");
  const people = view === "authors" || view === "series";

  const load = useCallback(
    (offset = 0) => {
      const q = `/api/v1/libraries/${lib.id}/books/${view}?sort=${sort}&limit=${PAGE}&offset=${offset}` + (genre ? `&genre=${encodeURIComponent(genre)}` : "");
      if (people) {
        api
          .get<{ total: number; items: Named[] }>(q)
          .then((r) => setNamed(r.items))
          .catch((e) => setError(errText(e)));
        return;
      }
      api
        .get<{ total: number; items: Card[] }>(q)
        .then((r) => {
          setTotal(r.total);
          setCards((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
        })
        .catch((e) => setError(errText(e)));
    },
    [lib.id, view, sort, genre, people],
  );
  useEffect(() => {
    setCards(null);
    setNamed(null);
    load(0);
  }, [load]);
  useEffect(() => {
    api
      .get<{ name: string; label?: string; items: number }[]>(`/api/v1/libraries/${lib.id}/genres`)
      .then(setGenres)
      .catch(() => undefined);
  }, [lib.id]);
  useLiveEvent<{ libraryId: string }>("library.updated", (e) => e.libraryId === lib.id && load(0));

  const base = `/library/${lib.id}`;
  const go = (v: View, g = genre) => navigate(`${base}?view=${v}${g ? `&genre=${encodeURIComponent(g)}` : ""}`, true);
  const labels: Record<View, string> = { all: t("All"), books: t("Books"), audiobooks: t("Audiobooks"), authors: t("Authors"), series: t("Series") };

  return (
    <>
      <div className="page-head">
        <h1>{lib.name}</h1>
      </div>
      <nav className="tabs" aria-label={t("Books")}>
        {(Object.keys(labels) as View[]).map((v) => (
          <a
            key={v}
            href={`${base}?view=${v}`}
            className={view === v ? "tab active" : "tab"}
            aria-current={view === v ? "page" : undefined}
            onClick={(e) => {
              e.preventDefault();
              go(v);
            }}
          >
            {labels[v]}
          </a>
        ))}
        <span className="spacer" />
        {!people && genres.length > 0 && (
          <label className="sort">
            <span className="muted small">{t("Genre")}</span>
            <select value={genre} onChange={(e) => go(view, e.target.value)}>
              <option value="">{t("All")}</option>
              {genres.map((g) => (
                <option key={g.name} value={g.name}>
                  {g.label || g.name} ({g.items})
                </option>
              ))}
            </select>
          </label>
        )}
        {!people && (
          <label className="sort">
            <span className="muted small">{t("Sort")}</span>
            <select
              value={sort}
              onChange={(e) => {
                localStorage.setItem(`muncher.sort.${lib.id}`, e.target.value);
                setSort(e.target.value);
              }}
            >
              <option value="added">{t("Recently added")}</option>
              <option value="title">{t("Title")}</option>
              <option value="year">{t("Year")}</option>
              <option value="played">{t("Recently read")}</option>
            </select>
          </label>
        )}
      </nav>
      <Alert>{error}</Alert>
      {people ? (
        named === null ? (
          <p className="muted">{t("Loading…")}</p>
        ) : named.length === 0 ? (
          <p className="muted">{t("None yet.")}</p>
        ) : (
          <div className={view === "authors" ? "grid people-grid" : "grid"}>
            {named.map((n) =>
              view === "authors" ? (
                <Link key={n.id} to={`/person/${n.id}`} className="card-link" title={n.name}>
                  <Portrait name={n.name ?? ""} imageId={n.imageId || undefined} />
                  <div className="card-title center-text">{n.name}</div>
                  <div className="card-sub muted center-text">
                    {count(n.count, "title")}
                  </div>
                </Link>
              ) : (
                <Link key={n.id} to={`/collection/${n.id}`} className="card-link" title={n.title}>
                  <div className="card-art">
                    <Poster title={n.title ?? ""} imageId={n.posterId || undefined} />
                  </div>
                  <div className="card-title">{n.title}</div>
                  <div className="card-sub muted">
                    {count(n.count, "book")}
                  </div>
                </Link>
              ),
            )}
          </div>
        )
      ) : cards === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : cards.length === 0 ? (
        <p className="muted">{t("Nothing here yet. If the library was just added, its first scan is still running.")}</p>
      ) : (
        <div className="grid">
          {cards.map((c) => (
            <BookCard key={c.id} card={c} />
          ))}
        </div>
      )}
      {cards && cards.length < total && (
        <div className="actions center-row">
          <button onClick={() => load(cards.length)}>{t("Show more")}</button>
        </div>
      )}
    </>
  );
}

// ── a book's page ────────────────────────────────────────────────────────

const READABLE = new Set(["epub", "cbz", "pdf"]);

function progressLine(item: ItemDetail): string {
  const loc = item.userData.locator;
  if (item.userData.played) return t("Finished");
  if (item.kind === "audiobook" && item.userData.positionMs > 0 && item.runtimeMs)
    return t("{percent}% listened · {left} left", { percent: Math.round((100 * item.userData.positionMs) / item.runtimeMs), left: clock(item.runtimeMs - item.userData.positionMs) });
  if (loc?.spine !== undefined) return t("Reading, chapter {n}", { n: loc.spine + 1 });
  if (loc?.page !== undefined) return t("Reading, page {n}", { n: loc.page + 1 });
  return "";
}

export function BookItem({ item, isAdmin, reload }: { item: ItemDetail; isAdmin: boolean; reload: () => void }) {
  const [book, setBook] = useState<Audiobook | null>(null);
  const [error, setError] = useState("");
  const [more, setMore] = useState(false);
  const audio = item.kind === "audiobook";
  const authors = (item.crew ?? []).filter((c) => c.role === "author");
  const narrators = (item.crew ?? []).filter((c) => c.role === "narrator");
  const authorNames = authors.map((a) => a.name).join(", ");
  const series = item.collections?.[0];

  useEffect(() => {
    if (!audio) return;
    api
      .get<Audiobook>(`/api/v1/items/${item.id}/audiobook`)
      .then(setBook)
      .catch((e) => setError(errText(e)));
  }, [audio, item.id, item.userData.positionMs]);

  async function markFinished(done: boolean) {
    await api.post(`/api/v1/items/${item.id}/played`, { played: done }).catch((e) => setError(errText(e)));
    reload();
  }
  const listen = (from?: number) => playBook(item.id, authorNames, item.posterId, from).catch((e) => setError(errText(e)));

  const overview = item.overview ?? "";
  const long = overview.length > 700;
  const progress = progressLine(item);

  return (
    <>
      <div className={audio ? "detail music" : "detail"}>
        <Poster title={item.title} imageId={item.posterId} square={audio} />
        <div className="detail-body">
          <div className="muted small upper">{audio ? t("Audiobook") : t("Book")}</div>
          <h1>{item.title}</h1>
          <div className="muted">
            {authors.length > 0 && (
              <>
                {t("by")}{" "}
                {authors.map((a, i) => (
                  <span key={a.personId}>
                    {i > 0 && ", "}
                    <Link to={`/person/${a.personId}`}>{a.name}</Link>
                  </span>
                ))}
              </>
            )}
            {narrators.length > 0 && (
              <>
                {" · "}
                {t("read by")}{" "}
                {narrators.map((n, i) => (
                  <span key={n.personId}>
                    {i > 0 && ", "}
                    <Link to={`/person/${n.personId}`}>{n.name}</Link>
                  </span>
                ))}
              </>
            )}
          </div>
          <div className="muted">
            {[
              series ? (
                <Link key="s" to={`/collection/${series.id}`}>
                  {series.title}
                  {item.indexNumber ? ` #${item.indexNumber}` : ""}
                </Link>
              ) : null,
              item.year,
              audio && item.runtimeMs ? duration(item.runtimeMs) : null,
            ]
              .filter(Boolean)
              .map((x, i) => (
                <span key={i}>
                  {i > 0 && " · "}
                  {x}
                </span>
              ))}
          </div>
          {item.genres && item.genres.length > 0 && (
            <div className="chips">
              {item.genres.map((g) => (
                <span key={g} className="chip">
                  {item.genreNames?.[g] ?? g}
                </span>
              ))}
            </div>
          )}
          {progress && <div className="small">{progress}</div>}
          <div className="actions">
            {audio ? (
              <button className="primary" disabled={!book?.parts.length} onClick={() => void listen()}>
                <PlayIcon weight="fill" aria-hidden /> {item.userData.positionMs > 0 && !item.userData.played ? t("Resume at {time}", { time: clock(item.userData.positionMs) }) : t("Listen")}
              </button>
            ) : (
              (item.versions ?? []).map((v) => {
                const f = v.files[0];
                const fmt = (f?.container ?? "").toLowerCase();
                return READABLE.has(fmt) && !f.missing ? (
                  <button key={v.id} className="primary" onClick={() => navigate(`/read/${f.id}`)}>
                    {t("Read {format}", { format: v.label || fmt.toUpperCase() })}
                  </button>
                ) : null;
              })
            )}
            {(item.versions ?? []).map((v) =>
              v.files.length === 1 && !v.files[0].missing ? (
                <a key={`d${v.id}`} className="button" href={`/api/v1/files/${v.files[0].id}/download`} download>
                  {audio || !v.label ? t("Download") : t("Download {label}", { label: v.label })}
                </a>
              ) : null,
            )}
            <button onClick={() => void markFinished(!item.userData.played)}>{item.userData.played ? t("Mark unfinished") : t("Mark finished")}</button>
          </div>
          {isAdmin && (
            <div className="actions">
              <AdminTools item={item} onChanged={reload} />
            </div>
          )}
        </div>
      </div>
      <Alert>{error}</Alert>
      {overview && (
        <section className="row">
          <p className="overview prewrap">{long && !more ? overview.slice(0, 700).replace(/\s+\S*$/, "") + "…" : overview}</p>
          {long && (
            <button className="link" onClick={() => setMore(!more)}>
              {more ? t("Show less") : t("Read more")}
            </button>
          )}
        </section>
      )}
      {audio && book && book.chapters.length > 1 && (
        <section className="row">
          <h2>{t("Chapters")}</h2>
          <ol className="chapters">
            {book.chapters.map((c, i) => {
              const end = book.chapters[i + 1]?.startMs ?? book.durationMs;
              return (
                <li key={i}>
                  <button className="link grow" onClick={() => void listen(c.startMs)}>
                    {c.title}
                  </button>
                  <span className="muted small">{clock(end - c.startMs)}</span>
                </li>
              );
            })}
          </ol>
        </section>
      )}
    </>
  );
}

// ── the reader ───────────────────────────────────────────────────────────

type Theme = "dark" | "light" | "sepia";

export function Reader({ fileId }: { fileId: string }) {
  const [info, setInfo] = useState<ReadInfo | null>(null);
  const [error, setError] = useState("");
  const [at, setAt] = useState(0); // spine index or page
  const [scroll, setScroll] = useState(0);
  const [theme, setTheme] = useState<Theme>(() => (localStorage.getItem("muncher.reader.theme") as Theme) || "dark");
  const [size, setSize] = useState(() => Number(localStorage.getItem("muncher.reader.size")) || 100);
  const [finished, setFinished] = useState(false);
  const frame = useRef<HTMLIFrameElement>(null);
  const saveTimer = useRef<number | undefined>(undefined);

  useEffect(() => {
    api
      .post<ReadInfo>(`/api/v1/files/${fileId}/read`)
      .then((r) => {
        setInfo(r);
        setFinished(r.finished);
        const loc = r.locator ?? {};
        setAt(loc.spine ?? loc.page ?? 0);
        setScroll(loc.scroll ?? 0);
      })
      .catch((e) => setError(errText(e)));
  }, [fileId]);

  const count = info?.format === "epub" ? (info.spine?.length ?? 0) : (info?.pages ?? 0);

  const save = useCallback(
    (loc: Record<string, number>, done = false) => {
      if (!info) return;
      window.clearTimeout(saveTimer.current);
      saveTimer.current = window.setTimeout(() => {
        void api.put(`/api/v1/items/${info.itemId}/reading`, { locator: loc, finished: done }).catch(() => undefined);
      }, 800);
    },
    [info],
  );

  const go = useCallback(
    (i: number) => {
      if (!info || i < 0 || i >= count) return;
      setAt(i);
      setScroll(0);
      const last = i === count - 1;
      if (last) setFinished(true);
      save(info.format === "epub" ? { spine: i, scroll: 0 } : { page: i }, last || finished);
    },
    [info, count, save, finished],
  );

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "ArrowRight" || e.key === "PageDown") go(at + 1);
      if (e.key === "ArrowLeft" || e.key === "PageUp") go(at - 1);
      if (e.key === "Escape") history.back();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [at, go]);

  // EPUB pages are same-origin (but script-free), so their scroll position
  // can be read and restored from here.
  function onFrameLoad() {
    const doc = frame.current?.contentDocument;
    const win = frame.current?.contentWindow;
    if (!doc || !win) return;
    const root = doc.scrollingElement ?? doc.documentElement;
    if (scroll > 0) root.scrollTop = scroll * (root.scrollHeight - root.clientHeight);
    win.addEventListener("keydown", (e) => {
      if (e.key === "ArrowRight") go(at + 1);
      if (e.key === "ArrowLeft") go(at - 1);
    });
    win.addEventListener(
      "scroll",
      () => {
        const f = root.scrollHeight > root.clientHeight ? root.scrollTop / (root.scrollHeight - root.clientHeight) : 0;
        save({ spine: at, scroll: Math.round(f * 1000) / 1000 }, finished);
      },
      { passive: true },
    );
  }

  if (error)
    return (
      <div className="reader">
        <div className="reader-bar">
          <button onClick={() => history.back()}>
            <ArrowLeftIcon aria-hidden /> {t("Back")}
          </button>
        </div>
        <Alert>{error}</Alert>
      </div>
    );
  if (!info) return <div className="center muted">{t("Opening…")}</div>;

  const tocAt = (info.toc ?? []).filter((t) => (info.spine ?? []).indexOf(t.href.split("#")[0]) >= 0);
  return (
    <div className={`reader reader-${theme}`}>
      <div className="reader-bar">
        <button onClick={() => history.back()} aria-label={t("Back")}>
          <ArrowLeftIcon aria-hidden />
        </button>
        <span className="reader-title" title={info.title}>
          {info.title}
        </span>
        {info.format === "epub" && tocAt.length > 0 && (
          <select
            aria-label={t("Chapter")}
            value={tocAt.find((t) => info.spine!.indexOf(t.href.split("#")[0]) === at)?.href ?? ""}
            onChange={(e) => go(info.spine!.indexOf(e.target.value.split("#")[0]))}
          >
            {!tocAt.some((t) => info.spine!.indexOf(t.href.split("#")[0]) === at) && <option value="">{t("Chapter {n}", { n: at + 1 })}</option>}
            {tocAt.map((t, i) => (
              <option key={i} value={t.href}>
                {" ".repeat(Math.max(0, t.level) * 2)}
                {t.title}
              </option>
            ))}
          </select>
        )}
        <span className="spacer" />
        {info.format !== "pdf" && (
          <>
            <button onClick={() => go(at - 1)} disabled={at <= 0} aria-label={t("Previous")}>
              <CaretLeftIcon aria-hidden />
            </button>
            <span className="muted small">
              {at + 1} / {count}
            </span>
            <button onClick={() => go(at + 1)} disabled={at >= count - 1} aria-label={t("Next")}>
              <CaretRightIcon aria-hidden />
            </button>
          </>
        )}
        {info.format === "epub" && (
          <>
            <button onClick={() => setSize(Math.max(70, size - 10))} aria-label={t("Smaller text")}>
              A−
            </button>
            <button onClick={() => setSize(Math.min(200, size + 10))} aria-label={t("Larger text")}>
              A+
            </button>
            <select aria-label={t("Theme")} value={theme} onChange={(e) => setTheme(e.target.value as Theme)}>
              <option value="dark">{t("Dark")}</option>
              <option value="light">{t("Light")}</option>
              <option value="sepia">{t("Sepia")}</option>
            </select>
          </>
        )}
        <label className="check small">
          <input
            type="checkbox"
            checked={finished}
            onChange={(e) => {
              setFinished(e.target.checked);
              void api.post(`/api/v1/items/${info.itemId}/played`, { played: e.target.checked });
            }}
          />{" "}
          {t("Finished")}
        </label>
      </div>
      {info.format === "epub" && (
        <iframe
          ref={frame}
          key={`${at}-${theme}-${size}`}
          className="reader-frame"
          title={info.title}
          sandbox="allow-same-origin"
          src={`${info.base}${info.spine![at]}?theme=${theme}&size=${size}`}
          onLoad={() => {
            localStorage.setItem("muncher.reader.theme", theme);
            localStorage.setItem("muncher.reader.size", String(size));
            onFrameLoad();
          }}
        />
      )}
      {info.format === "cbz" && (
        <div className="reader-page" onClick={(e) => go(e.clientX > window.innerWidth / 2 ? at + 1 : at - 1)}>
          <img src={`${info.base}page/${at}`} alt={t("Page {n}", { n: at + 1 })} />
          {at + 1 < count && <link rel="prefetch" href={`${info.base}page/${at + 1}`} />}
        </div>
      )}
      {info.format === "pdf" && <iframe className="reader-frame" title={info.title} src={`${info.base}file`} />}
    </div>
  );
}

// ── the audiobook bar ────────────────────────────────────────────────────

const RATES = [0.8, 1, 1.1, 1.25, 1.5, 1.75, 2];

export function BookBar() {
  const s = useBook();
  const b = s.book;
  if (!b) return null;
  const ch = chapterAt(b, s.positionMs);
  const chapter = b.chapters[ch];
  const sleepLabel = s.sleep === null ? t("Sleep") : s.sleep === "chapter" ? t("Sleep: chapter") : t("Sleep: {n} min", { n: Math.max(1, Math.round((s.sleep.at - Date.now()) / 60000)) });
  return (
    <div className="music-bar book-bar" role="region" aria-label={t("Audiobook player")}>
      <div className="mb-now">
        <Poster title={b.title} imageId={b.posterId} square />
        <div className="mb-text">
          <Link to={`/item/${b.id}`} className="mb-title">
            {b.title}
          </Link>
          <span className="muted small">{chapter?.title ?? b.author}</span>
        </div>
      </div>
      <div className="mb-center">
        <div className="mb-controls">
          <button className="icon-btn" aria-label={t("Previous chapter")} title={t("Previous chapter")} onClick={() => chapterStep(-1)}>
            <SkipBackIcon weight="fill" aria-hidden />
          </button>
          <button className="icon-btn" aria-label={t("Back 30 seconds")} title={t("Back 30 seconds")} onClick={() => skipBook(-30000)}>
            <ArrowCounterClockwiseIcon aria-hidden />
            <span className="skip-num">30</span>
          </button>
          <button className="icon-btn big" aria-label={s.playing ? t("Pause") : t("Play")} onClick={toggleBook}>
            {s.buffering && s.playing ? <CircleNotchIcon className="spin" aria-hidden /> : s.playing ? <PauseIcon weight="fill" aria-hidden /> : <PlayIcon weight="fill" aria-hidden />}
          </button>
          <button className="icon-btn" aria-label={t("Forward 30 seconds")} title={t("Forward 30 seconds")} onClick={() => skipBook(30000)}>
            <span className="skip-num">30</span>
            <ArrowClockwiseIcon aria-hidden />
          </button>
          <button className="icon-btn" aria-label={t("Next chapter")} title={t("Next chapter")} onClick={() => chapterStep(1)}>
            <SkipForwardIcon weight="fill" aria-hidden />
          </button>
        </div>
        <div className="mb-seek">
          <span className="muted small">{clock(s.positionMs)}</span>
          <input
            type="range"
            min={0}
            max={Math.max(1, b.durationMs)}
            step={1000}
            value={Math.min(s.positionMs, b.durationMs)}
            aria-label={t("Position in the book")}
            aria-valuetext={t("{position} of {duration}", { position: clock(s.positionMs), duration: clock(b.durationMs) })}
            onChange={(e) => seekBook(Number(e.target.value))}
          />
          <span className="muted small">−{clock(Math.max(0, b.durationMs - s.positionMs))}</span>
        </div>
        {s.error && (
          <div className="mb-error" role="alert">
            {s.error}
          </div>
        )}
      </div>
      <div className="mb-right">
        <select aria-label={t("Speed")} value={s.rate} onChange={(e) => setRate(Number(e.target.value))}>
          {RATES.map((r) => (
            <option key={r} value={r}>
              {r}×
            </option>
          ))}
        </select>
        <select
          aria-label={t("Sleep timer")}
          value=""
          onChange={(e) => {
            const v = e.target.value;
            setSleep(v === "off" ? null : v === "chapter" ? "chapter" : Number(v));
          }}
        >
          <option value="" disabled>
            {sleepLabel}
          </option>
          <option value="15">{count(15, "minute")}</option>
          <option value="30">{count(30, "minute")}</option>
          <option value="45">{count(45, "minute")}</option>
          <option value="60">{count(1, "hour")}</option>
          <option value="chapter">{t("End of chapter")}</option>
          <option value="off">{t("Off")}</option>
        </select>
        <button className="icon-btn" aria-label={t("Close the audiobook player")} title={t("Close")} onClick={closeBook}>
          <XIcon aria-hidden />
        </button>
      </div>
    </div>
  );
}
