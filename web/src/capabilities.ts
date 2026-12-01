// What this browser can play, tested rather than guessed from the name. The
// server uses it to choose direct play, remux or transcode.

export type DeviceProfile = {
  name: string;
  containers: string[];
  video: Record<string, { profiles?: string[]; maxLevel?: number; maxBitDepth?: number; hdr?: string[] }>;
  audio: Record<string, { maxChannels?: number }>;
  hlsVideo: string[];
  hlsAudio: string[];
  audioTrackSwitch: boolean;
  textSubtitles: boolean;
  imageSubtitles: boolean;
};

function mse(type: string): boolean {
  const MS = window.MediaSource ?? (window as unknown as { ManagedMediaSource?: typeof MediaSource }).ManagedMediaSource;
  try {
    return !!MS && MS.isTypeSupported(type);
  } catch {
    return false;
  }
}

function element(type: string): boolean {
  return document.createElement("video").canPlayType(type) !== "";
}

/** Plays HLS without hls.js (Safari, iOS). */
export function nativeHLS(): boolean {
  return element("application/vnd.apple.mpegurl");
}

/** Use the browser's own HLS player: on Apple devices it is the best one,
 *  and iPhones have no Media Source. Elsewhere hls.js behaves the same in
 *  every browser, which native HLS in recent Chrome does not yet. */
export function preferNativeHLS(): boolean {
  if (!nativeHLS()) return false;
  if (!window.MediaSource) return true;
  return /^((?!chrome|chromium|android|edg).)*safari/i.test(navigator.userAgent);
}

let cached: DeviceProfile | null = null;

export function browserProfile(): DeviceProfile {
  if (cached) return cached;
  const both = (t: string) => mse(t) || element(t);
  const hdrScreen = window.matchMedia?.("(dynamic-range: high)").matches ?? false;
  const video: DeviceProfile["video"] = {
    h264: { profiles: ["Constrained Baseline", "Baseline", "Main", "High"], maxLevel: both('video/mp4; codecs="avc1.640033"') ? 51 : 41 },
  };
  const hdr = hdrScreen ? ["HDR10", "HLG"] : [];
  if (both('video/mp4; codecs="hvc1.1.6.L120.90"')) {
    const ten = both('video/mp4; codecs="hvc1.2.4.L153.B0"');
    video.hevc = { profiles: ten ? ["Main", "Main 10"] : ["Main"], maxLevel: 153, maxBitDepth: ten ? 10 : 8, hdr: ten ? hdr : [] };
  }
  if (both('video/mp4; codecs="av01.0.08M.08"')) {
    const ten = both('video/mp4; codecs="av01.0.08M.10"');
    video.av1 = { maxBitDepth: ten ? 10 : 8, hdr: ten ? hdr : [] };
  }
  if (both('video/mp4; codecs="vp09.00.10.08"') || element('video/webm; codecs="vp9"')) {
    const ten = both('video/mp4; codecs="vp09.02.10.10"');
    video.vp9 = { maxBitDepth: ten ? 10 : 8, hdr: ten ? hdr : [] };
  }
  const audio: DeviceProfile["audio"] = { aac: { maxChannels: 6 } };
  const tests: [string, string, number][] = [
    ["mp3", 'audio/mpeg', 2],
    ["opus", 'audio/mp4; codecs="opus"', 8],
    ["flac", 'audio/mp4; codecs="flac"', 8],
    ["ac3", 'audio/mp4; codecs="ac-3"', 6],
    ["eac3", 'audio/mp4; codecs="ec-3"', 8],
  ];
  for (const [codec, type, ch] of tests) if (both(type)) audio[codec] = { maxChannels: ch };
  if (element('audio/webm; codecs="vorbis"')) audio.vorbis = { maxChannels: 8 };

  const containers = ["mp4"];
  if (element("video/webm")) containers.push("webm");
  // In HLS, what Media Source (or Safari's own player) accepts inside fMP4.
  const native = nativeHLS() && !window.MediaSource;
  const hlsVideo = Object.keys(video).filter((c) => c !== "vp9" || native === false);
  const hlsAudio = Object.keys(audio).filter((c) => c !== "vorbis" && c !== "mp3");
  cached = {
    name: "Browser",
    containers,
    video,
    audio,
    hlsVideo,
    hlsAudio,
    audioTrackSwitch: false,
    textSubtitles: true,
    imageSubtitles: false,
  };
  return cached;
}
