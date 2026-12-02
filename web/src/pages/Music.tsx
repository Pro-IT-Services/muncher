import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { CircleNotchIcon, ClockIcon, DotsThreeIcon, HeartIcon, PauseIcon, PlayIcon, QueueIcon, RepeatIcon, RepeatOnceIcon, ShuffleIcon, SkipBackIcon, SkipForwardIcon, XIcon } from "@phosphor-icons/react";
import { api, imageUrl, type Card, type ItemDetail, type Library, type Playlist, type Track } from "../api";
import { Alert, Backdrop } from "../components";
import { useLiveEvent } from "../events";
import { clock, duration, Poster } from "../media";
import { count } from "../format";
import {
  addToQueue,
  clearQueue,
  current,
  cycleRepeat,
  jump,
  markFavorite,
  next,
  playNext,
  playTracks,
  previous,
  removeAt,
  seek,
  setShuffle,
  setVolume,
  toggle,
  useMusic,
} from "../music";
import { Link, navigate } from "../router";
import { ArtworkDialog, EditDialog } from "./MetadataDialogs";

// Music: a music library's albums, artists and songs; album, artist and
// playlist pages; and the player bar with its queue.

const PAGE = 120;

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** "12 songs · 48 min" */
function songsLine(count: number, ms: number) {
  return [`${count} song${count === 1 ? "" : "s"}`, duration(ms)].filter(Boolean).join(" · ");
}

// ── cards ────────────────────────────────────────────────────────────────

function AlbumCard({ card }: { card: Card }) {
  return (
    <Link to={`/item/${card.id}`} className="card-link" title={card.title}>
      <div className="card-art">
        <Poster title={card.title} imageId={card.posterId} square />
      </div>
      <div className="card-title">{card.title}</div>
      <div className="card-sub muted">
        {card.kind === "artist"
          ? `${card.episodeCount ?? 0} album${card.episodeCount === 1 ? "" : "s"}`
          : [card.showTitle, card.year].filter(Boolean).join(" · ")}
      </div>
    </Link>
  );
}

export function AlbumGrid({ cards }: { cards: Card[] }) {
  return (
    <div className="grid">
      {cards.map((c) => (
        <AlbumCard key={c.id} card={c} />
      ))}
    </div>
  );
}

function PlaylistCover({ ids, name }: { ids: string[]; name: string }) {
  if (ids.length < 4) return <Poster title={name} imageId={ids[0]} square />;
  return (
    <div className="poster square mosaic" aria-hidden>
      {ids.slice(0, 4).map((id) => (
        <img key={id} src={imageUrl(id)} alt="" loading="lazy" />
      ))}
    </div>
  );
}

// ── track lists ──────────────────────────────────────────────────────────

function Heart({ track, onChange }: { track: Track; onChange: (fav: boolean) => void }) {
  async function flip() {
    const fav = !track.favorite;
    onChange(fav);
    markFavorite(track.id, fav);
    await api.post(`/api/v1/items/${track.id}/favorite`, { favorite: fav }).catch(() => onChange(!fav));
  }
  return (
    <button
      className={track.favorite ? "icon-btn fav on" : "icon-btn fav"}
      aria-pressed={track.favorite}
      aria-label={track.favorite ? `Remove ${track.title} from favourites` : `Add ${track.title} to favourites`}
      title={track.favorite ? "Favourite" : "Add to favourites"}
      onClick={() => void flip()}
    >
      <HeartIcon weight={track.favorite ? "fill" : "bold"} aria-hidden />
    </button>
  );
}

type TrackTableProps = {
  tracks: Track[];
  /** album pages number by track and group by disc */
  album?: boolean;
  onChange?: (tracks: Track[]) => void;
  /** playlists: remove and move entries */
  onRemove?: (t: Track) => void;
  onMove?: (from: number, to: number) => void;
};

export function TrackTable({ tracks, album = false, onChange, onRemove, onMove }: TrackTableProps) {
  const music = useMusic();
  const [menu, setMenu] = useState<number | null>(null);
  const [adding, setAdding] = useState<Track[] | null>(null);
  const playingId = current(music)?.id;
  const discs = album && new Set(tracks.map((t) => t.disc ?? 1)).size > 1;
  const setFav = (i: number, fav: boolean) => onChange?.(tracks.map((t, j) => (j === i ? { ...t, favorite: fav } : t)));

  return (
    <>
      <table className="tracks">
        <thead>
          <tr>
            <th className="num">#</th>
            <th>Title</th>
            {!album && <th className="hide-narrow">Album</th>}
            <th className="num" aria-label="Length">
              <ClockIcon aria-hidden />
            </th>
            <th />
          </tr>
        </thead>
        <tbody>
          {tracks.map((t, i) => {
            const discHead = discs && (i === 0 || (tracks[i - 1].disc ?? 1) !== (t.disc ?? 1));
            const isCurrent = t.id === playingId;
            return [
              discHead && (
                <tr key={`disc-${t.disc}`} className="disc">
                  <td colSpan={album ? 4 : 5}>Disc {t.disc ?? 1}</td>
                </tr>
              ),
              <tr key={t.entryId ?? `${t.id}-${i}`} className={isCurrent ? "current" : t.fileId ? "" : "missing"}>
                <td className="num">
                  <button
                    className="icon-btn play-num"
                    aria-label={isCurrent && music.playing ? `Pause ${t.title}` : `Play ${t.title}`}
                    disabled={!t.fileId}
                    onClick={() => (isCurrent ? toggle() : playTracks(tracks, i))}
                  >
                    <span className="n">{album ? (t.number ?? i + 1) : i + 1}</span>
                    <span className="p">{isCurrent && music.playing ? <PauseIcon weight="fill" aria-hidden /> : <PlayIcon weight="fill" aria-hidden />}</span>
                  </button>
                </td>
                <td className="title-cell">
                  <div className="t">{t.title}</div>
                  <div className="muted small">
                    {t.artists.map((a, j) => (
                      <span key={a}>
                        {j > 0 && ", "}
                        {a === t.artistName ? <Link to={`/item/${t.artistId}`}>{a}</Link> : a}
                      </span>
                    ))}
                  </div>
                </td>
                {!album && (
                  <td className="hide-narrow">
                    <Link to={`/item/${t.albumId}`} className="muted">
                      {t.albumTitle}
                    </Link>
                  </td>
                )}
                <td className="num muted">{t.runtimeMs ? clock(t.runtimeMs) : ""}</td>
                <td className="row-tools">
                  <Heart track={t} onChange={(f) => setFav(i, f)} />
                  <div className="menu-wrap">
                    <button className="icon-btn" aria-label={`More for ${t.title}`} aria-expanded={menu === i} onClick={() => setMenu(menu === i ? null : i)}>
                      <DotsThreeIcon aria-hidden />
                    </button>
                    {menu === i && (
                      <div className="menu" role="menu" onMouseLeave={() => setMenu(null)}>
                        <button role="menuitem" onClick={() => (playNext([t]), setMenu(null))}>
                          Play next
                        </button>
                        <button role="menuitem" onClick={() => (addToQueue([t]), setMenu(null))}>
                          Add to queue
                        </button>
                        <button role="menuitem" onClick={() => (setAdding([t]), setMenu(null))}>
                          Add to playlist…
                        </button>
                        {!album && (
                          <button role="menuitem" onClick={() => navigate(`/item/${t.albumId}`)}>
                            Go to album
                          </button>
                        )}
                        <button role="menuitem" onClick={() => navigate(`/item/${t.artistId}`)}>
                          Go to artist
                        </button>
                        {onMove && i > 0 && (
                          <button role="menuitem" onClick={() => (onMove(i, i - 1), setMenu(null))}>
                            Move up
                          </button>
                        )}
                        {onMove && i < tracks.length - 1 && (
                          <button role="menuitem" onClick={() => (onMove(i, i + 1), setMenu(null))}>
                            Move down
                          </button>
                        )}
                        {onRemove && (
                          <button role="menuitem" className="danger" onClick={() => (onRemove(t), setMenu(null))}>
                            Remove from playlist
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                </td>
              </tr>,
            ];
          })}
        </tbody>
      </table>
      {adding && <AddToPlaylistDialog itemIds={adding.map((t) => t.id)} onClose={() => setAdding(null)} />}
    </>
  );
}

// ── adding to playlists ──────────────────────────────────────────────────

export function AddToPlaylistDialog({ itemIds, onClose }: { itemIds: string[]; onClose: () => void }) {
  const [lists, setLists] = useState<Playlist[] | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [done, setDone] = useState("");
  useEffect(() => {
    api.get<Playlist[]>("/api/v1/playlists").then(setLists).catch((e) => setError(errText(e)));
  }, []);

  async function add(p: Playlist) {
    try {
      const r = await api.post<Playlist>(`/api/v1/playlists/${p.id}/entries`, { itemIds });
      setDone(`Added to ${r.name}.`);
      window.setTimeout(onClose, 700);
    } catch (e) {
      setError(errText(e));
    }
  }
  async function create(e: FormEvent) {
    e.preventDefault();
    try {
      const r = await api.post<Playlist>("/api/v1/playlists", { name, itemIds });
      setDone(`Made ${r.name}.`);
      window.setTimeout(onClose, 700);
    } catch (e) {
      setError(errText(e));
    }
  }
  return (
    <Backdrop onClose={onClose}>
      <div className="modal panel" role="dialog" aria-modal="true" aria-labelledby="atp-title">
        <h2 id="atp-title">Add to playlist</h2>
        <Alert>{error}</Alert>
        <Alert kind="ok">{done}</Alert>
        {lists === null ? (
          <p className="muted">Loading…</p>
        ) : (
          <ul className="list compact">
            {lists.map((p) => (
              <li key={p.id}>
                <button className="link" onClick={() => void add(p)}>
                  {p.name}
                </button>
                <span className="muted small">{songsLine(p.count, p.durationMs)}</span>
              </li>
            ))}
          </ul>
        )}
        <form className="inline-form" onSubmit={create}>
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="New playlist" aria-label="New playlist name" maxLength={200} />
          <button className="primary" disabled={!name.trim()}>
            Make playlist
          </button>
          <button type="button" onClick={onClose}>
            Close
          </button>
        </form>
      </div>
    </Backdrop>
  );
}

// ── a music library ──────────────────────────────────────────────────────

type View = "albums" | "artists" | "tracks";

export function MusicLibrary({ lib, view, genre }: { lib: Library; view: View; genre: string }) {
  const [sort, setSort] = useState(() => localStorage.getItem(`muncher.sort.${lib.id}.${view}`) ?? (view === "albums" ? "added" : "title"));
  const [cards, setCards] = useState<Card[] | null>(null);
  const [tracks, setTracks] = useState<Track[] | null>(null);
  const [total, setTotal] = useState(0);
  const [genres, setGenres] = useState<{ name: string; items: number }[]>([]);
  const [error, setError] = useState("");

  useEffect(() => {
    setSort(localStorage.getItem(`muncher.sort.${lib.id}.${view}`) ?? (view === "albums" ? "added" : "title"));
  }, [lib.id, view]);

  const load = useCallback(
    (offset = 0) => {
      const q = `/api/v1/libraries/${lib.id}/music/${view}?sort=${sort}&limit=${PAGE}&offset=${offset}` + (genre ? `&genre=${encodeURIComponent(genre)}` : "");
      if (view === "tracks") {
        api
          .get<{ total: number; items: Track[] }>(q)
          .then((r) => {
            setTotal(r.total);
            setTracks((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
          })
          .catch((e) => setError(errText(e)));
      } else {
        api
          .get<{ total: number; items: Card[] }>(q)
          .then((r) => {
            setTotal(r.total);
            setCards((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
          })
          .catch((e) => setError(errText(e)));
      }
    },
    [lib.id, view, sort, genre],
  );
  useEffect(() => {
    setCards(null);
    setTracks(null);
    load(0);
  }, [load]);
  useEffect(() => {
    api
      .get<{ name: string; items: number }[]>(`/api/v1/libraries/${lib.id}/genres`)
      .then(setGenres)
      .catch(() => undefined);
  }, [lib.id]);
  useLiveEvent<{ libraryId: string }>("library.updated", (e) => e.libraryId === lib.id && load(0));

  const base = `/library/${lib.id}`;
  const go = (v: View, g = genre) => navigate(`${base}?view=${v}${g ? `&genre=${encodeURIComponent(g)}` : ""}`, true);
  const shown = view === "tracks" ? (tracks?.length ?? 0) : (cards?.length ?? 0);
  const loaded = view === "tracks" ? tracks !== null : cards !== null;

  async function playAll(shuffle: boolean) {
    try {
      const r = await api.get<{ total: number; items: Track[] }>(
        `/api/v1/libraries/${lib.id}/music/tracks?sort=${shuffle ? "random" : "title"}&limit=500` + (genre ? `&genre=${encodeURIComponent(genre)}` : ""),
      );
      playTracks(r.items, 0, false);
    } catch (e) {
      setError(errText(e));
    }
  }

  return (
    <>
      <div className="page-head">
        <h1>{lib.name}</h1>
        <span className="muted">
          {count(lib.counts.albums, "album")}, {count(lib.counts.tracks, "song")}
        </span>
        <span className="spacer" />
        <button className="primary small" onClick={() => void playAll(true)} disabled={lib.counts.tracks === 0}>
          Shuffle all
        </button>
      </div>
      <nav className="tabs" aria-label="Music">
        {(["albums", "artists", "tracks"] as View[]).map((v) => (
          <a
            key={v}
            href={`${base}?view=${v}`}
            className={view === v ? "tab active" : "tab"}
            aria-current={view === v ? "page" : undefined}
            onClick={(e) => {
              e.preventDefault();
              go(v);
            }}
          >
            {v === "albums" ? "Albums" : v === "artists" ? "Artists" : "Songs"}
          </a>
        ))}
        <span className="spacer" />
        {(genres.length > 0 || genre) && (
          <label className="sort">
            <span className="muted small">Genre</span>
            <select value={genre} onChange={(e) => go(view, e.target.value)}>
              <option value="">All</option>
              {genres.map((g) => (
                <option key={g.name} value={g.name}>
                  {g.name} ({g.items})
                </option>
              ))}
            </select>
          </label>
        )}
        <label className="sort">
          <span className="muted small">Sort</span>
          <select
            value={sort}
            onChange={(e) => {
              localStorage.setItem(`muncher.sort.${lib.id}.${view}`, e.target.value);
              setSort(e.target.value);
            }}
          >
            <option value="title">Name</option>
            <option value="added">Recently added</option>
            {view !== "artists" && <option value="year">Year</option>}
            <option value="played">Recently played</option>
          </select>
        </label>
      </nav>
      <Alert>{error}</Alert>
      {!loaded ? (
        <p className="muted">Loading…</p>
      ) : shown === 0 ? (
        <p className="muted">Nothing here yet. If the library was just added, its first scan is still running.</p>
      ) : view === "tracks" ? (
        <TrackTable tracks={tracks!} onChange={setTracks} />
      ) : (
        <AlbumGrid cards={cards!} />
      )}
      {loaded && shown < total && (
        <div className="actions center-row">
          <button onClick={() => load(shown)}>Show more</button>
        </div>
      )}
    </>
  );
}

// ── album and artist pages ───────────────────────────────────────────────

export function AdminTools({ item, onChanged }: { item: ItemDetail; onChanged: () => void }) {
  const [dialog, setDialog] = useState<"edit" | "art" | null>(null);
  const [note, setNote] = useState("");
  async function refresh() {
    try {
      await api.post(`/api/v1/admin/items/${item.id}/refresh`);
      setNote("Fetching metadata. The page updates when it is done.");
    } catch (e) {
      setNote(errText(e));
    }
  }
  return (
    <>
      <button className="small" onClick={() => setDialog("edit")}>
        Edit
      </button>
      <button className="small" onClick={() => setDialog("art")}>
        Artwork
      </button>
      <button className="small" onClick={() => void refresh()}>
        Refresh metadata
      </button>
      {note && <span className="muted small">{note}</span>}
      {dialog === "edit" && <EditDialog item={item} onClose={() => setDialog(null)} onSaved={onChanged} />}
      {dialog === "art" && <ArtworkDialog item={item} onClose={() => setDialog(null)} onChanged={onChanged} />}
    </>
  );
}

export function MusicItem({ item, isAdmin, reload }: { item: ItemDetail; isAdmin: boolean; reload: () => void }) {
  const [tracks, setTracks] = useState<Track[] | null>(null);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  const [fav, setFav] = useState(!!item.userData.favorite);

  useEffect(() => {
    if (item.kind === "track" && item.album) navigate(`/item/${item.album.id}`, true);
  }, [item]);
  const loadTracks = useCallback(() => {
    api
      .get<Track[]>(`/api/v1/items/${item.id}/tracks`)
      .then(setTracks)
      .catch((e) => setError(errText(e)));
  }, [item.id]);
  useEffect(loadTracks, [loadTracks]);

  const totalMs = useMemo(() => (tracks ?? []).reduce((s, t) => s + (t.runtimeMs ?? 0), 0), [tracks]);
  if (item.kind === "track") return <p className="muted">Loading…</p>;
  const isAlbum = item.kind === "album";

  async function flipFav() {
    const f = !fav;
    setFav(f);
    await api.post(`/api/v1/items/${item.id}/favorite`, { favorite: f }).catch(() => setFav(!f));
  }

  return (
    <>
      {item.backdropId && (
        <div className="backdrop" aria-hidden>
          <img src={imageUrl(item.backdropId)} alt="" />
        </div>
      )}
      <div className={isAlbum ? "detail music" : "detail music artist"}>
        <Poster title={item.title} imageId={item.posterId} square />
        <div className="detail-body">
          <div className="muted small upper">{isAlbum ? "Album" : "Artist"}</div>
          <h1>{item.title}</h1>
          <div className="muted">
            {isAlbum && item.artist && (
              <>
                <Link to={`/item/${item.artist.id}`}>{item.artist.title}</Link>
                {" · "}
              </>
            )}
            {[isAlbum ? item.year : undefined, tracks ? songsLine(tracks.length, totalMs) : ""].filter(Boolean).join(" · ")}
          </div>
          {item.genres && item.genres.length > 0 && (
            <div className="chips">
              {item.genres.map((g) => (
                <span key={g} className="chip">
                  {g}
                </span>
              ))}
            </div>
          )}
          {item.overview && <p className="overview">{item.overview}</p>}
          <div className="actions">
            <button className="primary" disabled={!tracks?.length} onClick={() => tracks && playTracks(tracks)}>
              <PlayIcon weight="fill" aria-hidden /> Play
            </button>
            <button disabled={!tracks?.length} onClick={() => tracks && playTracks(tracks, 0, true)}>
              Shuffle
            </button>
            <button disabled={!tracks?.length} onClick={() => tracks && addToQueue(tracks)}>
              Add to queue
            </button>
            <button onClick={() => setAdding(true)}>Add to playlist…</button>
            <button className={fav ? "fav on" : "fav"} aria-pressed={fav} onClick={() => void flipFav()} title="Favourite">
              <HeartIcon weight={fav ? "fill" : "bold"} aria-hidden />
            </button>
          </div>
          {isAdmin && (
            <div className="actions">
              <AdminTools item={item} onChanged={reload} />
            </div>
          )}
        </div>
      </div>
      <Alert>{error}</Alert>
      {!isAlbum && item.children && item.children.length > 0 && (
        <section className="row">
          <h2>Albums</h2>
          <AlbumGrid cards={item.children} />
        </section>
      )}
      {tracks === null ? (
        <p className="muted">Loading…</p>
      ) : (
        <section>
          {!isAlbum && <h2>Songs</h2>}
          <TrackTable tracks={tracks} album={isAlbum} onChange={setTracks} />
        </section>
      )}
      {adding && <AddToPlaylistDialog itemIds={[item.id]} onClose={() => setAdding(false)} />}
    </>
  );
}

// ── playlists ────────────────────────────────────────────────────────────

export function PlaylistsPage() {
  const [lists, setLists] = useState<Playlist[] | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api.get<Playlist[]>("/api/v1/playlists").then(setLists).catch((e) => setError(errText(e)));
  }, []);
  useEffect(load, [load]);

  async function create(e: FormEvent) {
    e.preventDefault();
    try {
      const p = await api.post<Playlist>("/api/v1/playlists", { name });
      navigate(`/playlist/${p.id}`);
    } catch (e) {
      setError(errText(e));
    }
  }

  return (
    <>
      <div className="page-head">
        <h1>Playlists</h1>
        <span className="spacer" />
        <form className="inline-form" onSubmit={create}>
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="New playlist" aria-label="New playlist name" maxLength={200} />
          <button className="primary" disabled={!name.trim()}>
            Make playlist
          </button>
        </form>
      </div>
      <Alert>{error}</Alert>
      {lists === null ? (
        <p className="muted">Loading…</p>
      ) : lists.length === 0 ? (
        <p className="muted">No playlists yet. Make one here, or add songs to one from an album.</p>
      ) : (
        <div className="grid">
          {lists.map((p) => (
            <Link key={p.id} to={`/playlist/${p.id}`} className="card-link" title={p.name}>
              <div className="card-art">
                <PlaylistCover ids={p.posterIds} name={p.name} />
              </div>
              <div className="card-title">{p.name}</div>
              <div className="card-sub muted">{songsLine(p.count, p.durationMs)}</div>
            </Link>
          ))}
        </div>
      )}
    </>
  );
}

export function PlaylistPage({ id }: { id: string }) {
  const [p, setP] = useState<Playlist | null>(null);
  const [error, setError] = useState("");
  const [renaming, setRenaming] = useState(false);
  const [name, setName] = useState("");
  const load = useCallback(() => {
    api
      .get<Playlist>(`/api/v1/playlists/${id}`)
      .then(setP)
      .catch((e) => setError(errText(e)));
  }, [id]);
  useEffect(load, [load]);

  const act = async (fn: () => Promise<Playlist | void>) => {
    setError("");
    try {
      const r = await fn();
      if (r) setP(r);
      else load();
    } catch (e) {
      setError(errText(e));
    }
  };

  if (error && !p) return <Alert>{error}</Alert>;
  if (!p) return <p className="muted">Loading…</p>;
  const tracks = p.tracks ?? [];

  function move(from: number, to: number) {
    const ids = tracks.map((t) => t.entryId!);
    const [x] = ids.splice(from, 1);
    ids.splice(to, 0, x);
    void act(() => api.put<Playlist>(`/api/v1/playlists/${id}/order`, { entryIds: ids }));
  }
  async function remove() {
    if (!confirm(`Delete the playlist ${p!.name}? The songs stay in the library.`)) return;
    try {
      await api.del(`/api/v1/playlists/${id}`);
      navigate("/playlists", true);
    } catch (e) {
      setError(errText(e));
    }
  }

  return (
    <>
      <div className="detail music">
        <PlaylistCover ids={p.posterIds} name={p.name} />
        <div className="detail-body">
          <div className="muted small upper">Playlist</div>
          {renaming ? (
            <form
              className="inline-form"
              onSubmit={(e) => {
                e.preventDefault();
                void act(() => api.patch<Playlist>(`/api/v1/playlists/${id}`, { name })).then(() => setRenaming(false));
              }}
            >
              <input value={name} onChange={(e) => setName(e.target.value)} aria-label="Playlist name" maxLength={200} autoFocus />
              <button className="primary" disabled={!name.trim()}>
                Save
              </button>
              <button type="button" onClick={() => setRenaming(false)}>
                Cancel
              </button>
            </form>
          ) : (
            <h1>{p.name}</h1>
          )}
          <div className="muted">{songsLine(p.count, p.durationMs)}</div>
          <div className="actions">
            <button className="primary" disabled={!tracks.length} onClick={() => playTracks(tracks)}>
              <PlayIcon weight="fill" aria-hidden /> Play
            </button>
            <button disabled={!tracks.length} onClick={() => playTracks(tracks, 0, true)}>
              Shuffle
            </button>
            <button
              onClick={() => {
                setName(p.name);
                setRenaming(true);
              }}
            >
              Rename
            </button>
            <button className="danger" onClick={() => void remove()}>
              Delete
            </button>
          </div>
        </div>
      </div>
      <Alert>{error}</Alert>
      {tracks.length === 0 ? (
        <p className="muted">This playlist is empty. Add songs from an album or the Songs list.</p>
      ) : (
        <TrackTable
          tracks={tracks}
          onChange={(ts) => setP({ ...p, tracks: ts })}
          onMove={move}
          onRemove={(t) => void act(() => api.del(`/api/v1/playlists/${id}/entries/${t.entryId}`))}
        />
      )}
    </>
  );
}

// ── the player bar ───────────────────────────────────────────────────────

export function MusicBar() {
  const m = useMusic();
  const [queueOpen, setQueueOpen] = useState(false);
  const t = current(m);
  if (!t) return null;
  const dur = m.durationMs || t.runtimeMs || 0;
  return (
    <div className="music-bar" role="region" aria-label="Music player">
      <div className="mb-now">
        <Poster title={t.albumTitle || t.title} imageId={t.posterId} square />
        <div className="mb-text">
          <Link to={`/item/${t.albumId}`} className="mb-title">
            {t.title}
          </Link>
          <Link to={`/item/${t.artistId}`} className="muted small">
            {t.artists.join(", ") || t.artistName}
          </Link>
        </div>
      </div>
      <div className="mb-center">
        <div className="mb-controls">
          <button className={m.shuffle ? "icon-btn on" : "icon-btn"} aria-pressed={m.shuffle} aria-label="Shuffle" title="Shuffle" onClick={() => setShuffle(!m.shuffle)}>
            <ShuffleIcon aria-hidden />
          </button>
          <button className="icon-btn" aria-label="Previous" title="Previous" onClick={previous}>
            <SkipBackIcon weight="fill" aria-hidden />
          </button>
          <button className="icon-btn big" aria-label={m.playing ? "Pause" : "Play"} onClick={toggle}>
            {m.buffering && m.playing ? <CircleNotchIcon className="spin" aria-hidden /> : m.playing ? <PauseIcon weight="fill" aria-hidden /> : <PlayIcon weight="fill" aria-hidden />}
          </button>
          <button className="icon-btn" aria-label="Next" title="Next" onClick={next}>
            <SkipForwardIcon weight="fill" aria-hidden />
          </button>
          <button
            className={m.repeat !== "off" ? "icon-btn on" : "icon-btn"}
            aria-label={`Repeat: ${m.repeat}`}
            title={m.repeat === "one" ? "Repeat this song" : m.repeat === "all" ? "Repeat the queue" : "Repeat off"}
            onClick={cycleRepeat}
          >
            {m.repeat === "one" ? <RepeatOnceIcon aria-hidden /> : <RepeatIcon aria-hidden />}
          </button>
        </div>
        <div className="mb-seek">
          <span className="muted small">{clock(m.positionMs)}</span>
          <input
            type="range"
            min={0}
            max={Math.max(1, dur)}
            step={1000}
            value={Math.min(m.positionMs, dur)}
            aria-label="Position"
            aria-valuetext={`${clock(m.positionMs)} of ${clock(dur)}`}
            onChange={(e) => seek(Number(e.target.value))}
          />
          <span className="muted small">{dur ? clock(dur) : ""}</span>
        </div>
        {m.error && (
          <div className="mb-error" role="alert">
            {m.error}
          </div>
        )}
      </div>
      <div className="mb-right">
        {m.converted && (
          <span className="muted small" title="This browser cannot play the file as it is, so the server converts it">
            converted
          </span>
        )}
        <input
          type="range"
          className="mb-volume"
          min={0}
          max={1}
          step={0.05}
          value={m.volume}
          aria-label="Volume"
          onChange={(e) => setVolume(Number(e.target.value))}
        />
        <button className={queueOpen ? "icon-btn on" : "icon-btn"} aria-expanded={queueOpen} aria-label="Queue" title="Queue" onClick={() => setQueueOpen(!queueOpen)}>
          <QueueIcon aria-hidden />
        </button>
      </div>
      {queueOpen && (
        <div className="queue panel" role="dialog" aria-label="Queue">
          <div className="panel-head">
            <h2>Queue</h2>
            <span className="muted small">{count(m.queue.length, "song")}</span>
            <button className="small" onClick={() => (clearQueue(), setQueueOpen(false))}>
              Clear
            </button>
            <button className="small" onClick={() => setQueueOpen(false)}>
              Close
            </button>
          </div>
          <ol className="queue-list">
            {m.queue.map((q, i) => (
              <li key={`${q.id}-${i}`} className={i === m.index ? "current" : i < m.index ? "past" : ""}>
                <button className="link grow" onClick={() => jump(i)}>
                  <span>{q.title}</span> <span className="muted small">{q.artists.join(", ") || q.artistName}</span>
                </button>
                <span className="muted small">{q.runtimeMs ? clock(q.runtimeMs) : ""}</span>
                <button className="icon-btn" aria-label={`Remove ${q.title} from the queue`} onClick={() => removeAt(i)}>
                  <XIcon aria-hidden />
                </button>
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  );
}
