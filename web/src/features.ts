import type { Features } from "./api";

/**
 * The parts of Muncher the server offers (admins can switch some off for
 * everyone). Set from system info when the app loads; reloadApp() reloads
 * it after an admin changes them.
 */
let current: Features = { issues: true, playlists: true, recommendations: true };

export const features = () => current;

export function setFeatures(f: Features | undefined) {
  current = { issues: true, playlists: true, recommendations: true, ...f };
}

/** Loads system info and the account again (App listens). */
export const reloadApp = () => window.dispatchEvent(new Event("muncher:reload"));
