import { useCallback, useEffect, useRef, useState, type FocusEvent, type ReactNode } from "react";
import type { Card, Credit, ItemDetail, MissingEpisodes, Prefs, Stream, Version } from "../api";
import { PlayIcon, useApp, useData, useRestoreFocus } from "../app";
import { badges, choiceLine, credits, endsAt, meta, scores, streamsOf, versionName } from "../details";
import { clock, day, defaultTracks, duration, progress, timeLeft, trackLabel } from "../format";
import { useImage } from "../images";
import { restoreFocus, useKeys } from "../nav";
import { preloadSummaries, useSummary } from "../summaries";
import { Keys } from "../platform";

// A title's page: its logo or name, tagline, facts, scores and quality; what will play (and a
// panel to choose the version, audio and subtitles first); Watched, Favourite, the watchlist
// and thumbs up or down; then the people behind it and the cast. A show's page lists its
// seasons and episodes in between, and the episodes the library lacks when the person asked.

/** A movie's or episode's page, or a show's seasons and episodes. */
export function ItemScreen({ id }: { id: string }) {
  const { api } = useApp();
  const { data: item, error } = useData<ItemDetail>(`item/${id}`, () => api.item(id));
  if (error) return <p className="body error" style={{ position: "absolute", left: 136, top: 120 }}>Can't load this title: {error}</p>;
  if (!item) return null;
  return item.kind === "show" || item.kind === "season" ? <ShowPage show={item} /> : <PlayablePage item={item} />;
}

type Picked = { versionId?: string; audio?: string; subtitle?: string };

function PlayablePage({ item }: { item: ItemDetail }) {
  const { api, go } = useApp();
  const { data: prefs } = useData<Prefs | null>("prefs", () => api.prefs().catch(() => null));
  const [position, setPosition] = useState(item.userData?.positionMs ?? 0);
  const [picked, setPicked] = useState<Picked>({});
  const [panel, setPanel] = useState(false);
  const versions = item.versions ?? [];
  const version = versions.find((v) => v.id === picked.versionId) ?? versions[0];
  const streams = streamsOf(version);
  const fallback = defaultTracks(streams, prefs ?? null);
  const audio = picked.audio ?? fallback.audio;
  const subtitle = picked.subtitle ?? fallback.subtitle;
  const hasChoices = versions.length > 1 || streams.some((s) => s.kind === "audio" || s.kind === "subtitle");
  const play = (startMs: number) => go({ name: "play", id: item.id, startMs, versionId: version?.id, audio, subtitle });
  useRestoreFocus(true);

  return (
    <TitleLayout
      item={item}
      overlay={
        panel && (
          <ChoicePanel
            versions={versions}
            version={version}
            streams={streams}
            audio={audio}
            subtitle={subtitle}
            onVersion={(v) => setPicked({ versionId: v.id })}
            onAudio={(id) => setPicked({ ...picked, versionId: version?.id, audio: id })}
            onSubtitle={(id) => setPicked({ ...picked, versionId: version?.id, subtitle: id })}
            onClose={() => setPanel(false)}
          />
        )
      }
    >
      <Header item={item} version={version} ends={endsAt({ ...item, userData: { ...item.userData, positionMs: position } })} />
      <div className="actions" data-group="actions">
        {position > 0 ? (
          <>
            <div className="btn large" data-focus="" data-default="" data-key="resume" tabIndex={-1} onClick={() => play(position)}>
              <PlayIcon />
              Resume from {clock(position)}
            </div>
            <div className="btn large" data-focus="" data-key="start" tabIndex={-1} onClick={() => play(0)}>
              Play from start
            </div>
          </>
        ) : (
          <div className="btn large" data-focus="" data-default="" data-key="play" tabIndex={-1} onClick={() => play(0)}>
            <PlayIcon />
            Play
          </div>
        )}
        {hasChoices && <IconButton k="tracks" icon="tracks" hint={versions.length > 1 ? "Version, audio and subtitles" : "Audio and subtitles"} onClick={() => setPanel(true)} />}
        <WatchedButton item={item} onChange={(played) => played && setPosition(0)} />
        <FavouriteButton item={item} />
        {item.kind === "movie" && <WatchlistButton item={item} />}
        {(item.kind === "movie" || item.kind === "episode") && <Thumbs item={item} />}
      </div>
      {streams.length > 0 && (
        <p className="choice">
          {versions.length > 1 && version ? `${versionName(version, versions.indexOf(version))}  ·  ` : ""}
          {choiceLine(streams, audio, subtitle)}
        </p>
      )}
      <More item={item} />
    </TitleLayout>
  );
}

/** A season tab for a season the library has none of, only missing episodes. */
const MISSING_SEASON = "missing-season-";

function ShowPage({ show }: { show: ItemDetail }) {
  const { api, go } = useApp();
  const { data: prefs } = useData<Prefs | null>("prefs", () => api.prefs().catch(() => null));
  // Aired episodes the library lacks, when the person switched that on.
  const [missing, setMissing] = useState<MissingEpisodes | null>(null);
  const wantMissing = !!prefs?.showMissingEpisodes;
  useEffect(() => {
    if (!wantMissing) return;
    let live = true;
    api.missingEpisodes(show.id).then(
      (m) => live && setMissing(m),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [api, show.id, wantMissing]);
  const missingSeasons = wantMissing && missing?.enabled ? missing.seasons ?? [] : [];
  const inLibrary = (show.children ?? []).filter((c) => c.kind === "season");
  // Seasons only the missing list knows get a tab of their own, in order.
  const seasons =
    show.kind === "show"
      ? inLibrary.concat(
          missingSeasons
            .filter((m) => (m.episodes ?? []).length > 0 && !inLibrary.some((s) => s.indexNumber === m.season))
            .map((m): Card => ({ id: MISSING_SEASON + m.season, kind: "season", indexNumber: m.season, title: `Season ${m.season}` })),
        )
      : inLibrary;
  if (seasons.length > inLibrary.length) seasons.sort((a, b) => (a.indexNumber ?? 0) - (b.indexNumber ?? 0));
  const startSeason = seasons.find((s) => show.nextUp && s.indexNumber === show.nextUp.parentIndexNumber) ?? seasons[0];
  const [season, setSeason] = useState<Card | undefined>(startSeason);
  const { data: loaded } = useData<Card[]>(season ? `children/${season.id}` : `children/${show.id}`, () =>
    season
      ? season.id.indexOf(MISSING_SEASON) === 0
        ? Promise.resolve([])
        : api.children(season.id)
      : Promise.resolve((show.children ?? []).filter((c) => c.kind === "episode")),
  );
  const episodes = loaded ?? [];
  // A show's page lists the chosen season's missing episodes; a season's page (or a show
  // without seasons) all it was given.
  const missingHere =
    season && show.kind === "show"
      ? missingSeasons.filter((m) => m.season === season.indexNumber)
      : missingSeasons;
  // All the season's episode stories in one call.
  useEffect(() => {
    preloadSummaries(api, episodes.map((e) => e.id));
  }, [api, episodes]);
  useRestoreFocus(true);
  const next = show.nextUp;

  return (
    <TitleLayout item={show}>
      <Header item={show} />
      <div className="actions" data-group="actions">
        {next && (
          <div className="btn large" data-focus="" data-default="" data-key="nextup" tabIndex={-1} onClick={() => go({ name: "play", id: next.id, startMs: next.positionMs ?? 0 })}>
            <PlayIcon />
            {next.positionMs ? "Resume" : "Play"} S{next.parentIndexNumber} E{next.indexNumber}
          </div>
        )}
        <WatchedButton item={show} />
        <FavouriteButton item={show} isDefault={!next} />
        {show.kind === "show" && <WatchlistButton item={show} />}
        {show.kind === "show" && <Thumbs item={show} />}
      </div>
      {next && (
        <p className="choice">
          Next: {next.title}
          {timeLeft(next) ? `  ·  ${timeLeft(next)}` : next.runtimeMs ? `  ·  ${duration(next.runtimeMs)}` : ""}
        </p>
      )}
      <div className="lower-part">
        {seasons.length > 1 && (
          <div className="tabs" data-scroll-x="" data-group="seasons">
            {seasons.map((s) => (
              <div
                key={s.id}
                className={`tab${s.id === season?.id ? " current" : ""}`}
                data-focus=""
                data-key={`season-${s.id}`}
                data-default={s.id === season?.id ? "" : undefined}
                tabIndex={-1}
                onFocus={() => setSeason(s)}
                onClick={() => setSeason(s)}
              >
                <span className={s.id.indexOf(MISSING_SEASON) === 0 ? "missing" : undefined}>{s.title || `Season ${s.indexNumber}`}</span>
                {s.played && <span className="tick">✓</span>}
              </div>
            ))}
          </div>
        )}
        {seasons.length === 1 && <h2 className="section-heading">{seasons[0].title || "Season 1"}</h2>}
        <div className="eplist" data-group="episodes">
          {episodes.map((ep) => (
            <Episode key={ep.id} ep={ep} show={show} onPlay={() => go({ name: "play", id: ep.id, startMs: ep.positionMs ?? 0 })} />
          ))}
          {missingHere.map((m) =>
            (m.episodes ?? []).map((e) => <MissingEpisode key={`${m.season}-${e.number}`} season={m.season} ep={e} />),
          )}
        </div>
        {wantMissing && missing?.unavailable && <p className="caption missing-note">Missing episodes could not be checked</p>}
      </div>
      <More item={show} />
    </TitleLayout>
  );
}

/**
 * The page's frame: the backdrop stays put while the text scrolls up; going below the first
 * screen darkens the picture so the lists read well.
 */
function TitleLayout({ item, overlay, children }: { item: ItemDetail; overlay?: ReactNode; children: ReactNode }) {
  const { api } = useApp();
  const img = useImage(api.imageUrl(item.backdropId ?? item.stillId), api.token);
  const scroller = useRef<HTMLDivElement>(null);
  const [lower, setLower] = useState(false);
  const onFocus = (e: FocusEvent) => {
    const inTop = !!(e.target as HTMLElement).closest("[data-group=actions]");
    // Back at the buttons: show the top of the page again.
    if (inTop && scroller.current) scroller.current.scrollTop = 0;
    setLower(!inTop);
  };
  return (
    <div className={`page${lower ? " lower" : ""}`} data-main="">
      {img && <div className="backdrop" style={{ backgroundImage: `url("${img}")` }} />}
      <div className="shade" />
      <div className="dim" />
      <div className="detail" ref={scroller} data-scroll-y="150" onFocus={onFocus}>
        <div className="head">{children}</div>
      </div>
      {overlay}
    </div>
  );
}

/** Logo (or name), tagline, facts, scores, picture and sound, and the story. */
function Header({ item, version, ends }: { item: ItemDetail; version?: Version; ends?: string | null }) {
  const { api } = useApp();
  const logo = useImage(api.imageUrl(item.logoId), api.token);
  const facts = meta(item);
  const sc = scores(item);
  const bd = badges(version);
  const isEpisode = item.kind === "episode";
  return (
    <>
      {logo && !isEpisode ? <img className="logo-art" src={logo} alt={item.title} /> : !item.logoId || isEpisode ? <h1 className="title page-title">{item.title}</h1> : <div className="logo-space" />}
      {!logo && item.originalTitle && item.originalTitle !== item.title && <p className="orig">{item.originalTitle}</p>}
      {item.tagline && <p className="tagline">{item.tagline}</p>}
      <div className="meta">
        {facts.map((t) => <span key={t}>{t}</span>)}
        {ends && <span className="ends">{ends}</span>}
      </div>
      {(sc.length > 0 || bd.length > 0) && (
        <div className="facts">
          {sc.map((s) => (
            <span key={s.source} className="score">
              <b>{s.source}</b>
              {s.value}
            </span>
          ))}
          {bd.map((b) => <span key={b} className="badge">{b}</span>)}
        </div>
      )}
      {item.overview && <p className="overview">{item.overview}</p>}
    </>
  );
}

const thumb = "M7 11v9H4.5a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1zM7 11l3.6-7.2A2 2 0 0 1 14 5v4.5h5a2 2 0 0 1 2 2.3l-1.2 6.5A2 2 0 0 1 17.8 20H7";
const iconPaths: Record<string, string> = {
  tracks: "M4 5h16a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H9l-5 4V6a1 1 0 0 1 1-1zM8 10h3M13 10h3M8 13h8",
  check: "M5 12.5l4.5 4.5L19 7.5",
  heart: "M12 20s-7.5-4.6-7.5-10.2A4.3 4.3 0 0 1 12 7a4.3 4.3 0 0 1 7.5 2.8C19.5 15.4 12 20 12 20z",
  bookmark: "M6.5 3.5h11a1 1 0 0 1 1 1v16l-6.5-4.2-6.5 4.2v-16a1 1 0 0 1 1-1z",
  thumbUp: thumb,
  thumbDown: thumb,
};
/** Icons drawn filled when on. */
const filled = ["heart", "bookmark", "thumbUp", "thumbDown"];

function IconButton(props: { k: string; icon: string; hint: string; on?: boolean; isDefault?: boolean; onClick: () => void }) {
  return (
    <div
      className={`icon-btn${props.on ? " on" : ""}`}
      data-focus=""
      data-key={props.k}
      data-default={props.isDefault ? "" : undefined}
      tabIndex={-1}
      onClick={props.onClick}
    >
      <svg viewBox="0 0 24 24" aria-hidden="true" className={props.on && filled.indexOf(props.icon) >= 0 ? "fill" : undefined}>
        <path d={iconPaths[props.icon]} transform={props.icon === "thumbDown" ? "rotate(180 12 12)" : undefined} />
      </svg>
      <span className="hint">{props.hint}</span>
    </div>
  );
}

/** Watched or not: shows and seasons mark every episode. */
function WatchedButton({ item, onChange }: { item: ItemDetail; onChange?: (played: boolean) => void }) {
  const { api } = useApp();
  const [played, setPlayed] = useState(!!item.userData?.played);
  const toggle = () => {
    const to = !played;
    setPlayed(to);
    api.setPlayed(item.id, to).then(() => onChange?.(to), () => setPlayed(!to));
  };
  return <IconButton k="watched" icon="check" on={played} hint={played ? "Watched" : "Mark as watched"} onClick={toggle} />;
}

function FavouriteButton({ item, isDefault }: { item: ItemDetail; isDefault?: boolean }) {
  const { api } = useApp();
  const [fav, setFav] = useState(!!item.userData?.favorite);
  const toggle = () => {
    const to = !fav;
    setFav(to);
    api.setFavorite(item.id, to).then(
      (r) => setFav(r.favorite ?? to),
      () => setFav(!to),
    );
  };
  return <IconButton k="favourite" icon="heart" on={fav} isDefault={isDefault} hint={fav ? "In favourites" : "Add to favourites"} onClick={toggle} />;
}

/** On the watchlist or not: movies and shows. */
function WatchlistButton({ item }: { item: ItemDetail }) {
  const { api } = useApp();
  const [on, setOn] = useState(!!item.userData?.watchlist);
  const toggle = () => {
    const to = !on;
    setOn(to);
    api.setWatchlist(item.id, to).then(
      (r) => setOn(r.watchlist ?? to),
      () => setOn(!to),
    );
  };
  return <IconButton k="watchlist" icon="bookmark" on={on} hint={on ? "On your watchlist" : "Add to watchlist"} onClick={toggle} />;
}

/** Thumbs up and down: the one that is on is filled, and pressing it again takes it back. */
function Thumbs({ item }: { item: ItemDetail }) {
  const { api } = useApp();
  const [rating, setRating] = useState(item.userData?.rating ?? 0);
  const rate = (to: -1 | 0 | 1) => {
    const before = rating;
    setRating(to);
    api.setRating(item.id, to).then(
      (r) => setRating(typeof r.rating === "number" ? r.rating : to),
      () => setRating(before),
    );
  };
  return (
    <>
      <IconButton k="thumb-up" icon="thumbUp" on={rating === 1} hint="I like this" onClick={() => rate(rating === 1 ? 0 : 1)} />
      <IconButton k="thumb-down" icon="thumbDown" on={rating === -1} hint="I don't like this" onClick={() => rate(rating === -1 ? 0 : -1)} />
    </>
  );
}

/** Version, audio and subtitles, chosen before playing. Back closes it. */
function ChoicePanel(props: {
  versions: Version[];
  version?: Version;
  streams: Stream[];
  audio: string;
  subtitle: string;
  onVersion: (v: Version) => void;
  onAudio: (id: string) => void;
  onSubtitle: (id: string) => void;
  onClose: () => void;
}) {
  const { versions, version, streams, audio, subtitle, onClose } = props;
  const audios = streams.filter((s) => s.kind === "audio");
  const subs = streams.filter((s) => s.kind === "subtitle");
  const audioChosen = (a: Stream) => a.id === audio || (!audio && (a.default || (!audios.some((x) => x.default) && a === audios[0])));
  useEffect(() => {
    requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-trap]") ?? document));
  }, []);
  const close = useCallback(() => {
    onClose();
    requestAnimationFrame(() => restoreFocus("tracks", document.querySelector("[data-main]") ?? document));
  }, [onClose]);
  useKeys(
    useCallback(
      (code: number) => {
        if (code === Keys.back || code === Keys.escape || code === Keys.backspace) {
          close();
          return true;
        }
        return false;
      },
      [close],
    ),
  );
  const opt = (key: string, label: string, chosen: boolean, onClick: () => void, isDefault = false) => (
    <div key={key} className={`opt${chosen ? " chosen" : ""}`} data-focus="" data-default={isDefault ? "" : undefined} tabIndex={-1} onClick={onClick}>
      {label}
      {chosen && <span>✓</span>}
    </div>
  );
  return (
    <>
      <div className="dialog-dim" />
      <div className="tracks above" data-trap="" style={{ width: versions.length > 1 ? 1240 : 860 }}>
        {versions.length > 1 && (
          <div className="col">
            <h2>Version</h2>
            {versions.map((v, i) => opt(v.id, versionName(v, i), v === version, () => props.onVersion(v)))}
          </div>
        )}
        <div className="col">
          <h2>Audio</h2>
          {audios.map((a) => opt(a.id, trackLabel(a), audioChosen(a), () => props.onAudio(a.id), audioChosen(a)))}
        </div>
        <div className="col">
          <h2>Subtitles</h2>
          {opt("off", "Off", !subtitle, () => props.onSubtitle(""))}
          {subs.map((s) => opt(s.id, trackLabel(s), s.id === subtitle, () => props.onSubtitle(s.id)))}
          <p className="caption" style={{ marginTop: 28 }}>Back closes this.</p>
        </div>
      </div>
    </>
  );
}

/**
 * An episode in a show's list, with its story (the season's stories load together). One whose
 * title was held back (spoiler) shows its still blurred, or the show's picture when there is
 * none, and no story.
 */
function Episode({ ep, show, onPlay }: { ep: Card; show: ItemDetail; onPlay: () => void }) {
  const { api } = useApp();
  const detail = useSummary(api, ep.spoiler ? null : ep.id);
  const p = progress(ep);
  const picture = ep.spoiler ? ep.backdropId ?? show.backdropId ?? ep.posterId ?? show.posterId : ep.backdropId ?? ep.posterId;
  return (
    <div className="episode" data-focus="" data-key={ep.id} tabIndex={-1} onClick={onPlay}>
      <div className={`still${ep.spoiler ? " blurred" : ""}`}>
        <Still url={api.imageUrl(picture)} />
        {p > 0 && (
          <div className="progress">
            <div style={{ width: `${p * 100}%` }} />
          </div>
        )}
      </div>
      <div className="text">
        <div className="caption">
          Episode {ep.indexNumber}
          {ep.runtimeMs ? `  ·  ${duration(ep.runtimeMs)}` : ""}
          {timeLeft(ep) ? `  ·  ${timeLeft(ep)}` : ""}
        </div>
        <div className="name">{ep.title}</div>
        {!ep.spoiler && detail?.overview && <p className="over">{detail.overview}</p>}
      </div>
      {ep.played && <span className="watched">✓</span>}
    </div>
  );
}

/**
 * An aired episode the library lacks: greyed, and OK does nothing. It takes focus so the list
 * scrolls to it.
 */
function MissingEpisode({ season, ep }: { season: number; ep: { number: number; title?: string; airDate?: string } }) {
  const when = ep.airDate ? day(ep.airDate) : "";
  return (
    <div className="episode missing" data-focus="" data-key={`missing-${season}-${ep.number}`} tabIndex={-1}>
      <div className="text">
        <div className="name">{ep.title ? `E${ep.number} · ${ep.title}` : `Episode ${ep.number}`}</div>
        <div className="caption">{[when, "Not in the library"].filter(Boolean).join("  ·  ")}</div>
      </div>
    </div>
  );
}

/** Directed by, written by, studio; then the cast with their photos. */
function More({ item }: { item: ItemDetail }) {
  const cr = credits(item);
  const cast = (item.cast ?? []).slice(0, 20);
  if (cr.length === 0 && cast.length === 0) return null;
  return (
    <div className="more">
      {cr.length > 0 && (
        <div className="credits">
          {cr.map((c) => (
            <div key={c.label}>
              {c.label}
              <b>{c.names}</b>
            </div>
          ))}
        </div>
      )}
      {cast.length > 0 && (
        <>
          <h2 className="section-heading">Cast</h2>
          <div className="people" data-scroll-x="" data-group="cast">
            {cast.map((c, i) => <Person key={`${c.name}-${i}`} c={c} />)}
          </div>
        </>
      )}
    </div>
  );
}

function Person({ c }: { c: Credit }) {
  const { api, go } = useApp();
  const src = useImage(api.imageUrl(c.imageId), api.token);
  const initials = c.name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]).join("");
  return (
    <div
      className="person"
      data-focus=""
      data-key={`person-${c.personId || c.name}`}
      tabIndex={-1}
      onClick={() => c.personId && go({ name: "person", id: c.personId })}
    >
      <div className="face">{src ? <img src={src} alt="" /> : initials}</div>
      <div className="n">{c.name}</div>
      {c.character && <div className="c">{c.character}</div>}
    </div>
  );
}

/** An episode's picture, loaded with the sign-in. */
function Still({ url }: { url: string | null }) {
  const { api } = useApp();
  const src = useImage(url, api.token);
  return src ? <img src={src} alt="" /> : null;
}
