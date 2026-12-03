import { useState } from "react";
import { XIcon } from "@phosphor-icons/react";
import { api, type RecCard, type RecReason, type RecRow } from "./api";
import { t } from "./i18n";
import { displayTitle, MediaCard } from "./media";

/** Why a title was recommended, in a few words. */
export function reasonText(r: RecReason): string {
  switch (r.kind) {
    case "watched":
      return t("Because you watched {title}", { title: displayTitle(r.title ?? "") });
    case "person":
      return r.role === "actor" ? t("With {name}", { name: r.name ?? "" }) : t("By {name}", { name: r.name ?? "" });
    case "genre":
      return t("Because you like {genre}", { genre: r.name ?? "" });
    case "collection":
      return t("Part of {name}", { name: r.name ?? "" });
    case "viewers":
      return t("Liked by people with your taste");
    case "new":
      return t("New here");
    case "rated":
      return t("Highly rated");
    case "explore":
      return t("Something different");
    default:
      return t("Popular here");
  }
}

/** The heading of a row of recommendations. */
export function rowTitle(row: RecRow): string {
  switch (row.kind) {
    case "becauseYouWatched":
      return t("Because you watched {title}", { title: displayTitle(row.seed?.title ?? "") });
    case "genre":
      return t("Because you like {genre}", { genre: row.genre ?? "" });
    default:
      return t("Recommended for you");
  }
}

/** Says the viewer is not interested in a title, or takes it back. */
export function setNotInterested(id: string, on: boolean) {
  return api.post(`/api/v1/items/${id}/not-interested`, { notInterested: on });
}

/** A row of recommended titles. With onDismiss, each card has a
 *  "Not interested" button; with reasons, each says why it was picked. */
export function RecommendationRow({
  title,
  cards,
  reasons = false,
  onDismiss,
}: {
  title: string;
  cards: RecCard[];
  reasons?: boolean;
  onDismiss?: (card: RecCard) => void;
}) {
  if (cards.length === 0) return null;
  return (
    <section className="row">
      <h2>{title}</h2>
      <div className="row-scroll">
        {cards.map((c) => (
          <div key={c.id} className="rec-card">
            <MediaCard card={c} note={reasons ? reasonText(c.reason) : undefined} />
            {onDismiss && (
              <button
                className="rec-dismiss"
                title={t("Not interested")}
                aria-label={t("Not interested in {title}", { title: displayTitle(c.title) })}
                onClick={() => onDismiss(c)}
              >
                <XIcon weight="bold" aria-hidden />
              </button>
            )}
          </div>
        ))}
      </div>
    </section>
  );
}

/** Rows of recommendations with "Not interested" and a way to undo it. */
export function RecommendationRows({ rows, onChanged }: { rows: RecRow[]; onChanged: () => void }) {
  const [hidden, setHidden] = useState<RecCard | null>(null);
  const [gone, setGone] = useState<Set<string>>(new Set());
  const [error, setError] = useState("");

  async function dismiss(c: RecCard) {
    setError("");
    try {
      await setNotInterested(c.id, true);
      setGone((g) => new Set(g).add(c.id));
      setHidden(c);
    } catch (e) {
      setError(String((e as Error).message ?? e));
    }
  }
  async function undo() {
    if (!hidden) return;
    const c = hidden;
    setHidden(null);
    try {
      await setNotInterested(c.id, false);
      setGone((g) => {
        const n = new Set(g);
        n.delete(c.id);
        return n;
      });
      onChanged();
    } catch (e) {
      setError(String((e as Error).message ?? e));
    }
  }

  return (
    <>
      {hidden && (
        <div className="alert alert-info rec-undo" role="status">
          <span>{t("{title} won't be recommended to you.", { title: displayTitle(hidden.title) })}</span>
          <button className="link" onClick={() => void undo()}>
            {t("Undo")}
          </button>
        </div>
      )}
      {error && (
        <div className="alert alert-error" role="alert">
          {error}
        </div>
      )}
      {rows.map((row) => (
        <RecommendationRow
          key={row.kind + (row.seed?.id ?? "") + (row.genre ?? "")}
          title={rowTitle(row)}
          cards={row.items.filter((c) => !gone.has(c.id))}
          reasons={row.kind === "forYou"}
          onDismiss={(c) => void dismiss(c)}
        />
      ))}
    </>
  );
}
