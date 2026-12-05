import { useCallback, useEffect, useState } from "react";
import { PlayIcon, ThumbsDownIcon, ThumbsUpIcon } from "@phosphor-icons/react";
import { api, imageUrl, type Credit, type ItemDetail, type MediaStream, type RecCard, type Version } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { bytes, count, day, showStatus } from "../format";
import { N_, t } from "../i18n";
import { clock, displayTitle, duration, episodeCode, Grid, Portrait, Poster } from "../media";
import { Link, navigate } from "../router";
import { ArtworkDialog, EditDialog, MatchDialog } from "./MetadataDialogs";
import { SubtitleDialog } from "./Subtitles";
import { ReportIssueDialog } from "./Issues";
import { features } from "../features";
import { DownloadDialog } from "./Downloads";
import { MusicItem } from "./Music";
import { BookItem } from "./Books";
import { PhotoItem } from "./Photos";
import { RecommendationRow, setNotInterested } from "../recommend";
import { seasonsInWatchOrder, useWatchOrder, WatchOrder } from "../watchOrder";
import { TitleCopies } from "./AdminDuplicates";
import { hideFromContinue, rateTitle, watchlistItem, type MissingEpisodes } from "../watching";
import { AudioBadge } from "../audioFormat";

const RATING_NAMES = { imdb: "IMDb", rotten_tomatoes: "Rotten Tomatoes", metacritic: "Metacritic" } as const;

const ROLE_NAMES: Record<string, string> = {
  director: N_("Directed by"),
  creator: N_("Created by"),
  writer: N_("Written by"),
  composer: N_("Music by"),
  producer: N_("Produced by"),
};

function crewLines(crew: Credit[]) {
  const by = new Map<string, Credit[]>();
  for (const c of crew) {
    if (!ROLE_NAMES[c.role]) continue;
    by.set(c.role, [...(by.get(c.role) ?? []), c]);
  }
  return ["creator", "director", "writer", "composer"]
    .filter((r) => by.has(r))
    .map((r) => ({ role: r, people: by.get(r)!.slice(0, 4) }));
}

const lang = (l?: string) => (l ? l.toUpperCase() : t("Unknown language"));

function audioLabel(s: MediaStream) {
  const ch = s.channelLayout || (s.channels ? t("{n} ch", { n: s.channels }) : "");
  return [lang(s.language), s.codec.toUpperCase(), ch, s.title].filter(Boolean).join(" · ");
}

function subLabel(s: MediaStream) {
  return [lang(s.language), s.forced ? t("forced") : "", s.external ? t("external") : "", s.codec].filter(Boolean).join(" · ");
}

export function ItemPage({ id, isAdmin }: { id: string; isAdmin: boolean }) {
  const [item, setItem] = useState<ItemDetail | null>(null);
  const [error, setError] = useState("");
  const [versionIdx, setVersionIdx] = useState(0);
  const [dialog, setDialog] = useState<"edit" | "match" | "art" | "subs" | "issue" | "download" | null>(null);
  const [note, setNote] = useState("");
  const [similar, setSimilar] = useState<RecCard[]>([]);

  const load = useCallback(() => {
    api
      .get<ItemDetail>(`/api/v1/items/${id}`)
      .then(setItem)
      .catch((e) => setError(String(e.message ?? e)));
  }, [id]);
  useEffect(load, [load]);
  const videoKind = item?.id === id && ["movie", "show", "season", "episode"].includes(item.kind);
  useEffect(() => {
    setSimilar([]);
    if (!videoKind || !features().recommendations) return;
    api
      .get<{ items: RecCard[] }>(`/api/v1/items/${id}/similar`)
      .then((r) => setSimilar(r.items))
      .catch(() => setSimilar([]));
  }, [id, videoKind]);
  // Episodes the library lacks, for people who switched that on (Account).
  const [missing, setMissing] = useState<MissingEpisodes | null>(null);
  const showOrSeason = item?.id === id && (item.kind === "show" || item.kind === "season");
  useEffect(() => {
    setMissing(null);
    if (!showOrSeason) return;
    api
      .get<MissingEpisodes>(`/api/v1/items/${id}/missing-episodes`)
      .then(setMissing)
      .catch(() => setMissing(null));
  }, [id, showOrSeason]);
  const watchOrder = useWatchOrder(
    id,
    item?.id === id && ((item.kind === "season" && !!item.show) || ((item.kind === "show" || item.kind === "movie") && !!item.externalIds?.anilist)),
  );
  // Metadata refreshes and edits elsewhere show up without a reload.
  useLiveEvent<{ id: string }>("item.updated", (e) => {
    if (e.id === id || e.id === item?.show?.id) load();
  });

  async function refresh() {
    setNote("");
    try {
      await api.post(`/api/v1/admin/items/${id}/refresh`);
      setNote(t("Fetching metadata. The page updates when it is done."));
    } catch (e) {
      setError(String((e as Error).message ?? e));
    }
  }

  async function findSegments() {
    setNote("");
    try {
      await api.post("/api/v1/admin/segments/analyse", { itemId: id, force: true });
      setNote(t("Looking for intros and credits now. Skip buttons use them from the next time it plays."));
    } catch (e) {
      setError(String((e as Error).message ?? e));
    }
  }

  async function toggleNotInterested() {
    if (!item) return;
    await setNotInterested(item.id, !item.userData.notInterested).catch((e) => setError(String(e.message)));
    load();
  }

  async function thumb(v: -1 | 0 | 1) {
    if (!item) return;
    await rateTitle(item.id, (item.userData.rating ?? 0) === v ? 0 : v).catch((e) => setError(String(e.message)));
    load();
  }

  async function toggleWatchlist() {
    if (!item) return;
    await watchlistItem(item.id, !item.userData.watchlist).catch((e) => setError(String(e.message)));
    load();
  }

  async function toggleHidden() {
    if (!item) return;
    await hideFromContinue(item.id, !item.userData.hiddenFromContinue).catch((e) => setError(String(e.message)));
    load();
  }

  async function togglePlayed() {
    if (!item) return;
    await api.post(`/api/v1/items/${id}/played`, { played: !item.userData.played }).catch((e) => setError(String(e.message)));
    load();
  }

  if (error) return <Alert>{error}</Alert>;
  if (!item) return <p className="muted">{t("Loading…")}</p>;
  if (item.kind === "book" || item.kind === "audiobook") return <BookItem item={item} isAdmin={isAdmin} reload={load} />;
  if (item.kind === "photo" || item.kind === "homevideo" || item.kind === "photoalbum") return <PhotoItem item={item} />;
  if (item.kind === "artist" || item.kind === "album" || item.kind === "track")
    return <MusicItem item={item} isAdmin={isAdmin} reload={load} />;

  const playable = item.kind === "movie" || item.kind === "episode";
  const interestButton = (item.kind === "movie" || item.kind === "show") && features().recommendations && (
    <button
      onClick={() => void toggleNotInterested()}
      title={item.userData.notInterested ? undefined : t("Not recommended to you again, and titles like it come later")}
    >
      {item.userData.notInterested ? t("Recommend it again") : t("Not interested")}
    </button>
  );
  const rated = item.userData.rating ?? 0;
  const watchingButtons = (
    <>
      {["movie", "show", "episode"].includes(item.kind) && (
        <span className="thumbs">
          <button aria-pressed={rated === 1} title={t("I like this")} aria-label={t("I like this")} onClick={() => void thumb(1)}>
            <ThumbsUpIcon weight={rated === 1 ? "fill" : "regular"} aria-hidden />
          </button>
          <button aria-pressed={rated === -1} title={t("I don't like this")} aria-label={t("I don't like this")} onClick={() => void thumb(-1)}>
            <ThumbsDownIcon weight={rated === -1 ? "fill" : "regular"} aria-hidden />
          </button>
        </span>
      )}
      {(item.kind === "movie" || item.kind === "show") && (
        <button onClick={() => void toggleWatchlist()}>{item.userData.watchlist ? t("On your watchlist") : t("Add to watchlist")}</button>
      )}
      {(item.userData.hiddenFromContinue || (["movie", "show"].includes(item.kind) && (item.userData.positionMs > 0 || !!item.nextUp))) && (
        <button
          onClick={() => void toggleHidden()}
          title={item.userData.hiddenFromContinue ? undefined : t("Takes it off Continue Watching. Your progress is kept.")}
        >
          {item.userData.hiddenFromContinue ? t("Show in Continue Watching") : t("Hide from Continue Watching")}
        </button>
      )}
    </>
  );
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
              {displayTitle(item.season.title)}
            </Link>
          </>
        )}
      </>
    ) : item.kind === "season" && item.show ? (
      <Link to={`/item/${item.show.id}`} className="crumb">
        {item.show.title}
      </Link>
    ) : null;

  const matchable = item.kind === "movie" || item.kind === "show";
  const crew = crewLines(item.crew ?? []);
  const rating = item.communityRating ? `★ ${item.communityRating.toFixed(1)}` : "";
  const posterTitle = item.kind === "episode" || item.kind === "season" ? (item.show?.title ?? item.title) : item.title;
  const still = item.kind === "episode" && !!item.stillId;

  return (
    <>
      {item.backdropId && (
        <div className="backdrop" aria-hidden>
          <img src={imageUrl(item.backdropId)} alt="" />
        </div>
      )}
      <div className={still ? "detail detail-wide" : "detail"}>
        <Poster title={posterTitle} imageId={still ? item.stillId : item.posterId} wide={still} spoiler={item.spoiler} />
        <div className="detail-body">
          {heading && <div className="muted">{heading}</div>}
          {item.logoId && (item.kind === "movie" || item.kind === "show") && (
            <img className="title-logo" src={imageUrl(item.logoId)} alt="" aria-hidden />
          )}
          <h1>
            {item.kind === "episode" && (
              <span className="muted code">
                {episodeCode(item.parentIndexNumber, item.indexNumber)}
                {item.indexNumberEnd ? `-E${String(item.indexNumberEnd).padStart(2, "0")}` : ""}{" "}
              </span>
            )}
            {displayTitle(item.title)}
          </h1>
          {item.originalTitle && item.originalTitle !== item.title && <div className="muted original">{item.originalTitle}</div>}
          {item.tagline && <p className="tagline">{item.tagline}</p>}
          <div className="facts muted">
            {[
              item.year,
              duration(item.runtimeMs),
              item.contentRating,
              rating,
              item.kind === "show" && item.status ? showStatus(item.status) : item.kind === "episode" && item.premiereDate ? day(item.premiereDate) : "",
              version?.label,
              version?.edition,
            ]
              .filter(Boolean)
              .join(" · ")}
            {item.userData.played && <span className="badge">{t("Watched")}</span>}
          </div>
          {(item.ratings?.length ?? 0) > 0 && (
            <div className="ratings small">
              {item.ratings!.map((r) => (
                <span key={r.source} className="rating" title={r.votes ? `${count(r.votes, "vote")}` : undefined}>
                  <span className="muted">{RATING_NAMES[r.source]}</span>{" "}
                  <strong>{r.source === "imdb" ? r.value.toFixed(1) : r.source === "rotten_tomatoes" ? `${r.value}%` : r.value}</strong>
                </span>
              ))}
            </div>
          )}
          {(item.genres?.length ?? 0) > 0 && (
            <div className="chips">
              {item.genres!.map((g) => (
                <Link key={g} to={`/library/${item.libraryId}?genre=${encodeURIComponent(g)}`} className="chip">
                  {item.genreNames?.[g] ?? g}
                </Link>
              ))}
            </div>
          )}
          {item.overview && <p>{item.overview}</p>}
          {crew.length > 0 && (
            <dl className="credits-line">
              {crew.map((c) => (
                <div key={c.role}>
                  <dt>{t(ROLE_NAMES[c.role])}</dt>
                  <dd>
                    {c.people.map((p, i) => (
                      <span key={p.personId}>
                        {i > 0 && ", "}
                        <Link to={`/person/${p.personId}`}>{p.name}</Link>
                      </span>
                    ))}
                  </dd>
                </div>
              ))}
            </dl>
          )}
          {(item.collections?.length ?? 0) > 0 && (
            <div className="muted small">
              {t("Part of")}{" "}
              {item.collections!.map((c) => (
                <Link key={c.id} to={`/collection/${c.id}`} className="crumb">
                  {c.title}
                </Link>
              ))}
            </div>
          )}
          {((item.studios?.length ?? 0) > 0 || (item.networks?.length ?? 0) > 0) && (
            <div className="muted small">{[...(item.networks ?? []), ...(item.studios ?? [])].slice(0, 4).join(" · ")}</div>
          )}

          {playable && (
            <div className="actions">
              {resume > 0 ? (
                <>
                  <button className="primary" disabled={allMissing} onClick={() => navigate(playHref("resume"))}>
                    <PlayIcon weight="fill" aria-hidden /> {t("Resume from {time}", { time: clock(resume) })}
                  </button>
                  <button disabled={allMissing} onClick={() => navigate(playHref("start"))}>
                    {t("Play from start")}
                  </button>
                </>
              ) : (
                <button className="primary" disabled={allMissing} onClick={() => navigate(playHref("start"))}>
                  <PlayIcon weight="fill" aria-hidden /> {t("Play")}
                </button>
              )}
              <button onClick={() => void togglePlayed()}>{item.userData.played ? t("Mark unwatched") : t("Mark watched")}</button>
              {!allMissing && <button onClick={() => setDialog("download")}>{t("Download")}</button>}
              {watchingButtons}
              {interestButton}
            </div>
          )}
          {!playable && (
            <div className="actions">
              {item.nextUp && (
                <button className="primary" onClick={() => navigate(`/play/${item.nextUp!.id}`)}>
                  <PlayIcon weight="fill" aria-hidden />{" "}
                  {item.nextUp.positionMs > 0
                    ? t("Continue {code}", { code: episodeCode(item.nextUp.parentIndexNumber, item.nextUp.indexNumber) })
                    : t("Play {code}", { code: episodeCode(item.nextUp.parentIndexNumber, item.nextUp.indexNumber) })}
                </button>
              )}
              <button onClick={() => void togglePlayed()}>{t("Mark all watched")}</button>
              {watchingButtons}
              {interestButton}
            </div>
          )}
          {allMissing && playable && <Alert>{t("The file for this title is missing. It reappears when the file is back.")}</Alert>}

          {features().issues && (
            <div className="report-line">
              <button className="link small" onClick={() => setDialog("issue")}>
                {t("Report a problem")}
              </button>
            </div>
          )}
          {isAdmin && (
            <div className="admin-tools">
              <button className="small" onClick={() => setDialog("edit")}>
                {t("Edit")}
              </button>
              {matchable && (
                <button className="small" onClick={() => setDialog("match")}>
                  {item.matchState === "unmatched" ? t("Match…") : t("Fix match")}
                </button>
              )}
              <button className="small" onClick={() => setDialog("art")}>
                {t("Artwork")}
              </button>
              <button className="small" onClick={() => void refresh()}>
                {t("Refresh metadata")}
              </button>
              {playable && !allMissing && (
                <button className="small" onClick={() => setDialog("subs")}>
                  {t("Find subtitles")}
                </button>
              )}
              {["movie", "show", "season", "episode"].includes(item.kind) && (
                <button className="small" onClick={() => void findSegments()}>
                  {t("Find intros and credits")}
                </button>
              )}
              {matchable && item.matchState === "unmatched" && <span className="badge warn-badge">{t("Not matched")}</span>}
              {item.matchState === "manual" && <span className="badge muted-badge">{t("Matched by hand")}</span>}
              {(item.lockedFields?.length ?? 0) > 0 && (
                <span className="muted small">
                  {t("{fields} kept on refresh", { fields: count(item.lockedFields!.length, "edited field") })}
                </span>
              )}
            </div>
          )}
          <Alert kind="info">{note}</Alert>
          {item.externalIds && (item.externalIds.tmdb || item.externalIds.imdb || item.externalIds.anilist) && (
            <div className="ext-links small">
              {item.externalIds.anilist && matchable && (
                <a href={`https://anilist.co/anime/${item.externalIds.anilist}`} target="_blank" rel="noopener noreferrer">
                  AniList
                </a>
              )}
              {item.externalIds.tmdb && matchable && (
                <a
                  href={`https://www.themoviedb.org/${item.kind === "show" ? "tv" : "movie"}/${item.externalIds.tmdb}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  TMDb
                </a>
              )}
              {item.externalIds.imdb && (
                <a href={`https://www.imdb.com/title/${item.externalIds.imdb}/`} target="_blank" rel="noopener noreferrer">
                  IMDb
                </a>
              )}
            </div>
          )}

          {playable && item.versions && item.versions.length > 1 && (
            <div className="field inline">
              <label className="field-label" htmlFor="version">
                {t("Version")}
              </label>
              <select id="version" value={versionIdx} onChange={(e) => setVersionIdx(Number(e.target.value))}>
                {item.versions.map((v, i) => (
                  <option key={v.id} value={i}>
                    {[v.label, v.edition].filter(Boolean).join(" · ") || t("Version {n}", { n: i + 1 })}
                  </option>
                ))}
              </select>
            </div>
          )}

          {playable && version && (
            <dl className="tech">
              {audio.length > 0 && (
                <>
                  <dt>{t("Audio")}</dt>
                  <dd>{audio.map((s) => <div key={s.id}>{audioLabel(s)}<AudioBadge format={s.audioFormat} /></div>)}</dd>
                </>
              )}
              {subs.length > 0 && (
                <>
                  <dt>{t("Subtitles")}</dt>
                  <dd>{subs.map((s) => <div key={s.id}>{subLabel(s)}</div>)}</dd>
                </>
              )}
              <dt>{t("File")}</dt>
              <dd>
                {version.files.map((f) => (
                  <div key={f.id} className={f.missing ? "error" : ""}>
                    {[f.container.toUpperCase(), bytes(f.size), version.files.length > 1 ? t("part {n}", { n: f.part }) : "", f.missing ? t("missing") : ""]
                      .filter(Boolean)
                      .join(" · ")}
                    {isAdmin && f.path && <div className="muted small path">{f.path}</div>}
                    {(f.probeError || f.probeFailed) && (
                      <div className="error small">
                        {f.probeError ? t("Could not be analysed: {error}", { error: f.probeError }) : t("Could not be analysed")}
                      </div>
                    )}
                  </div>
                ))}
              </dd>
            </dl>
          )}
        </div>
      </div>

      {(item.cast?.length ?? 0) > 0 && (
        <section className="row">
          <h2>{item.kind === "episode" ? t("Cast and guests") : t("Cast")}</h2>
          <div className="row-scroll people">
            {item.cast!.map((c) => (
              <Link key={c.personId + (c.character ?? "")} to={`/person/${c.personId}`} className="person-link">
                <Portrait name={c.name} imageId={c.imageId} />
                <div className="card-title">{c.name}</div>
                {c.character && <div className="card-sub muted">{c.character}</div>}
              </Link>
            ))}
          </div>
        </section>
      )}

      {dialog === "edit" && <EditDialog item={item} onClose={() => setDialog(null)} onSaved={load} />}
      {dialog === "match" && (
        <MatchDialog
          item={item}
          onClose={() => setDialog(null)}
          onMatched={(newId) => (newId !== item.id ? navigate(`/item/${newId}`, true) : load())}
        />
      )}
      {dialog === "art" && <ArtworkDialog item={item} onClose={() => setDialog(null)} onChanged={load} />}
      {dialog === "subs" && <SubtitleDialog item={item} onClose={() => setDialog(null)} />}
      {dialog === "issue" && <ReportIssueDialog item={item} onClose={() => setDialog(null)} />}
      {dialog === "download" && <DownloadDialog item={item} versionIndex={versionIdx} onClose={() => setDialog(null)} />}

      {!playable && item.children && (
        <section className="row">
          <h2>{item.kind === "show" ? t("Seasons") : t("Episodes")}</h2>
          {item.kind === "season" ? (
            <EpisodeList episodes={item.children} />
          ) : (
            <Grid cards={item.kind === "show" ? seasonsInWatchOrder(item.children, watchOrder.shelf) : item.children} />
          )}
        </section>
      )}

      {missing?.enabled && missing.seasons.length > 0 && (
        <section className="row">
          <h2>{t("Missing episodes")}</h2>
          <p className="muted small">{t("These have aired but are not in the library.")}</p>
          {missing.seasons.map((s) => (
            <div key={s.season}>
              {item.kind === "show" && <h3 className="subhead">{t("Season {n}", { n: s.season })}</h3>}
              <ul className="missing-list">
                {s.episodes.map((e) => (
                  <li key={e.number}>
                    <span className="ep-num">{e.number}</span>
                    <span className="grow">{e.title ? displayTitle(e.title) : t("Episode {n}", { n: e.number })}</span>
                    {e.airDate && <span className="muted small">{day(e.airDate)}</span>}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </section>
      )}

      <WatchOrder data={watchOrder} />

      <TitleCopies itemId={item.id} enabled={isAdmin && playable && (item.versions?.length ?? 0) > 1} />

      <RecommendationRow title={t("More like this")} cards={similar} />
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
                <strong>{displayTitle(e.title)}</strong>
                <span className="muted small"> {duration(e.runtimeMs)}</span>
                {progress > 0 && (
                  <div className="progress small-bar">
                    <div style={{ width: `${progress * 100}%` }} />
                  </div>
                )}
              </span>
              {e.played && <span className="badge">{t("Watched")}</span>}
            </Link>
            <button className="small" onClick={() => navigate(`/play/${e.id}`)} aria-label={t("Play {title}", { title: displayTitle(e.title) })}>
              <PlayIcon weight="fill" aria-hidden />
            </button>
          </li>
        );
      })}
    </ul>
  );
}
