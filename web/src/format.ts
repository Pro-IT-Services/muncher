/** The app's language for dates, times and numbers: its words are British
 *  English, so month names and "2 hours ago" must be too. */
export const LOCALE = "en-GB";

export const when = (iso: string) =>
  new Date(iso).toLocaleString(LOCALE, { dateStyle: "medium", timeStyle: "short" });

/** A calendar date such as a premiere: "27 Feb 2024". */
export const day = (iso: string) =>
  new Date(iso).toLocaleDateString(LOCALE, { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });

/** "1 song", "4 songs"; many is for irregular words ("1 person", "3 people"). */
export function count(n: number, one: string, many = one + "s"): string {
  return `${n.toLocaleString(LOCALE)} ${n === 1 ? one : many}`;
}

export function relative(iso: string): string {
  const diff = new Date(iso).getTime() - Date.now();
  const abs = Math.abs(diff);
  const rtf = new Intl.RelativeTimeFormat(LOCALE, { numeric: "auto" });
  if (abs < 60_000) return rtf.format(Math.round(diff / 1000), "second");
  if (abs < 3_600_000) return rtf.format(Math.round(diff / 60_000), "minute");
  if (abs < 86_400_000) return rtf.format(Math.round(diff / 3_600_000), "hour");
  return rtf.format(Math.round(diff / 86_400_000), "day");
}

export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 ? 1 : 0)} ${units[i]}`;
}

export function interval(minutes: number): string {
  if (minutes % 1440 === 0) return minutes === 1440 ? "daily" : `every ${minutes / 1440} days`;
  if (minutes % 60 === 0) return minutes === 60 ? "hourly" : `every ${minutes / 60} hours`;
  return `every ${minutes} min`;
}

/** Plain names for background task kinds (the server's ids are internal). */
const KIND_NAMES: Record<string, string> = {
  backup: "Database backup",
  "jobs.cleanup": "Clean up old tasks",
  "library.scan": "Library scan",
  "library.scan_all": "Scan all libraries",
  "metadata.refresh_item": "Refresh a title's details",
  "metadata.refresh_library": "Refresh a library's details",
  "metadata.refresh_stale": "Refresh old details",
  "playback.trickplay": "Make seek previews",
  "playback.markers": "Find intros and credits",
  "requests.check": "Check whether requests have arrived",
  "requests.send": "Send a request on",
  "downloads.convert": "Make a download copy",
  "downloads.cleanup": "Remove expired download copies",
  "manager.apply": "Rename and organise files",
};

export const kindName = (kind: string) => KIND_NAMES[kind] ?? kind;
