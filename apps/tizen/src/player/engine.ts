import Hls from "hls.js";
import { onTv } from "../platform";

/** What the player screen needs from a video player. Times are milliseconds. */
export interface Engine {
  start(url: string, hls: boolean, startMs: number): Promise<void>;
  play(): void;
  pause(): void;
  seek(ms: number): void;
  time(): number;
  duration(): number;
  playing(): boolean;
  /** Whether it is waiting for data (buffering). */
  waiting(): boolean;
  /** The speed it measured while loading, bits per second; 0 when it doesn't know. */
  measuredBps(): number;
  /**
   * Turns on a subtitle track inside the file (the TV's player sends its text): the nth
   * subtitle track in the file's order, checked against its language.
   */
  selectEmbeddedText(language: string | undefined, nth: number): boolean;
  stop(): void;
  onEnded: () => void;
  onError: (message: string) => void;
  /** Subtitle text from inside the file and how long it shows. */
  onText: (text: string, durationMs: number) => void;
}

/* eslint-disable @typescript-eslint/no-explicit-any */

/**
 * Samsung's AVPlay: the TV's own player, with its hardware decoders and HDR. It cannot send an
 * Authorization header, so the sign-in goes as the session cookie the server also accepts.
 */
export class AvPlayEngine implements Engine {
  private av = (window as any).webapis.avplay;
  private now = 0;
  private isPlaying = false;
  private buffering = false;
  onEnded = () => {};
  onError = (_: string) => {};
  onText = (_: string, __: number) => {};

  constructor(private token: string) {}

  start(url: string, _hls: boolean, startMs: number): Promise<void> {
    this.stop();
    return new Promise((resolve, reject) => {
      try {
        this.av.open(url);
        this.av.setStreamingProperty("COOKIE", `muncher_session=${this.token}`);
        this.av.setDisplayRect(0, 0, 1920, 1080);
        this.av.setListener({
          oncurrentplaytime: (ms: number) => { this.now = ms; },
          onstreamcompleted: () => { this.isPlaying = false; this.onEnded(); },
          onerror: (e: unknown) => { this.isPlaying = false; this.onError(String(e)); },
          onsubtitlechange: (durationMs: number, text: string) => this.onText(String(text ?? ""), Number(durationMs) || 0),
          onbufferingstart: () => { this.buffering = true; },
          onbufferingprogress: () => {},
          onbufferingcomplete: () => { this.buffering = false; },
          onevent: () => {},
        });
        this.av.prepareAsync(
          () => {
            const go = () => { this.av.play(); this.isPlaying = true; resolve(); };
            if (startMs > 0) this.av.seekTo(Math.floor(startMs), go, go);
            else go();
          },
          (e: unknown) => reject(new Error(String(e))),
        );
      } catch (e) {
        reject(e instanceof Error ? e : new Error(String(e)));
      }
    });
  }
  play() { try { this.av.play(); this.isPlaying = true; } catch { /* not ready */ } }
  pause() { try { this.av.pause(); this.isPlaying = false; } catch { /* not ready */ } }
  seek(ms: number) { try { this.av.seekTo(Math.max(0, Math.floor(ms)), () => {}, () => {}); this.now = ms; } catch { /* not ready */ } }
  time() { return this.now; }
  duration() { try { return Number(this.av.getDuration()) || 0; } catch { return 0; } }
  playing() { return this.isPlaying; }
  waiting() { return this.isPlaying && this.buffering; }
  measuredBps() {
    try { return Number(this.av.getStreamingProperty("CURRENT_BANDWIDTH")) || 0; } catch { return 0; }
  }
  selectEmbeddedText(language: string | undefined, nth: number): boolean {
    try {
      const tracks = (this.av.getTotalTrackInfo() as any[]).filter((t) => t.type === "TEXT");
      const info = (t: any) => { try { return JSON.parse(t.extra_info); } catch { return {}; } };
      const lang = (language ?? "").slice(0, 2).toLowerCase();
      const sameLang = (t: any) => !lang || String(info(t).track_lang ?? "").toLowerCase().startsWith(lang);
      // The server lists the file's subtitle tracks in the file's order, as the TV does.
      const pick = tracks[nth] && sameLang(tracks[nth]) ? tracks[nth] : tracks.find(sameLang);
      if (!pick) return false;
      this.av.setSelectTrack("TEXT", pick.index);
      this.av.setSilentSubtitle(false);
      return true;
    } catch {
      return false;
    }
  }
  stop() {
    try { this.av.stop(); } catch { /* idle */ }
    try { this.av.close(); } catch { /* idle */ }
    this.isPlaying = false;
    this.buffering = false;
    this.now = 0;
  }
}

/** A browser's own video element (and hls.js for HLS), for development and as a fallback. */
export class Html5Engine implements Engine {
  private hls: Hls | null = null;
  private stalled = false;
  onEnded = () => {};
  onError = (_: string) => {};
  onText = (_: string, __: number) => {};

  constructor(private video: HTMLVideoElement, private token: string) {
    video.onended = () => this.onEnded();
    video.onerror = () => this.onError(video.error?.message || "The video could not be played.");
    video.onwaiting = () => { this.stalled = true; };
    video.onplaying = () => { this.stalled = false; };
  }

  start(url: string, hls: boolean, startMs: number): Promise<void> {
    this.stop();
    const v = this.video;
    if (hls && Hls.isSupported()) {
      const token = this.token;
      this.hls = new Hls({ startPosition: startMs / 1000, xhrSetup: (xhr) => xhr.setRequestHeader("Authorization", `Bearer ${token}`) });
      this.hls.on(Hls.Events.ERROR, (_e, d) => { if (d.fatal) this.onError(d.details); });
      this.hls.loadSource(url);
      this.hls.attachMedia(v);
    } else {
      // A video element sends no headers; in development the session cookie stands in.
      document.cookie = `muncher_session=${this.token}; path=/; SameSite=Strict`;
      v.src = url;
      v.currentTime = startMs / 1000;
    }
    return v.play().catch(() => {});
  }
  play() { void this.video.play().catch(() => {}); }
  pause() { this.video.pause(); }
  seek(ms: number) { this.video.currentTime = Math.max(0, ms / 1000); }
  time() { return this.video.currentTime * 1000; }
  duration() { return Number.isFinite(this.video.duration) ? this.video.duration * 1000 : 0; }
  playing() { return !this.video.paused && !this.video.ended; }
  waiting() { return this.stalled && !this.video.paused; }
  measuredBps() { return this.hls?.bandwidthEstimate ?? 0; }
  selectEmbeddedText() { return false; }
  stop() {
    this.hls?.destroy();
    this.hls = null;
    this.video.removeAttribute("src");
    this.video.load();
  }
}

export const usesAvPlay = onTv && !!(window as any).webapis?.avplay;

// ── WebVTT ──────────────────────────────────────────────────────────────

export type Cue = { start: number; end: number; text: string };

function ms(t: string): number {
  const p = t.trim().split(":");
  const sec = parseFloat(p.pop()!.replace(",", "."));
  const min = p.length ? parseInt(p.pop()!, 10) : 0;
  const h = p.length ? parseInt(p.pop()!, 10) : 0;
  return ((h * 60 + min) * 60 + sec) * 1000;
}

/** The cues of a WebVTT file, tags removed, in order. */
export function parseVtt(text: string): Cue[] {
  const cues: Cue[] = [];
  for (const block of text.replace(/\r/g, "").split(/\n\n+/)) {
    const lines = block.split("\n");
    const i = lines.findIndex((l) => l.indexOf("-->") >= 0);
    if (i < 0) continue;
    const [a, b] = lines[i].split("-->");
    const body = lines.slice(i + 1).join("\n").replace(/<[^>]+>/g, "").replace(/&amp;/g, "&").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&nbsp;/g, " ");
    if (body.trim()) cues.push({ start: ms(a), end: ms(b.trim().split(/\s+/)[0]), text: body });
  }
  return cues.sort((x, y) => x.start - y.start);
}

export function cueAt(cues: Cue[], t: number): string {
  return cues.filter((c) => c.start <= t && t < c.end).map((c) => c.text).join("\n");
}
