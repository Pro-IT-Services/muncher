import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { api } from "../api";
import { copyText } from "../clipboard";
import { useLiveEvent } from "../events";
import { t } from "../i18n";

export type TogetherState = {
  id: string;
  itemId: string;
  playing: boolean;
  positionMs: number;
  at: number;
  serverTime: number;
  waiting: boolean;
  members: { id: string; name: string; buffering: boolean }[];
};

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

// How far apart players may drift before one is moved, and how long our
// own changes are not reported back (they would echo round the group).
const MAX_DRIFT_MS = 1500;
const QUIET_MS = 900;

/** Watching together: keeps this player in step with the group. */
export function useTogether(o: {
  itemId: string;
  initialGroup: string;
  videoRef: RefObject<HTMLVideoElement | null>;
  position: () => number;
  seekTo: (ms: number) => void;
  ready: boolean;
}) {
  const [group, setGroup] = useState<TogetherState | null>(null);
  const [error, setError] = useState("");
  const member = useRef("");
  const groupId = useRef("");
  const offset = useRef(0); // server clock minus ours
  const quietUntil = useRef(0);
  const latest = useRef<TogetherState | null>(null);
  const opts = useRef(o);
  opts.current = o;

  const apply = useCallback((st: TogetherState) => {
    latest.current = st;
    setGroup(st);
    const v = opts.current.videoRef.current;
    if (!v || v.readyState < 1) return; // applied once the video has loaded
    const serverNow = Date.now() + offset.current;
    const target = st.positionMs + (st.playing ? serverNow - st.at : 0);
    quietUntil.current = Date.now() + QUIET_MS;
    if (Math.abs(opts.current.position() - target) > MAX_DRIFT_MS) opts.current.seekTo(target);
    if (st.playing && v.paused) void v.play().catch(() => undefined);
    if (!st.playing && !v.paused) v.pause();
  }, []);

  const joined = useCallback(
    (r: { memberId: string; group: TogetherState }) => {
      member.current = r.memberId;
      groupId.current = r.group.id;
      offset.current = r.group.serverTime - Date.now();
      const url = new URL(window.location.href);
      url.searchParams.set("together", r.group.id);
      url.searchParams.delete("t");
      window.history.replaceState(null, "", url.pathname + url.search);
      apply(r.group);
    },
    [apply],
  );

  const send = useCallback((action: string) => {
    if (!member.current) return;
    void api
      .post<TogetherState>(`/api/v1/together/${groupId.current}/command`, {
        memberId: member.current,
        action,
        positionMs: Math.max(0, Math.round(opts.current.position())),
      })
      .then((st) => {
        offset.current = st.serverTime - Date.now();
      })
      .catch((e) => setError(message(e)));
  }, []);

  // Joining from a link.
  useEffect(() => {
    if (!o.ready || !o.initialGroup || member.current) return;
    quietUntil.current = Date.now() + 3000;
    api
      .post<{ memberId: string; group: TogetherState }>(`/api/v1/together/${o.initialGroup}/join`)
      .then(joined)
      .catch((e) => setError(message(e)));
  }, [o.ready, o.initialGroup, joined]);

  // Changes from the others.
  useLiveEvent<TogetherState>("together", (st) => {
    if (st.id === groupId.current) apply(st);
  });

  // Our own play, pause and seeks; loading holds the group.
  useEffect(() => {
    const v = o.videoRef.current;
    if (!v || !o.ready) return;
    const mine = () => member.current !== "" && Date.now() > quietUntil.current;
    const onPlay = () => mine() && send("play");
    const onPause = () => mine() && !v.ended && send("pause");
    const onSeeked = () => mine() && send("seek");
    let loading = false;
    const onWaiting = () => {
      if (member.current && !loading) {
        loading = true;
        send("buffering");
      }
    };
    const onPlaying = () => {
      if (loading) {
        loading = false;
        send("ready");
      }
    };
    const onLoaded = () => latest.current && apply(latest.current);
    v.addEventListener("play", onPlay);
    v.addEventListener("pause", onPause);
    v.addEventListener("seeked", onSeeked);
    v.addEventListener("waiting", onWaiting);
    v.addEventListener("playing", onPlaying);
    v.addEventListener("canplay", onPlaying);
    v.addEventListener("loadedmetadata", onLoaded);
    return () => {
      v.removeEventListener("play", onPlay);
      v.removeEventListener("pause", onPause);
      v.removeEventListener("seeked", onSeeked);
      v.removeEventListener("waiting", onWaiting);
      v.removeEventListener("playing", onPlaying);
      v.removeEventListener("canplay", onPlaying);
      v.removeEventListener("loadedmetadata", onLoaded);
    };
  }, [o.videoRef, o.ready, send, apply]);

  // Still here; and leaving with the page.
  useEffect(() => {
    const beat = window.setInterval(() => send("heartbeat"), 15_000);
    const leave = () => {
      if (!member.current) return;
      const body = new Blob([JSON.stringify({ memberId: member.current })], { type: "application/json" });
      navigator.sendBeacon?.(`/api/v1/together/${groupId.current}/leave`, body);
      member.current = "";
    };
    window.addEventListener("pagehide", leave);
    return () => {
      window.clearInterval(beat);
      window.removeEventListener("pagehide", leave);
      leave();
    };
  }, [send]);

  const start = useCallback(async () => {
    setError("");
    try {
      joined(
        await api.post<{ memberId: string; group: TogetherState }>("/api/v1/together", {
          itemId: opts.current.itemId,
          positionMs: Math.round(opts.current.position()),
        }),
      );
      // Start where we are, playing or not.
      const v = opts.current.videoRef.current;
      if (v && !v.paused) send("play");
    } catch (e) {
      setError(message(e));
    }
  }, [joined, send]);

  const leave = useCallback(() => {
    if (!member.current) return;
    void api.post(`/api/v1/together/${groupId.current}/leave`, { memberId: member.current }).catch(() => undefined);
    member.current = "";
    groupId.current = "";
    setGroup(null);
    const url = new URL(window.location.href);
    url.searchParams.delete("together");
    window.history.replaceState(null, "", url.pathname + url.search);
  }, []);

  return { group, error, start, leave, memberId: member.current };
}

/** Who is watching, the link to invite others, and a way out. */
export function TogetherBar({ group, memberId, onLeave }: { group: TogetherState; memberId: string; onLeave: () => void }) {
  const [copied, setCopied] = useState(false);
  const [manual, setManual] = useState(false); // copying failed: the link is shown to copy by hand
  const link = `${window.location.origin}/play/${group.itemId}?together=${group.id}`;
  const loading = group.members.filter((m) => m.buffering && m.id !== memberId).map((m) => m.name);
  return (
    <div className="together-bar" role="status">
      <span>
        {t("Together: {names}", {
          names: group.members.map((m) => (m.id === memberId ? t("{name} (you)", { name: m.name }) : m.name)).join(", "),
        })}
      </span>
      {group.waiting && loading.length > 0 && <span className="muted small">{t("Waiting for {names}…", { names: loading.join(", ") })}</span>}
      {manual ? (
        <input
          className="together-link"
          readOnly
          value={link}
          aria-label={t("Invite link")}
          autoFocus
          onFocus={(e) => e.target.select()}
        />
      ) : (
        <button
          className="small"
          onClick={() => {
            void copyText(link).then((ok) => (ok ? setCopied(true) : setManual(true)));
          }}
          title={link}
        >
          {copied ? t("Link copied") : t("Copy invite link")}
        </button>
      )}
      <button className="small" onClick={onLeave}>
        {t("Leave")}
      </button>
    </div>
  );
}
