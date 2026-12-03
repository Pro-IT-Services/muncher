// Stands in for hls.js in the TV build (see vite.config.ts): the TV plays HLS with AVPlay.
export default class Hls {
  static isSupported() {
    return false;
  }
  static Events = { ERROR: "hlsError" } as const;
}
