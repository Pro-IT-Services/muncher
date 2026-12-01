import type { Card } from "./api";
import { Link } from "./router";

/** "1 h 52 min" */
export function duration(ms?: number): string {
  if (!ms) return "";
  const min = Math.round(ms / 60000);
  if (min < 60) return `${min} min`;
  return `${Math.floor(min / 60)} h ${min % 60} min`;
}

/** "0:46", "1:02:03" */
export function clock(ms: number): string {
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const sec = String(total % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
}

/** "S01E02" */
export function episodeCode(season?: number, episode?: number): string {
  if (season === undefined || episode === undefined) return "";
  return `S${String(season).padStart(2, "0")}E${String(episode).padStart(2, "0")}`;
}

// Artwork arrives with metadata in Phase 2; until then each title gets a
// stable colour pair derived from its name.
function hue(s: string): number {
  let h = 0;
  for (const ch of s) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return h % 360;
}

export function Poster({ title, wide = false }: { title: string; wide?: boolean }) {
  const h = hue(title);
  const initials = title
    .replace(/^(the|a|an)\s+/i, "")
    .split(/\s+/)
    .slice(0, 2)
    .map((w) => w[0])
    .join("")
    .toUpperCase();
  return (
    <div
      className={wide ? "poster wide" : "poster"}
      style={{
        background: `linear-gradient(145deg, hsl(${h} 45% 28%), hsl(${(h + 40) % 360} 55% 14%))`,
      }}
      aria-hidden
    >
      <span>{initials}</span>
    </div>
  );
}

function href(c: Card): string {
  return `/item/${c.id}`;
}

export function MediaCard({ card, wide = false }: { card: Card; wide?: boolean }) {
  const runtime = card.runtimeMs ?? 0;
  const progress = card.positionMs > 0 && runtime > 0 ? Math.min(1, card.positionMs / runtime) : 0;
  const title = card.kind === "episode" && card.showTitle ? card.showTitle : card.title;
  const subtitle =
    card.kind === "episode"
      ? `${episodeCode(card.parentIndexNumber, card.indexNumber)} · ${card.title}`
      : card.kind === "show"
        ? card.newEpisodes
          ? `${card.newEpisodes} new episode${card.newEpisodes > 1 ? "s" : ""}`
          : `${card.episodeCount ?? 0} episodes`
        : card.kind === "season"
          ? `${card.episodeCount ?? 0} episodes`
          : (card.year ?? "");
  return (
    <Link to={href(card)} className="card-link" title={title}>
      <div className="card-art">
        <Poster title={title} wide={wide} />
        {card.played && (
          <span className="watched" title="Watched">
            ✓
          </span>
        )}
        {!card.played && (card.unplayedCount ?? 0) > 0 && card.kind !== "movie" && (
          <span className="unplayed" title={`${card.unplayedCount} unwatched`}>
            {card.unplayedCount}
          </span>
        )}
        {progress > 0 && (
          <div className="card-progress">
            <div style={{ width: `${progress * 100}%` }} />
          </div>
        )}
      </div>
      <div className="card-title">{title}</div>
      <div className="card-sub muted">{subtitle}</div>
    </Link>
  );
}

export function Grid({ cards, wide = false }: { cards: Card[]; wide?: boolean }) {
  return (
    <div className={wide ? "grid wide" : "grid"}>
      {cards.map((c) => (
        <MediaCard key={c.id} card={c} wide={wide} />
      ))}
    </div>
  );
}

export function Row({ title, cards, wide = false }: { title: string; cards: Card[]; wide?: boolean }) {
  if (cards.length === 0) return null;
  return (
    <section className="row">
      <h2>{title}</h2>
      <div className={wide ? "row-scroll wide" : "row-scroll"}>
        {cards.map((c) => (
          <MediaCard key={c.id} card={c} wide={wide} />
        ))}
      </div>
    </section>
  );
}
