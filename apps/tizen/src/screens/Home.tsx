import { useCallback, useEffect, useRef, useState } from "react";
import type { Card } from "../api";
import { CardView, Rail, useApp, useData, useRestoreFocus } from "../app";
import { genres, scores } from "../details";
import { duration, episodeCode, timeLeft } from "../format";
import { useImage } from "../images";
import { focusEl, restoreFocus, useKeys } from "../nav";
import { Keys } from "../platform";
import { preloadSummaries, useSummary } from "../summaries";

/**
 * A row of Home. continueRow: Continue watching, where OK held on a card offers to hide it.
 * waiting: watchlist titles not in a library yet, by card id, with their poster's address.
 */
type Row = { title: string; cards: Card[]; wide?: boolean; continueRow?: boolean; waiting?: Record<string, string> };

/** How long the note with Undo stays after hiding a title from Continue watching. */
const UNDO_MS = 8000;

/** The name a Continue watching card goes by: an episode's show. */
const titleOf = (c: Card) => (c.kind === "episode" && c.showTitle ? c.showTitle : c.title ?? "");

/**
 * Home: the focused title's artwork and details on top, then Continue watching (one row across
 * all libraries, with Next up), the watchlist and what was added to each library. Nothing
 * plays by itself.
 */
export function HomeScreen() {
  const { api, go } = useApp();
  const { data: rows, error } = useData<Row[]>("home", async () => {
    const [home, libs, list] = await Promise.all([api.home(), api.libraries(), api.watchlist().catch(() => null)]);
    const video = libs.filter((l) => ["movie", "show", "anime", "documentary"].indexOf(l.kind) >= 0);
    const added = await Promise.all(video.map(async (l) => ({ title: `Recently added in ${l.name}`, cards: (await api.libraryItems(l.id, "added", 0, 20)).items })));
    const rows: Row[] = [];
    if (home.continueWatching?.length) rows.push({ title: "Continue watching", cards: home.continueWatching, wide: true, continueRow: true });
    const entries = (list?.items ?? []).slice(0, 20);
    if (entries.length) {
      const waiting: Record<string, string> = {};
      const cards = entries.map((e): Card => {
        if (e.card) return e.card;
        waiting[e.id] = e.posterUrl ?? "";
        return { id: e.id, kind: e.kind, title: e.title, year: e.year };
      });
      rows.push({ title: "Your watchlist", cards, waiting });
    }
    return rows.concat(added.filter((r) => r.cards.length > 0));
  });
  const [hero, setHero] = useState<Card | null>(null);
  // Hiding from Continue watching: the card asked about, the cards gone, and the note with Undo
  // (or what went wrong).
  const [asking, setAsking] = useState<Card | null>(null);
  const [gone, setGone] = useState<string[]>([]);
  const [undo, setUndo] = useState<{ card: Card; failed?: string } | null>(null);
  const isWaiting = (row: Row, c: Card) => !!row.waiting && c.id in row.waiting;
  // Every card's header details in one go, so the header changes without waiting.
  useEffect(() => {
    if (rows)
      preloadSummaries(
        api,
        ([] as string[]).concat(...rows.map((r) => r.cards.filter((c) => !isWaiting(r, c)).map((c) => c.showId ?? c.id))),
      );
  }, [api, rows]);
  useRestoreFocus(!!rows && rows.length > 0);
  const shownRows = (rows ?? [])
    .map((r) => (r.continueRow ? { ...r, cards: r.cards.filter((c) => gone.indexOf(c.id) < 0) } : r))
    .filter((r) => r.cards.length > 0 || (r.continueRow && undo));
  const firstCard = shownRows.length ? shownRows[0].cards[0] : undefined;
  const shown = hero ?? firstCard ?? null;
  const heroWaiting = !!shown && shownRows.some((r) => isWaiting(r, shown));

  // The note goes away after a while; focus on its Undo goes back to the row.
  useEffect(() => {
    if (!undo) return;
    const t = window.setTimeout(() => {
      const inNote = !!(document.activeElement as HTMLElement | null)?.closest(".row-note");
      setUndo(null);
      if (inNote) requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-group=row-0]") ?? document));
    }, UNDO_MS);
    return () => clearTimeout(t);
  }, [undo]);

  const hide = async (c: Card) => {
    setAsking(null);
    // An episode stands for its show.
    const target = c.kind === "episode" && c.showId ? c.showId : c.id;
    try {
      await api.setContinueHidden(target, true);
      setGone((g) => g.concat(c.id));
      setHero(null);
      setUndo({ card: c });
    } catch (e) {
      setUndo({ card: c, failed: `Can't hide ${titleOf(c)}: ${(e as Error).message}` });
    }
    requestAnimationFrame(() => focusEl(document.querySelector<HTMLElement>(".row-note [data-focus]")));
  };
  const unhide = async (c: Card) => {
    // The note (and its focused Undo) goes away: keep focus in the row meanwhile.
    restoreFocus(undefined, document.querySelector("[data-group=row-0]") ?? document);
    setUndo(null);
    const target = c.kind === "episode" && c.showId ? c.showId : c.id;
    try {
      await api.setContinueHidden(target, false);
      setGone((g) => g.filter((id) => id !== c.id));
      // After the card is back in the row (the next render), focus it.
      window.setTimeout(() => focusEl(document.querySelector<HTMLElement>(`[data-key="${"Continue watching/" + c.id}"]`)), 50);
    } catch (e) {
      setUndo({ card: c, failed: `Can't show ${titleOf(c)} again: ${(e as Error).message}` });
      requestAnimationFrame(() => focusEl(document.querySelector<HTMLElement>(".row-note [data-focus]")));
    }
  };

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
        {shown && <Hero card={shown} waiting={heroWaiting} />}
        {error && <p className="body error" style={{ position: "absolute", left: 56, top: 120 }}>Can't load Home: {error}</p>}
        {rows && rows.length === 0 && (
          <p className="body" style={{ position: "absolute", left: 56, top: 560 }}>
            Nothing here yet. Add a library on the web under Server → Libraries.
          </p>
        )}
        <div className="rows" data-scroll-y="40">
          {shownRows.map((row, ri) => (
            <section key={row.title} style={{ marginBottom: 40 }}>
              <div className="row-head">
                <h2 className="row-heading">{row.title}</h2>
                {row.continueRow && undo && (
                  <div className="row-note">
                    <span>
                      {undo.failed || `${titleOf(undo.card)} is hidden from Continue Watching. Your progress is kept.`}
                    </span>
                    {undo.failed ? (
                      <div className="btn" data-focus="" tabIndex={-1} onClick={() => setUndo(null)}>
                        OK
                      </div>
                    ) : (
                      <div className="btn" data-focus="" data-key="undo-hide" tabIndex={-1} onClick={() => void unhide(undo.card)}>
                        Undo
                      </div>
                    )}
                  </div>
                )}
              </div>
              <div className="row" data-scroll-x="" data-group={`row-${ri}`}>
                {row.cards.map((c, ci) => {
                  const waiting = isWaiting(row, c);
                  return (
                    <CardView
                      key={c.id}
                      card={c}
                      wide={row.wide}
                      image={waiting ? null : api.imageUrl(row.wide ? c.backdropId ?? c.posterId : c.posterId)}
                      plainSrc={waiting ? row.waiting![c.id] || undefined : undefined}
                      note={waiting ? "Waiting for the library" : undefined}
                      focusKey={`${row.title}/${c.id}`}
                      isDefault={ri === 0 && ci === 0}
                      onFocus={() => setHero(c)}
                      // A title waiting for the library has no page yet.
                      onOpen={() => (waiting ? undefined : row.wide ? open(c) : go({ name: "item", id: c.id }))}
                      onLongPress={row.continueRow ? () => setAsking(c) : undefined}
                    />
                  );
                })}
              </div>
            </section>
          ))}
        </div>
      </div>
      {asking && <HideDialog card={asking} onHide={() => void hide(asking)} onCancel={() => setAsking(null)} />}
    </>
  );
}

/** OK held on a Continue watching card: hide the title from the row (its progress stays). */
function HideDialog({ card, onHide, onCancel }: { card: Card; onHide: () => void; onCancel: () => void }) {
  const opener = useRef(document.activeElement as HTMLElement | null);
  useEffect(() => {
    requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-trap]") ?? document));
  }, []);
  const cancel = useCallback(() => {
    onCancel();
    const el = opener.current;
    requestAnimationFrame(() => focusEl(el));
  }, [onCancel]);
  useKeys(
    useCallback(
      (code: number) => {
        if (code === Keys.back || code === Keys.escape || code === Keys.backspace) {
          cancel();
          return true;
        }
        return false;
      },
      [cancel],
    ),
  );
  return (
    <>
      <div className="dialog-dim" />
      <div className="dialog" data-trap="">
        <h1 className="page-heading" style={{ fontSize: 44 }}>{titleOf(card)}</h1>
        <div>
          <div className="btn" data-focus="" data-default="" tabIndex={-1} onClick={onHide}>
            Hide from Continue Watching
          </div>
          <div className="btn" data-focus="" tabIndex={-1} onClick={cancel}>
            Cancel
          </div>
        </div>
      </div>
    </>
  );
}

/** The focused title's backdrop, logo, tagline and facts (details preloaded for every card). */
function Hero({ card, waiting }: { card: Card; waiting?: boolean }) {
  const { api } = useApp();
  const img = useImage(waiting ? null : api.imageUrl(card.backdropId ?? card.posterId), api.token);
  const summary = useSummary(api, waiting ? null : card.showId ?? card.id); // an episode shows its show's logo
  const logo = useImage(summary ? api.imageUrl(summary.logoId) : null, api.token);
  const score = summary ? scores(summary)[0] : undefined;
  const line = [
    card.kind === "episode" ? card.title : null,
    episodeCode(card),
    card.year ? String(card.year) : null,
    summary && card.kind !== "episode" ? genres(summary, 2).join(", ") || null : null,
    card.runtimeMs && !card.positionMs ? duration(card.runtimeMs) : null,
    timeLeft(card),
    score ? `${score.source} ${score.value}` : null,
    waiting ? "Waiting for the library" : null,
  ].filter(Boolean);
  const name = card.showTitle ?? card.title;
  return (
    <div className="hero">
      {img && <div className={`backdrop${card.spoiler ? " blurred" : ""}`} style={{ backgroundImage: `url("${img}")` }} />}
      <div className="shade-x" />
      <div className="shade-y" />
      <div className="text">
        {logo ? <img className="hero-logo" src={logo} alt={name} /> : <h1 className="title">{name}</h1>}
        {summary?.tagline && card.kind !== "episode" && <p className="tagline">{summary.tagline}</p>}
        <div className="meta">{line.map((t) => <span key={t!}>{t}</span>)}</div>
      </div>
    </div>
  );
}
