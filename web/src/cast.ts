// Casting to a Chromecast with Google's Cast framework and its Default Media
// Receiver. The script is Google's: it is loaded only when an admin turned
// casting on, and only works on https:// or localhost pages in Chrome.

/* eslint-disable @typescript-eslint/no-explicit-any */
declare global {
  interface Window {
    __onGCastApiAvailable?: (available: boolean) => void;
    cast?: any;
    chrome?: any;
  }
}

import { t } from "./i18n";

const SDK = "https://www.gstatic.com/cv/js/sender/v1/cast_sender.js?loadCastFramework=1";

let loading: Promise<boolean> | null = null;

/** Loads the Cast framework once; true when casting is possible here. */
export function loadCast(): Promise<boolean> {
  if (loading) return loading;
  loading = new Promise((resolve) => {
    if (!window.isSecureContext || !/Chrome\//.test(navigator.userAgent)) {
      resolve(false);
      return;
    }
    window.__onGCastApiAvailable = (available) => {
      if (!available || !window.cast?.framework) {
        resolve(false);
        return;
      }
      const chrome = window.chrome;
      window.cast.framework.CastContext.getInstance().setOptions({
        receiverApplicationId: chrome.cast.media.DEFAULT_MEDIA_RECEIVER_APP_ID,
        autoJoinPolicy: chrome.cast.AutoJoinPolicy.ORIGIN_SCOPED,
      });
      resolve(true);
    };
    const s = document.createElement("script");
    s.src = SDK;
    s.async = true;
    s.onerror = () => resolve(false);
    document.head.appendChild(s);
  });
  return loading;
}

export type CastStart = {
  playId: string;
  sessionId?: string;
  url: string;
  contentType: string;
  subtitleUrl?: string;
  durationMs: number;
};

/** Asks the user for a Chromecast; resolves to its name, or "" if none was picked. */
export async function pickDevice(): Promise<string> {
  const ctx = window.cast.framework.CastContext.getInstance();
  try {
    await ctx.requestSession();
  } catch {
    return "";
  }
  return ctx.getCurrentSession()?.getCastDevice()?.friendlyName ?? "Chromecast";
}

/** Loads a started cast on the current Chromecast. */
export async function loadMedia(base: string, s: CastStart, title: string, startSec: number): Promise<void> {
  const chrome = window.chrome;
  const session = window.cast.framework.CastContext.getInstance().getCurrentSession();
  if (!session) throw new Error(t("No Chromecast is connected."));
  const media = new chrome.cast.media.MediaInfo(base + s.url, s.contentType);
  media.streamType = chrome.cast.media.StreamType.BUFFERED;
  media.metadata = new chrome.cast.media.GenericMediaMetadata();
  media.metadata.title = title;
  const req = new chrome.cast.media.LoadRequest(media);
  if (s.subtitleUrl) {
    const track = new chrome.cast.media.Track(1, chrome.cast.media.TrackType.TEXT);
    track.trackContentId = base + s.subtitleUrl;
    track.trackContentType = "text/vtt";
    track.subtype = chrome.cast.media.TextTrackType.SUBTITLES;
    track.name = t("Subtitles");
    media.tracks = [track];
    req.activeTrackIds = [1];
  }
  req.currentTime = startSec;
  req.autoplay = true;
  await session.loadMedia(req);
}

/** The remote player: its state, and controls. */
export function remote() {
  const fw = window.cast.framework;
  const player = new fw.RemotePlayer();
  const controller = new fw.RemotePlayerController(player);
  return {
    player,
    controller,
    onChange(fn: () => void) {
      controller.addEventListener(fw.RemotePlayerEventType.ANY_CHANGE, fn);
      return () => controller.removeEventListener(fw.RemotePlayerEventType.ANY_CHANGE, fn);
    },
    playOrPause: () => controller.playOrPause(),
    seek(sec: number) {
      player.currentTime = sec;
      controller.seek();
    },
    stop() {
      fw.CastContext.getInstance().endCurrentSession(true);
    },
  };
}
