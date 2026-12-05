import { N_, t } from "./i18n";

/** Names of the audio format badges the server derives from ffprobe. */
const NAMES: Record<string, string> = {
  atmos: N_("Dolby Atmos"),
  dtsx: N_("DTS:X"),
  dtshdma: N_("DTS-HD MA"),
  dts: N_("DTS"),
  truehd: N_("Dolby TrueHD"),
  eac3: N_("E-AC-3"),
};

/** The badge text for an audio track's `audioFormat`, or "" for none. */
export function audioFormatName(format?: string): string {
  return format && NAMES[format] ? t(NAMES[format]) : "";
}

/** A small badge for an audio track (nothing when it has none). */
export function AudioBadge({ format }: { format?: string }) {
  const name = audioFormatName(format);
  return name ? <span className="badge audio-badge">{name}</span> : null;
}
