import type { DeviceInfo, DeviceProfile } from "./api";

// What the Samsung TV offers (the tizen and webapis objects exist only on the TV), with
// stand-ins so the same app runs in a desktop browser during development.

/* eslint-disable @typescript-eslint/no-explicit-any */
declare global {
  interface Window {
    tizen?: any;
    webapis?: any;
  }
}

export const onTv = typeof window !== "undefined" && !!window.tizen && !!window.webapis;

/**
 * A server address built into a test build (VITE_MUNCHER_SERVER, usually in .env.local), filled
 * in on the TV's sign-in screen so a fresh install needs no typing. Empty in a normal build.
 */
export const builtInServer: string = ((import.meta.env.VITE_MUNCHER_SERVER as string | undefined) ?? "").trim();

/** Remote keys by key code: Samsung's own codes plus the browser's for development. */
export const Keys = {
  left: 37,
  up: 38,
  right: 39,
  down: 40,
  enter: 13,
  back: 10009,
  escape: 27,
  backspace: 8,
  playPause: 10252,
  play: 415,
  pause: 19,
  stop: 413,
  fastForward: 417,
  rewind: 412,
};

/** Media keys reach an app only once it asks for them. */
export function registerKeys() {
  if (!onTv) return;
  try {
    window.tizen.tvinputdevice.registerKeyBatch(["MediaPlayPause", "MediaPlay", "MediaPause", "MediaStop", "MediaFastForward", "MediaRewind"]);
  } catch {
    // older firmware: the keys stay with the system
  }
}

export function exitApp() {
  if (onTv) {
    try {
      window.tizen.application.getCurrentApplication().exit();
      return;
    } catch {
      // fall through
    }
  }
  window.history.back();
}

/** The Tizen version as a number (5, 5.5, 6, …); 0 in a browser. */
export function tizenVersion(): number {
  if (!onTv) return 0;
  try {
    const v = String(window.tizen.systeminfo.getCapability("http://tizen.org/feature/platform.version"));
    return parseFloat(v) || 0;
  } catch {
    return 0;
  }
}

function productInfo<T>(call: () => T, fallback: T): T {
  try {
    return call();
  } catch {
    return fallback;
  }
}

/**
 * What this TV plays, for the server's playback decision. Samsung TVs decode HEVC and 10-bit
 * video, Dolby Digital and Dolby Digital Plus themselves; they have no Dolby Vision (Samsung uses
 * HDR10+), and DTS and TrueHD are left to the server. In a browser the server's built-in
 * profile for Chrome is used instead (see profileName()).
 */
export function deviceProfile(): DeviceProfile {
  const uhd = productInfo(() => !!window.webapis.productinfo.isUdPanelSupported(), true);
  const hdr = productInfo(() => !!window.webapis.avinfo.isHdrTvSupport(), false);
  const version = tizenVersion();
  const width = uhd ? 3840 : 1920;
  const height = uhd ? 2160 : 1080;
  const video: DeviceProfile["video"] = {
    h264: { maxLevel: 51, maxBitDepth: 8, maxWidth: width, maxHeight: height },
    hevc: { profiles: ["Main", "Main 10"], maxLevel: uhd ? 153 : 123, maxBitDepth: 10, hdr: hdr ? ["HDR10", "HLG"] : undefined, maxWidth: width, maxHeight: height },
    vp9: { maxBitDepth: 10, maxWidth: width, maxHeight: height },
    mpeg2video: {},
    mpeg4: { maxWidth: 1920, maxHeight: 1080 },
  };
  // AV1 decoding arrived with the 2020 models (Tizen 5.5).
  if (version >= 5.5) video.av1 = { maxBitDepth: 10, maxWidth: width, maxHeight: height };
  return {
    name: "Muncher for Samsung TV",
    containers: ["mp4", "mkv", "ts", "mov", "webm", "avi"],
    video,
    audio: {
      aac: { maxChannels: 6 },
      ac3: { maxChannels: 6 },
      eac3: { maxChannels: 8 },
      mp3: {},
      flac: { maxChannels: 2 },
      opus: { maxChannels: 2 },
      vorbis: { maxChannels: 2 },
    },
    hlsVideo: ["h264", "hevc"],
    hlsAudio: ["aac", "ac3", "eac3"],
    audioTrackSwitch: true,
    textSubtitles: true,
    imageSubtitles: false,
  };
}

/** Outside the TV the server's own browser profile fits the desktop browser better. */
export function profileFor(): { profile?: DeviceProfile; profileName?: string } {
  return onTv ? { profile: deviceProfile() } : { profileName: "chrome" };
}

// ── the saved sign-in ───────────────────────────────────────────────────

export type Session = { server: string; token: string; displayName: string };

const KEY = "muncher.session";
const DEVICE = "muncher.device";
const LAST_SERVER = "muncher.server";

export function loadSession(): Session | null {
  try {
    const s = JSON.parse(localStorage.getItem(KEY) ?? "null");
    return s && s.server && s.token ? (s as Session) : null;
  } catch {
    return null;
  }
}

export function saveSession(s: Session) {
  localStorage.setItem(KEY, JSON.stringify(s));
  localStorage.setItem(LAST_SERVER, s.server);
}

export function clearSession() {
  localStorage.removeItem(KEY);
}

export function lastServer(): string {
  return localStorage.getItem(LAST_SERVER) ?? "";
}

export function deviceInfo(): DeviceInfo {
  let id = localStorage.getItem(DEVICE);
  if (!id) {
    id = "tizen-" + Math.random().toString(36).slice(2) + Date.now().toString(36);
    localStorage.setItem(DEVICE, id);
  }
  const model = onTv ? productInfo(() => String(window.webapis.productinfo.getRealModel()), "Samsung TV") : "Browser";
  const version = productInfo(() => String(window.tizen.application.getAppInfo().version), "0.1.0");
  return { id, name: onTv ? `Samsung ${model}` : "Muncher TV (browser)", client: "Muncher for Samsung TV", version, platform: "tizen" };
}
