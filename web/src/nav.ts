import type { Nav } from "./api";

/** A place in the top bar; id is what a user's Nav orders and hides. */
export type Place = { id: string; to: string; label: string; active: boolean };

/** Places in the user's order: the ordered ones first, then the rest in
 *  their usual order (new libraries appear at the end of their group). */
export function arrange(places: Place[], nav?: Nav): Place[] {
  const order = nav?.order ?? [];
  const rank = new Map(order.map((id, i) => [id, i]));
  const ordered = places.filter((p) => rank.has(p.id)).sort((a, b) => rank.get(a.id)! - rank.get(b.id)!);
  return [...ordered, ...places.filter((p) => !rank.has(p.id))];
}

/** The places shown: arranged, without the hidden ones. */
export function shown(places: Place[], nav?: Nav): Place[] {
  const hidden = new Set(nav?.hidden ?? []);
  return arrange(places, nav).filter((p) => !hidden.has(p.id));
}
