import type { Card, Prefs, Stream, SubtitleStyle } from "./api";

// The same wording and rules as the web player and the Android app (apps/android/core).

export function duration(ms: number): string {
  const min = Math.floor(ms / 60000);
  if (ms < 60000) return `${Math.floor(ms / 1000)} s`;
  if (min < 60) return `${min} min`;
  return `${Math.floor(min / 60)} h ${String(min % 60).padStart(2, "0")} min`;
}

export function clock(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = String(s % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
}

/** A date such as "2024-03-12" in words ("12 March 2024"); what was given when it isn't one. */
export function day(iso: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  if (!m) return iso;
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
  return d.toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });
}

export function episodeCode(c: Card): string | null {
  if (c.kind !== "episode") return null;
  if (c.parentIndexNumber == null) return c.indexNumber != null ? `E${c.indexNumber}` : null;
  return c.indexNumber != null ? `S${c.parentIndexNumber} E${c.indexNumber}` : `S${c.parentIndexNumber}`;
}

export function timeLeft(c: Card): string | null {
  if (!c.runtimeMs || !c.positionMs) return null;
  return `${duration(Math.max(0, c.runtimeMs - c.positionMs))} left`;
}

export function cardLine(c: Card): string {
  const parts = [episodeCode(c), timeLeft(c)].filter(Boolean);
  return parts.length ? parts.join(", ") : c.year ? String(c.year) : "";
}

export function progress(c: Card): number {
  if (!c.runtimeMs || !c.positionMs) return 0;
  return Math.min(1, Math.max(0, c.positionMs / c.runtimeMs));
}

const sameLang = (a?: string, b?: string) => !!a && !!b && (a === b || a.slice(0, 2) === b.slice(0, 2) || languageName(a) === languageName(b));

/** Audio in the preferred language; subtitles off, forced only, or always (the web player's rule). */
export function defaultTracks(streams: Stream[], p: Prefs | null): { audio: string; subtitle: string } {
  const audios = streams.filter((s) => s.kind === "audio");
  const subs = streams.filter((s) => s.kind === "subtitle");
  const audio = p?.audioLanguage ? (audios.find((a) => sameLang(a.language, p.audioLanguage))?.id ?? "") : "";
  const mode = p?.subtitleMode || "forced";
  let subtitle = "";
  if (mode === "always") {
    const pick = subs.filter((s) => !s.forced);
    subtitle = (p?.subtitleLanguage ? pick.find((s) => sameLang(s.language, p.subtitleLanguage)) : pick[0])?.id ?? "";
  }
  if (!subtitle && mode !== "off") {
    const forced = subs.filter((s) => s.forced);
    const audioLang = audios.find((a) => a.id === audio)?.language ?? (audios.find((a) => a.default) ?? audios[0])?.language;
    subtitle = (forced.find((s) => sameLang(s.language, audioLang)) ?? forced[0])?.id ?? "";
  }
  return { audio, subtitle };
}

// ISO 639-2 codes video files carry, by their English names. Intl.DisplayNames is newer than
// the oldest TVs, so the common ones are listed here.
const LANGS: Record<string, string> = {
  en: "English", eng: "English", sk: "Slovak", slk: "Slovak", slo: "Slovak", cs: "Czech", ces: "Czech", cze: "Czech",
  de: "German", deu: "German", ger: "German", fr: "French", fra: "French", fre: "French", es: "Spanish", spa: "Spanish",
  it: "Italian", ita: "Italian", pt: "Portuguese", por: "Portuguese", nl: "Dutch", nld: "Dutch", dut: "Dutch",
  pl: "Polish", pol: "Polish", hu: "Hungarian", hun: "Hungarian", ru: "Russian", rus: "Russian", uk: "Ukrainian", ukr: "Ukrainian",
  ja: "Japanese", jpn: "Japanese", ko: "Korean", kor: "Korean", zh: "Chinese", zho: "Chinese", chi: "Chinese",
  tr: "Turkish", tur: "Turkish", sv: "Swedish", swe: "Swedish", da: "Danish", dan: "Danish", no: "Norwegian", nor: "Norwegian",
  fi: "Finnish", fin: "Finnish", el: "Greek", ell: "Greek", gre: "Greek", ro: "Romanian", ron: "Romanian", rum: "Romanian",
  hr: "Croatian", hrv: "Croatian", sr: "Serbian", srp: "Serbian", sl: "Slovenian", slv: "Slovenian", bg: "Bulgarian", bul: "Bulgarian",
  he: "Hebrew", heb: "Hebrew", ar: "Arabic", ara: "Arabic", hi: "Hindi", hin: "Hindi", th: "Thai", tha: "Thai", vi: "Vietnamese", vie: "Vietnamese",
};

export function languageName(code?: string): string {
  if (!code || code === "und") return "";
  return LANGS[code.toLowerCase()] ?? code.toUpperCase();
}

/** "Slovak, forced", "English, Commentary, stereo": a track's name in menus. */
export function trackLabel(s: Stream): string {
  const lang = languageName(s.language);
  let title = (s.title ?? "").trim();
  if (lang && title.toLowerCase().startsWith(lang.toLowerCase())) title = title.slice(lang.length);
  title = title.replace(/^[\s(),-]+|[\s(),-]+$/g, "");
  if (s.forced && title.toLowerCase() === "forced") title = "";
  const ch = s.kind === "audio" ? ({ 1: "mono", 2: "stereo", 6: "5.1", 8: "7.1" } as Record<number, string>)[s.channels ?? 0] : undefined;
  return [lang || (s.kind === "audio" ? "Audio" : "Subtitles"), title, s.forced ? "forced" : "", ch].filter(Boolean).join(", ");
}

/** The person's subtitle look as CSS for a picture `height` pixels tall (5 % of it at 100 %). */
export function subtitleCss(style: SubtitleStyle | null | undefined, height: number): Record<string, string> {
  const s = style ?? { size: 100, position: 8, color: "white", background: 0, outline: true, font: "sans" };
  const colors: Record<string, string> = { white: "#ffffff", yellow: "#ffe14d", cyan: "#5ee7ff", green: "#7dff8a" };
  const fonts: Record<string, string> = { sans: "sans-serif", serif: "serif", mono: "monospace" };
  return {
    color: colors[s.color] ?? "#ffffff",
    background: `rgba(0,0,0,${Math.min(100, Math.max(0, s.background)) / 100})`,
    fontFamily: fonts[s.font] ?? "sans-serif",
    fontSize: `${Math.round((height * 0.05 * Math.min(200, Math.max(50, s.size))) / 100)}px`,
    bottom: `${Math.min(40, Math.max(0, s.position))}%`,
    textShadow: s.outline ? "0 0 3px #000, 0 0 4px #000, 2px 2px 3px #000, -2px -2px 3px #000" : "none",
  };
}
