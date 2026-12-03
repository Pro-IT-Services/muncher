import { useEffect, useState } from "react";
import type { Card, ItemDetail } from "../api";
import { PlayIcon, useApp, useData, useRestoreFocus } from "../app";
import { clock, duration, progress, timeLeft } from "../format";

/** A movie's or episode's page, or a show's seasons and episodes. */
export function ItemScreen({ id }: { id: string }) {
  const { api } = useApp();
  const { data: item, error } = useData<ItemDetail>(`item/${id}`, () => api.item(id));
  if (error) return <p className="body error" style={{ position: "absolute", left: 136, top: 120 }}>Can't load this title: {error}</p>;
  if (!item) return null;
  return item.kind === "show" || item.kind === "season" ? <ShowPage show={item} /> : <PlayablePage item={item} />;
}

function PlayablePage({ item }: { item: ItemDetail }) {
  const { api, go } = useApp();
  useRestoreFocus(true);
  const position = item.userData?.positionMs ?? 0;
  const v = item.versions?.[0];
  const img = api.imageUrl(item.backdropId ?? item.stillId);
  const badges = [v?.width && v.width >= 3200 ? "4K" : v?.width && v.width >= 1800 ? "HD" : null, v?.hdrFormat || null, v?.audioCodec ? v.audioCodec.toUpperCase() : null].filter(Boolean);
  return (
    <div className="page" data-main="" data-group="main">
      {img && <div className="backdrop" style={{ backgroundImage: `url("${img}")` }} />}
      <div className="shade" />
      <div className="info">
        <h1 className="title" style={{ fontSize: 110 }}>{item.title}</h1>
        <div className="meta">
          {[item.year ? String(item.year) : null, item.genres?.slice(0, 2).join(", ") || null, item.runtimeMs ? duration(item.runtimeMs) : null, item.contentRating || null]
            .filter(Boolean)
            .map((t) => <span key={t!}>{t}</span>)}
        </div>
        {badges.length > 0 && <div className="badges">{badges.map((b) => <span key={b!} className="badge">{b}</span>)}</div>}
        {item.overview && <p className="body" style={{ maxWidth: 940, maxHeight: 215, overflow: "hidden" }}>{item.overview}</p>}
        <div>
          {position > 0 ? (
            <>
              <div className="btn large" data-focus="" data-default="" data-key="resume" tabIndex={-1} onClick={() => go({ name: "play", id: item.id, startMs: position })}>
                <PlayIcon />
                Resume from {clock(position)}
              </div>
              <div className="btn large" data-focus="" data-key="start" tabIndex={-1} onClick={() => go({ name: "play", id: item.id, startMs: 0 })}>
                Play from start
              </div>
            </>
          ) : (
            <div className="btn large" data-focus="" data-default="" data-key="play" tabIndex={-1} onClick={() => go({ name: "play", id: item.id, startMs: 0 })}>
              <PlayIcon />
              Play
            </div>
          )}
        </div>
        {item.cast && item.cast.length > 0 && (
          <>
            <h2 className="row-heading" style={{ margin: "26px 0 16px" }}>Cast</h2>
            <div className="cast">
              {item.cast.slice(0, 4).map((c) => (
                <div key={c.name}>
                  {c.name}
                  {c.character && <span>{c.character}</span>}
                </div>
              ))}
            </div>
          </>
        )}
      </div>
    </div>
  );
}

function ShowPage({ show }: { show: ItemDetail }) {
  const { api, go } = useApp();
  const seasons = (show.children ?? []).filter((c) => c.kind === "season");
  const startSeason = seasons.find((s) => show.nextUp && s.indexNumber === show.nextUp.parentIndexNumber) ?? seasons[0];
  const [season, setSeason] = useState<Card | undefined>(startSeason);
  const [episodes, setEpisodes] = useState<Card[]>(seasons.length ? [] : show.children ?? []);
  useEffect(() => {
    if (!season) return;
    let live = true;
    api.children(season.id).then((list) => live && setEpisodes(list), () => {});
    return () => {
      live = false;
    };
  }, [api, season]);
  useRestoreFocus(true);
  return (
    <div className="page" data-main="">
      <div className="seasons" data-group="seasons">
        <h1 className="title">{show.title}</h1>
        {show.year && <p className="meta" style={{ marginBottom: 14 }}>{show.year}</p>}
        {show.nextUp && (
          <div style={{ margin: "10px 0 28px" }}>
            <div className="btn" data-focus="" data-default="" data-key="nextup" tabIndex={-1} onClick={() => go({ name: "play", id: show.nextUp!.id, startMs: show.nextUp!.positionMs ?? 0 })}>
              <PlayIcon />
              {show.nextUp.positionMs ? "Resume" : "Play"} S{show.nextUp.parentIndexNumber} E{show.nextUp.indexNumber}
            </div>
          </div>
        )}
        {seasons.map((s) => (
          <div
            key={s.id}
            className={`entry${s.id === season?.id ? " current" : ""}`}
            data-focus=""
            data-key={`season-${s.id}`}
            data-default={!show.nextUp && s.id === season?.id ? "" : undefined}
            tabIndex={-1}
            onFocus={() => setSeason(s)}
            onClick={() => setSeason(s)}
          >
            {s.title || `Season ${s.indexNumber}`}
            {s.played && <span className="caption">Watched</span>}
          </div>
        ))}
      </div>
      <div className="episodes" data-scroll-y="16" data-group="episodes">
        {episodes.map((ep) => (
          <div key={ep.id} className="episode" data-focus="" data-key={ep.id} tabIndex={-1} onClick={() => go({ name: "play", id: ep.id, startMs: ep.positionMs ?? 0 })}>
            <div className="still">
              {api.imageUrl(ep.backdropId ?? ep.posterId) && <img src={api.imageUrl(ep.backdropId ?? ep.posterId)!} alt="" />}
              {progress(ep) > 0 && (
                <div className="progress">
                  <div style={{ width: `${progress(ep) * 100}%` }} />
                </div>
              )}
            </div>
            <div>
              <div className="caption">
                Episode {ep.indexNumber}
                {ep.runtimeMs ? `, ${duration(ep.runtimeMs)}` : ""}
                {timeLeft(ep) ? `, ${timeLeft(ep)}` : ""}
              </div>
              <div className="name">{ep.title}</div>
            </div>
            {ep.played && <span className="watched">✓</span>}
          </div>
        ))}
      </div>
    </div>
  );
}
