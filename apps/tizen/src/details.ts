import type { ItemDetail, Stream, Summary, Version } from "./api";
import { duration, languageName, trackLabel } from "./format";

// What a movie's or show's page says about it: the same rules as the Android app
// (apps/android/core/src/main/kotlin/tv/muncher/core/Details.kt).

/** Genres in the viewer's language when the server has them. */
export function genres(item: ItemDetail | Summary, max = 3): string[] {
  return (item.genres ?? []).slice(0, max).map((g) => item.genreNames?.[g] ?? g);
}

/** "ends at 22:14": when playback would end if started now, from the time left. */
export function endsAt(item: ItemDetail, now = Date.now()): string | null {
  if (!item.runtimeMs || item.runtimeMs <= 0) return null;
  const left = Math.max(0, item.runtimeMs - (item.userData?.positionMs ?? 0));
  const at = new Date(now + left);
  return `ends at ${at.getHours()}:${String(at.getMinutes()).padStart(2, "0")}`;
}

/** The line under the title: year, genres, runtime, age rating. */
export function meta(item: ItemDetail): string[] {
  return [
    item.year ? String(item.year) : "",
    genres(item).join(", "),
    item.runtimeMs && item.runtimeMs > 0 ? duration(item.runtimeMs) : "",
    item.contentRating ?? "",
  ].filter(Boolean);
}

/** Scores from other sites, best known first: "IMDb 7.9", "Rotten Tomatoes 91%", "TMDb 8.0". */
export function scores(item: ItemDetail | Summary): { source: string; value: string }[] {
  const r = (s: string) => (item.ratings ?? []).find((x) => x.source === s);
  const out: { source: string; value: string }[] = [];
  const imdb = r("imdb");
  if (imdb) out.push({ source: "IMDb", value: imdb.value.toFixed(1) });
  const rt = r("rotten_tomatoes");
  if (rt) out.push({ source: "Rotten Tomatoes", value: `${Math.trunc(rt.value)}%` });
  const mc = r("metacritic");
  if (mc) out.push({ source: "Metacritic", value: String(Math.trunc(mc.value)) });
  if (!imdb && item.communityRating && item.communityRating > 0) out.push({ source: "TMDb", value: item.communityRating.toFixed(1) });
  return out;
}

/** People behind it: "Directed by …", "Written by …", and the studio or network. */
export function credits(item: ItemDetail): { label: string; names: string }[] {
  const names = (...roles: string[]) => {
    const seen: string[] = [];
    for (const c of item.crew ?? []) {
      if (roles.indexOf((c.role ?? "").toLowerCase()) >= 0 && seen.indexOf(c.name) < 0) seen.push(c.name);
    }
    return seen.slice(0, 3);
  };
  const out: { label: string; names: string }[] = [];
  const dir = names("director");
  if (dir.length) out.push({ label: "Directed by", names: dir.join(", ") });
  const wr = names("writer", "screenplay", "creator");
  if (wr.length) out.push({ label: item.kind === "show" ? "Created by" : "Written by", names: wr.join(", ") });
  // A show's network first (where it aired), else the studios that made it.
  const nets = item.kind === "show" ? item.networks ?? [] : [];
  const st = nets.length ? nets.slice(0, 2) : (item.studios ?? []).slice(0, 2);
  if (st.length) out.push({ label: nets.length ? "Network" : "Studio", names: st.join(", ") });
  return out;
}

export function streamsOf(v?: Version): Stream[] {
  return v?.files?.[0]?.streams ?? [];
}

/** Picture and sound of a version: "4K", "Dolby Vision", "5.1 Dolby Atmos", "Subtitles: Slovak, English". */
export function badges(v?: Version): string[] {
  if (!v) return [];
  const streams = streamsOf(v);
  const out: string[] = [];
  const res = resolution(v.width ?? 0, v.height ?? 0);
  if (res) out.push(res);
  const h = hdr(v.hdrFormat ?? "");
  if (h) out.push(h);
  const audios = streams.filter((s) => s.kind === "audio");
  if (audios.length) out.push(audio(audios.reduce((a, b) => ((b.channels ?? 0) > (a.channels ?? 0) ? b : a))));
  const subs: string[] = [];
  for (const s of streams) {
    const n = s.kind === "subtitle" ? languageName(s.language) : "";
    if (n && subs.indexOf(n) < 0) subs.push(n);
  }
  if (subs.length) out.push(`Subtitles: ${subs.slice(0, 3).join(", ")}${subs.length > 3 ? ` +${subs.length - 3}` : ""}`);
  return out;
}

export function resolution(width: number, height: number): string | null {
  if (width >= 3200 || height >= 1700) return "4K";
  if (width >= 1800 || height >= 1000) return "1080p";
  if (width >= 1200 || height >= 700) return "720p";
  return width > 0 ? "SD" : null;
}

export function hdr(format: string): string | null {
  const f = format.toLowerCase();
  if (!f) return null;
  if (f.indexOf("dolby vision") >= 0 || f.indexOf("dovi") >= 0) return "Dolby Vision";
  if (f.indexOf("hdr10+") >= 0) return "HDR10+";
  if (f.indexOf("hlg") >= 0) return "HLG";
  return "HDR10";
}

export function audio(s: Stream): string {
  const n = s.channels ?? 0;
  const ch = n === 0 ? "" : n === 1 ? "Mono" : n === 2 ? "Stereo" : n === 6 ? "5.1" : n === 8 ? "7.1" : `${n} ch`;
  const profile = (s.profile ?? "").toLowerCase();
  const atmos = `${s.title ?? ""} ${profile}`.toLowerCase().indexOf("atmos") >= 0 || profile.indexOf("joc") >= 0;
  const codecs: Record<string, string> = {
    eac3: atmos ? "Dolby Atmos" : "Dolby Digital Plus",
    ac3: "Dolby Digital",
    truehd: atmos ? "Dolby Atmos" : "Dolby TrueHD",
    dts: profile.indexOf("hd ma") >= 0 || profile.indexOf("dts-hd") >= 0 ? "DTS-HD MA" : "DTS",
    flac: "FLAC",
    opus: "Opus",
    aac: "AAC",
    mp3: "MP3",
  };
  const c = (s.codec ?? "").toLowerCase();
  return [ch, codecs[c] ?? c.toUpperCase()].filter(Boolean).join(" ");
}

/** A version's name in the version menu: its label, else "4K Dolby Vision", "1080p". */
export function versionName(v: Version, i: number): string {
  if (v.label) return v.label;
  const parts = [resolution(v.width ?? 0, v.height ?? 0), hdr(v.hdrFormat ?? "")].filter(Boolean);
  return parts.length ? parts.join(" ") : `Version ${i + 1}`;
}

/** "English 5.1 · Slovak subtitles": what will play, under the buttons. */
export function choiceLine(streams: Stream[], audioId: string, subtitleId: string): string {
  const audios = streams.filter((s) => s.kind === "audio");
  const a = audios.find((s) => s.id === audioId) ?? audios.find((s) => s.default) ?? audios[0];
  const sub = streams.find((s) => s.id === subtitleId);
  return [a ? trackLabel(a) : "", sub ? `${trackLabel(sub)} subtitles` : "No subtitles"].filter(Boolean).join("  ·  ");
}
