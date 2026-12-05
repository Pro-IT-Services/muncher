import { N_ } from "./i18n";

/** The quality list, highest first. The ids are the server's levels: the
 *  admin's ceiling and the person's defaults use them, and the server holds
 *  the ceiling whatever a page sends. */
export const QUALITIES = [
  { id: "original", label: N_("Original") },
  { id: "1080p", label: N_("1080p · 8 Mbit/s") },
  { id: "720p", label: N_("720p · 4 Mbit/s") },
  { id: "720p-low", label: N_("720p · 2 Mbit/s") },
  { id: "480p", label: N_("480p · 1 Mbit/s") },
];

/** Index of a level in the list; "" is original. */
export const qualityIndex = (id?: string) => Math.max(0, QUALITIES.findIndex((q) => q.id === (id || "original")));

/** The levels a ceiling allows ("" for none): the ceiling and below. */
export const allowedQualities = (ceiling?: string) => QUALITIES.filter((_, i) => i >= qualityIndex(ceiling));
