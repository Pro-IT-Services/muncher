import { useCallback, useEffect, useState } from "react";
import { api, type ItemDetail, type MediaStream, type Version } from "../api";
import { Alert } from "../components";
import { bytes } from "../format";
import { clock, duration, episodeCode, Grid, Poster } from "../media";
import { Link, navigate } from "../router";

const lang = (l?: string) => (l ? l.toUpperCase() : "Unknown language");

function audioLabel(s: MediaStream) {
  const ch = s.channelLayout || (s.channels ? `${s.channels} ch` : "");
  return [lang(s.language), s.codec.toUpperCase(), ch, s.title].filter(Boolean).join(" · ");
}

function subLabel(s: MediaStream) {
  return [lang(s.language), s.forced ? "forced" : "", s.external ? "external" : "", s.codec].filter(Boolean).join(" · ");
}

export function ItemPage({ id, isAdmin }: { id: string; isAdmin: boolean }) {
  const [item, setItem] = useState<ItemDetail | null>(null);
  const [error, setError] = useState("");
  const [versionIdx, setVersionIdx] = useState(0);

  const load = useCallback(() => {
    api
      .get<ItemDetail>(`/api/v1/items/${id}`)
      .then(setItem)
      .catch((e) => setError(String(e.message ?? e)));
  }, [id]);
  useEffect(load, [load]);

  async function togglePlayed() {
    if (!item) return;
    await api.post(`/api/v1/items/${id}/played`, { played: !item.userData.played }).catch((e) => setError(String(e.message)));
    load();
  }

  if (error) return <Alert>{error}</Alert>;
  if (!item) return <p className="muted">Loading…</p>;

  const playable = item.kind === "movie" || item.kind === "episode";
  const version: Version | undefined = item.versions?.[versionIdx];
  const file = version?.files[0];
  const streams = file?.streams ?? [];
  const audio = streams.filter((s) => s.kind === "audio");
  const subs = streams.filter((s) => s.kind === "subtitle");
  const resume = item.userData.positionMs;
  const allMissing = version ? version.files.every((f) => f.missing) : true;
  const playHref = (from: "start" | "resume") =>
    `/play/${item.id}?v=${version?.id ?? ""}${from === "start" ? "&t=0" : ""}`;

  const heading =
    item.kind === "episode" ? (
      <>
        {item.show && (
          <Link to={`/item/${item.show.id}`} className="crumb">
            {item.show.title}
          </Link>
        )}
        {item.season && (
          <>
            {" · "}
            <Link to={`/item/${item.season.id}`} className="crumb">
              {item.season.title}
            </Link>
          </>
        )}
      </>
    ) : item.kind === "season" && item.show ? (
      <Link to={`/item/${item.show.id}`} className="crumb">
        {item.show.title}
      </Link>
    ) : null;

  return (
    <>
      <div className="detail">
        <Poster title={item.kind === "episode" || item.kind === "season" ? (item.show?.title ?? item.title) : item.title} />
        <div className="detail-body">
          {heading && <div className="muted">{heading}</div>}
          <h1>
            {item.kind === "episode" && (
              <span className="muted code">
                {episodeCode(item.parentIndexNumber, item.indexNumber)}
                {item.indexNumberEnd ? `–E${String(item.indexNumberEnd).padStart(2, "0")}` : ""}{" "}
              </span>
            )}
            {item.title}
          </h1>
          <div className="facts muted">
            {[item.year, duration(item.runtimeMs), item.premiereDate, version?.label, version?.edition]
              .filter(Boolean)
              .join(" · ")}
            {item.userData.played && <span className="badge">Watched</span>}
          </div>
          {item.overview && <p>{item.overview}</p>}

          {playable && (
            <div className="actions">
              {resume > 0 ? (
                <>
                  <button className="primary" disabled={allMissing} onClick={() => navigate(playHref("resume"))}>
                    ▶ Resume from {clock(resume)}
                  </button>
                  <button disabled={allMissing} onClick={() => navigate(playHref("start"))}>
                    Play from start
                  </button>
                </>
              ) : (
                <button className="primary" disabled={allMissing} onClick={() => navigate(playHref("start"))}>
                  ▶ Play
                </button>
              )}
              <button onClick={() => void togglePlayed()}>{item.userData.played ? "Mark unwatched" : "Mark watched"}</button>
            </div>
          )}
          {!playable && (
            <div className="actions">
              {item.nextUp && (
                <button className="primary" onClick={() => navigate(`/play/${item.nextUp!.id}`)}>
                  ▶ {item.nextUp.positionMs > 0 ? "Continue" : "Play"}{" "}
                  {episodeCode(item.nextUp.parentIndexNumber, item.nextUp.indexNumber)}
                </button>
              )}
              <button onClick={() => void togglePlayed()}>Mark all watched</button>
            </div>
          )}
          {allMissing && playable && <Alert>The file for this title is missing. It reappears when the file is back.</Alert>}

          {playable && item.versions && item.versions.length > 1 && (
            <div className="field inline">
              <label className="field-label" htmlFor="version">
                Version
              </label>
              <select id="version" value={versionIdx} onChange={(e) => setVersionIdx(Number(e.target.value))}>
                {item.versions.map((v, i) => (
                  <option key={v.id} value={i}>
                    {[v.label, v.edition].filter(Boolean).join(" · ") || `Version ${i + 1}`}
                  </option>
                ))}
              </select>
            </div>
          )}

          {playable && version && (
            <dl className="tech">
              {audio.length > 0 && (
                <>
                  <dt>Audio</dt>
                  <dd>{audio.map((s) => <div key={s.id}>{audioLabel(s)}</div>)}</dd>
                </>
              )}
              {subs.length > 0 && (
                <>
                  <dt>Subtitles</dt>
                  <dd>{subs.map((s) => <div key={s.id}>{subLabel(s)}</div>)}</dd>
                </>
              )}
              <dt>File</dt>
              <dd>
                {version.files.map((f) => (
                  <div key={f.id} className={f.missing ? "error" : ""}>
                    {[f.container.toUpperCase(), bytes(f.size), version.files.length > 1 ? `part ${f.part}` : "", f.missing ? "missing" : ""]
                      .filter(Boolean)
                      .join(" · ")}
                    {isAdmin && f.path && <div className="muted small path">{f.path}</div>}
                    {f.probeError && <div className="error small">Could not be analysed: {f.probeError}</div>}
                  </div>
                ))}
              </dd>
            </dl>
          )}
        </div>
      </div>

      {!playable && item.children && (
        <section className="row">
          <h2>{item.kind === "show" ? "Seasons" : "Episodes"}</h2>
          {item.kind === "season" ? <EpisodeList episodes={item.children} /> : <Grid cards={item.children} />}
        </section>
      )}
    </>
  );
}

function EpisodeList({ episodes }: { episodes: ItemDetail["children"] }) {
  return (
    <ul className="episodes">
      {(episodes ?? []).map((e) => {
        const progress = e.positionMs > 0 && e.runtimeMs ? e.positionMs / e.runtimeMs : 0;
        return (
          <li key={e.id}>
            <Link to={`/item/${e.id}`} className="episode">
              <span className="ep-num">{e.indexNumber ?? "•"}</span>
              <span className="grow">
                <strong>{e.title}</strong>
                <span className="muted small"> {duration(e.runtimeMs)}</span>
                {progress > 0 && (
                  <div className="progress small-bar">
                    <div style={{ width: `${progress * 100}%` }} />
                  </div>
                )}
              </span>
              {e.played && <span className="badge">Watched</span>}
            </Link>
            <button className="small" onClick={() => navigate(`/play/${e.id}`)} aria-label={`Play ${e.title}`}>
              ▶
            </button>
          </li>
        );
      })}
    </ul>
  );
}
