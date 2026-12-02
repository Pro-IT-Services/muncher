import { useState } from "react";
import { CheckIcon } from "@phosphor-icons/react";
import { imageUrl, type Card } from "./api";
import { Link } from "./router";
import { count } from "./format";

/** "1 h 52 min" */
export function duration(ms?: number): string {
  if (!ms) return "";
  if (ms < 60000) return `${Math.max(1, Math.round(ms / 1000))} sec`;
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

// Titles without artwork get a stable colour pair derived from their name;
// the same placeholder shows while artwork loads or if it fails.
function hue(s: string): number {
  let h = 0;
  for (const ch of s) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return h % 360;
}

/** A poster, or a placeholder. imageId is one of our images; src an outside
 *  address (TMDb posters on Discover). */
export function Poster({
  title,
  wide = false,
  square = false,
  imageId,
  src,
}: {
  title: string;
  wide?: boolean;
  square?: boolean;
  imageId?: string;
  src?: string;
}) {
  const [failed, setFailed] = useState<string | null>(null);
  const url = src || (imageId ? imageUrl(imageId) : "");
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
      className={wide ? "poster wide" : square ? "poster square" : "poster"}
      style={{
        background: `linear-gradient(145deg, hsl(${h} 45% 28%), hsl(${(h + 40) % 360} 55% 14%))`,
      }}
      aria-hidden
    >
      <span>{initials}</span>
      {url && failed !== url && <img src={url} alt="" loading="lazy" decoding="async" onError={() => setFailed(url)} />}
    </div>
  );
}

/** A round portrait for cast and people. */
export function Portrait({ name, imageId, src }: { name: string; imageId?: string; src?: string }) {
  const [failed, setFailed] = useState(false);
  const h = hue(name);
  const initials = name
    .split(/\s+/)
    .slice(0, 2)
    .map((w) => w[0])
    .join("")
    .toUpperCase();
  return (
    <div
      className="portrait"
      style={{ background: `linear-gradient(145deg, hsl(${h} 30% 30%), hsl(${(h + 40) % 360} 35% 16%))` }}
      aria-hidden
    >
      <span>{initials}</span>
      {(src || imageId) && !failed && (
        <img src={src || imageUrl(imageId!)} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} />
      )}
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
          ? count(card.newEpisodes, "new episode")
          : count(card.episodeCount ?? 0, "episode")
        : card.kind === "season"
          ? count(card.episodeCount ?? 0, "episode")
          : (card.year ?? "");
  return (
    <Link to={href(card)} className="card-link" title={title}>
      <div className="card-art">
        <Poster
          title={title}
          wide={wide}
          square={!wide && ["artist", "album", "track", "audiobook"].includes(card.kind)}
          imageId={wide ? card.backdropId : card.posterId}
        />
        {card.played && (
          <span className="watched" title="Watched">
            <CheckIcon aria-hidden />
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
