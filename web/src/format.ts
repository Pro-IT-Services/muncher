import { intlLocale, t, N_ } from "./i18n";

// Dates, times and numbers follow the app's language (see i18n.ts).
export { count } from "./i18n";

export const when = (iso: string) =>
  new Date(iso).toLocaleString(intlLocale(), { dateStyle: "medium", timeStyle: "short" });

/** A calendar date such as a premiere: "27 Feb 2024". */
export const day = (iso: string) =>
  new Date(iso).toLocaleDateString(intlLocale(), { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });

export function relative(iso: string): string {
  const diff = new Date(iso).getTime() - Date.now();
  const abs = Math.abs(diff);
  const rtf = new Intl.RelativeTimeFormat(intlLocale(), { numeric: "auto" });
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
  if (minutes % 1440 === 0) return minutes === 1440 ? t("daily") : t("every {n} days", { n: minutes / 1440 });
  if (minutes % 60 === 0) return minutes === 60 ? t("hourly") : t("every {n} hours", { n: minutes / 60 });
  return t("every {n} min", { n: minutes });
}

/** Plain names for background task kinds (the server's ids are internal). */
const KIND_NAMES: Record<string, string> = {
  backup: N_("Database backup"),
  "jobs.cleanup": N_("Clean up old tasks"),
  "library.scan": N_("Library scan"),
  "library.scan_all": N_("Scan all libraries"),
  "metadata.refresh_item": N_("Refresh a title's details"),
  "metadata.refresh_library": N_("Refresh a library's details"),
  "metadata.refresh_stale": N_("Refresh old details"),
  "playback.trickplay": N_("Make seek previews"),
  "playback.markers": N_("Find intros and credits"),
  "playback.markers.item": N_("Find intros and credits in one title"),
  "requests.check": N_("Check whether requests have arrived"),
  "requests.send": N_("Send a request on"),
  "downloads.convert": N_("Make a download copy"),
  "downloads.cleanup": N_("Remove expired download copies"),
  "manager.apply": N_("Rename and organise files"),
  "import.preview": N_("Preview an import"),
  "import.apply": N_("Import from another media server"),
};

export const kindName = (kind: string) => (KIND_NAMES[kind] ? t(KIND_NAMES[kind]) : kind);

/** Words the server sends as ids, in the viewer's language; unknown ids are shown as they are. */
const label = (names: Record<string, string>) => (id: string) => (names[id] ? t(names[id]) : id);

/** Why a video was converted rather than played as it is (the server's reason ids). */
export const reasonName = label({
  container: N_("file format"),
  video_codec: N_("video format"),
  video_profile: N_("video profile"),
  video_level: N_("video level"),
  video_bit_depth: N_("10-bit video"),
  video_hdr: N_("HDR"),
  video_resolution: N_("resolution"),
  bitrate: N_("quality limit"),
  audio_codec: N_("audio format"),
  audio_channels: N_("audio channels"),
  audio_track: N_("audio track"),
  subtitle_burn: N_("picture subtitles"),
  forced: N_("requested"),
  keyframes_unavailable: N_("file index"),
});

/** A background task's state. */
export const jobState = label({
  queued: N_("waiting"),
  running: N_("running"),
  succeeded: N_("done"),
  failed: N_("failed"),
  cancelled: N_("cancelled"),
});

/** One file step of a rename or export. */
export const stepState = label({ done: N_("done"), skipped: N_("skipped"), failed: N_("failed"), undone: N_("undone") });

/** How a backup file was made. */
export const backupKind = label({ scheduled: N_("scheduled"), manual: N_("manual"), "pre-migrate": N_("before update") });

/** A show's status as TMDb gives it. */
export const showStatus = label({
  "Returning Series": N_("Continuing"),
  Ended: N_("Ended"),
  Canceled: N_("Cancelled"),
  "In Production": N_("In production"),
  Planned: N_("Planned"),
  Pilot: N_("Pilot"),
});
