import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowSquareOutIcon, ArrowsOutIcon, CaretLeftIcon, CaretRightIcon, FolderIcon, HeartIcon, InfoIcon, PauseIcon, PlayIcon, XIcon } from "@phosphor-icons/react";
import { createPortal } from "react-dom";
import { api, type ItemDetail, type Library } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { clock } from "../media";
import { count } from "../format";
import { intlLocale, t } from "../i18n";
import { Link, navigate } from "../router";

// Photos: a photo library's timeline, albums, places, videos and
// favourites, and the viewer.

export type PhotoCard = {
  id: string;
  kind: "photo" | "homevideo";
  title: string;
  takenAt: string;
  width?: number;
  height?: number;
  format?: string;
  durationMs?: number;
  favorite: boolean;
  albumId?: string;
  v: string;
};

type Album = { id: string; title: string; count: number; albums: number; coverId?: string; coverV?: string };
type Place = { country: string; countryCode: string; region: string; city: string; count: number; coverId: string };
type Detail = {
  photo: PhotoCard;
  file?: { id: string; size: number; name: string; container: string };
  exif?: { camera: string; lens: string; exposure: string; aperture?: number; iso?: number; focalMm?: number };
  place?: { latitude: number; longitude: number; altitude?: number; city: string; region: string; country: string };
  albums: { id: string; title: string }[];
};

const PAGE = 300;
const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));
export const photoURL = (id: string, size: "thumb" | "view" | "original", v = "") =>
  `/api/v1/photos/${encodeURIComponent(id)}/${size}${v ? `?v=${v}` : ""}`;

function monthName(m: string): string {
  const [y, mo] = m.split("-").map(Number);
  if (!y || !mo) return t("Undated");
  return new Date(y, mo - 1, 1).toLocaleDateString(intlLocale(), { year: "numeric", month: "long" });
}

function takenText(s: string): string {
  if (!s) return "";
  const d = new Date(s); // local time as the camera kept it
  return isNaN(d.getTime()) ? s : d.toLocaleString(intlLocale(), { dateStyle: "long", timeStyle: "short" });
}

function Thumb({ p, onOpen }: { p: PhotoCard; onOpen: () => void }) {
  return (
    <button className="photo-cell" onClick={onOpen} title={`${p.title} · ${takenText(p.takenAt)}`} aria-label={p.title}>
      <img src={photoURL(p.id, "thumb", p.v)} alt="" loading="lazy" decoding="async" />
      {p.kind === "homevideo" && <span className="photo-badge">
          <PlayIcon weight="fill" aria-hidden /> {p.durationMs ? clock(p.durationMs) : ""}
        </span>}
      {p.favorite && <span className="photo-fav">
          <HeartIcon weight="fill" aria-hidden />
        </span>}
    </button>
  );
}

/** Loads photos page by page as the list scrolls into view. */
function usePhotos(query: string) {
  const [items, setItems] = useState<PhotoCard[] | null>(null);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState("");
  const loading = useRef(false);
  const load = useCallback(
    (offset: number) => {
      if (loading.current) return;
      loading.current = true;
      api
        .get<{ total: number; items: PhotoCard[] }>(`${query}${query.includes("?") ? "&" : "?"}limit=${PAGE}&offset=${offset}`)
        .then((r) => {
          setTotal(r.total);
          setItems((cur) => (offset === 0 ? r.items : [...(cur ?? []), ...r.items]));
        })
        .catch((e) => setError(errText(e)))
        .finally(() => (loading.current = false));
    },
    [query],
  );
  useEffect(() => {
    setItems(null);
    load(0);
  }, [load]);
  const more = useCallback(() => items && items.length < total && load(items.length), [items, total, load]);
  return { items, total, error, more, reload: () => load(0), setItems };
}

/** A sentinel that asks for more when it comes near the screen. */
function LoadMore({ onMore }: { onMore: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && onMore(), { rootMargin: "800px" });
    io.observe(el);
    return () => io.disconnect();
  }, [onMore]);
  return <div ref={ref} style={{ height: 1 }} />;
}

/** Photos in a grid, under month headings when grouped. */
function PhotoGrid({ items, grouped, onOpen }: { items: PhotoCard[]; grouped: boolean; onOpen: (i: number) => void }) {
  if (!grouped)
    return (
      <div className="photo-grid">
        {items.map((p, i) => (
          <Thumb key={p.id} p={p} onOpen={() => onOpen(i)} />
        ))}
      </div>
    );
  const groups: { month: string; start: number; items: PhotoCard[] }[] = [];
  items.forEach((p, i) => {
    const m = p.takenAt.slice(0, 7);
    if (!groups.length || groups[groups.length - 1].month !== m) groups.push({ month: m, start: i, items: [] });
    groups[groups.length - 1].items.push(p);
  });
  return (
    <>
      {groups.map((g) => (
        <section key={g.month + g.start} className="photo-month">
          <h2>{monthName(g.month)}</h2>
          <div className="photo-grid">
            {g.items.map((p, j) => (
              <Thumb key={p.id} p={p} onOpen={() => onOpen(g.start + j)} />
            ))}
          </div>
        </section>
      ))}
    </>
  );
}

/** A list of photos with its viewer. */
function PhotoList({ query, grouped, empty }: { query: string; grouped: boolean; empty: string }) {
  const { items, total, error, more, setItems } = usePhotos(query);
  const [open, setOpen] = useState<number | null>(null);
  if (error) return <Alert>{error}</Alert>;
  if (!items) return <p className="muted">{t("Loading…")}</p>;
  if (items.length === 0) return <p className="muted">{empty}</p>;
  return (
    <>
      <p className="muted small">
        {count(total, "item")}
      </p>
      <PhotoGrid items={items} grouped={grouped} onOpen={setOpen} />
      {items.length < total && <LoadMore onMore={more} />}
      {open !== null && (
        <Viewer
          items={items}
          index={open}
          onIndex={(i) => {
            setOpen(i);
            if (i >= items.length - 5) more();
          }}
          onClose={() => setOpen(null)}
          onFavorite={(id, fav) => setItems(items.map((p) => (p.id === id ? { ...p, favorite: fav } : p)))}
        />
      )}
    </>
  );
}

// ── the library ──────────────────────────────────────────────────────────

type View = "timeline" | "albums" | "places" | "videos" | "favorites";

export function PhotosLibrary({ lib, view, album, place }: { lib: Library; view: View; album: string; place: string }) {
  const base = `/library/${lib.id}`;
  const labels: Record<View, string> = { timeline: t("Timeline"), albums: t("Albums"), places: t("Places"), videos: t("Videos"), favorites: t("Favourites") };
  const [stamp, setStamp] = useState(0);
  useLiveEvent<{ libraryId: string }>("library.updated", (e) => e.libraryId === lib.id && setStamp(stamp + 1));
  const q = `/api/v1/libraries/${lib.id}/photos`;
  return (
    <>
      <div className="page-head">
        <h1>{lib.name}</h1>
        <span className="muted">
          {count(lib.counts.photos, "photo")}
          {lib.counts.homeVideos > 0 && `, ${count(lib.counts.homeVideos, "video")}`}
        </span>
        <span className="spacer" />
      </div>
      <nav className="tabs" aria-label={t("Photos")}>
        {(Object.keys(labels) as View[]).map((v) => (
          <a
            key={v}
            href={`${base}?view=${v}`}
            className={view === v ? "tab active" : "tab"}
            aria-current={view === v ? "page" : undefined}
            onClick={(e) => {
              e.preventDefault();
              navigate(`${base}?view=${v}`);
            }}
          >
            {labels[v]}
          </a>
        ))}
      </nav>
      <div key={stamp}>
        {view === "timeline" && <PhotoList query={q} grouped empty={t("No photos yet. If the library was just added, its first scan is still running.")} />}
        {view === "videos" && <VideoList libraryId={lib.id} />}
        {view === "favorites" && <PhotoList query={`${q}?favorites=true`} grouped={false} empty={t("No favourites yet: open a photo and mark it as a favourite.")} />}
        {view === "albums" && <Albums lib={lib} album={album} />}
        {view === "places" && <Places lib={lib} place={place} />}
      </div>
    </>
  );
}

function VideoList({ libraryId }: { libraryId: string }) {
  const { items, error, more, total } = usePhotos(`/api/v1/libraries/${libraryId}/photos?kind=video`);
  if (error) return <Alert>{error}</Alert>;
  if (!items) return <p className="muted">{t("Loading…")}</p>;
  if (items.length === 0) return <p className="muted">{t("No videos.")}</p>;
  return (
    <>
      <div className="photo-grid wide">
        {items.map((p) => (
          <Thumb key={p.id} p={p} onOpen={() => navigate(`/play/${p.id}`)} />
        ))}
      </div>
      {items.length < total && <LoadMore onMore={more} />}
    </>
  );
}

function AlbumGrid({ albums, href }: { albums: Album[]; href: (a: Album) => string }) {
  return (
    <div className="grid">
      {albums.map((a) => (
        <Link key={a.id} to={href(a)} className="card-link" title={a.title}>
          <div className="card-art album-art">
            {a.coverId ? <img src={photoURL(a.coverId, "thumb", a.coverV)} alt="" loading="lazy" /> : <FolderIcon className="album-empty" aria-hidden />}
          </div>
          <div className="card-title">{a.title}</div>
          <div className="card-sub muted">
            {[a.count ? count(a.count, "item") : "", a.albums ? count(a.albums, "album") : ""]
              .filter(Boolean)
              .join(" · ")}
          </div>
        </Link>
      ))}
    </div>
  );
}

function Albums({ lib, album }: { lib: Library; album: string }) {
  const [albums, setAlbums] = useState<Album[] | null>(null);
  const [crumbs, setCrumbs] = useState<{ id: string; title: string }[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    setAlbums(null);
    api
      .get<Album[]>(`/api/v1/libraries/${lib.id}/albums${album ? `?parent=${album}` : ""}`)
      .then(setAlbums)
      .catch((e) => setError(errText(e)));
    if (!album) return setCrumbs([]);
    // The album's path, from its first photo's details or the album itself.
    api
      .get<ItemDetail>(`/api/v1/items/${album}`)
      .then((d) => setCrumbs([{ id: d.id, title: d.title }]))
      .catch(() => setCrumbs([]));
  }, [lib.id, album]);
  const base = `/library/${lib.id}?view=albums`;
  return (
    <>
      {album && (
        <div className="crumbs muted">
          <Link to={base}>{t("Albums")}</Link>
          {crumbs.map((c) => (
            <span key={c.id}>
              {" › "}
              {c.title}
            </span>
          ))}
        </div>
      )}
      <Alert>{error}</Alert>
      {albums === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : (
        albums.length > 0 && <AlbumGrid albums={albums} href={(a) => `${base}&album=${a.id}`} />
      )}
      {album && (
        <section className="row">
          <PhotoList query={`/api/v1/libraries/${lib.id}/photos?album=${album}`} grouped={false} empty={albums?.length ? "" : t("This album is empty.")} />
        </section>
      )}
      {!album && albums?.length === 0 && <p className="muted">{t("No albums: photos in folders show up here, a folder an album.")}</p>}
    </>
  );
}

function Places({ lib, place }: { lib: Library; place: string }) {
  const [places, setPlaces] = useState<Place[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api
      .get<Place[]>(`/api/v1/libraries/${lib.id}/places`)
      .then(setPlaces)
      .catch((e) => setError(errText(e)));
  }, [lib.id]);
  const byCountry = useMemo(() => {
    const m = new Map<string, Place[]>();
    for (const p of places ?? []) m.set(p.country, [...(m.get(p.country) ?? []), p]);
    return [...m.entries()];
  }, [places]);
  const base = `/library/${lib.id}?view=places`;
  if (place) {
    const [country, region, city] = place.split("|");
    const q = new URLSearchParams({ country, ...(region ? { region } : {}), ...(city ? { city } : {}) });
    return (
      <>
        <div className="crumbs muted">
          <Link to={base}>{t("Places")}</Link> › {[city, region, country].filter(Boolean).join(", ")}
        </div>
        <PhotoList query={`/api/v1/libraries/${lib.id}/photos?${q}`} grouped empty={t("No photos here.")} />
      </>
    );
  }
  if (error) return <Alert>{error}</Alert>;
  if (!places) return <p className="muted">{t("Loading…")}</p>;
  if (places.length === 0) return <p className="muted">{t("No places yet: photos with a GPS position show up here.")}</p>;
  return (
    <>
      {byCountry.map(([country, list]) => (
        <section key={country} className="row">
          <h2>
            {country} <span className="muted small">{list.reduce((s, p) => s + p.count, 0)}</span>
          </h2>
          <div className="grid">
            {list.map((p) => (
              <Link
                key={`${p.region}|${p.city}`}
                to={`${base}&place=${encodeURIComponent(`${p.country}|${p.region}|${p.city}`)}`}
                className="card-link"
                title={p.city || p.region}
              >
                <div className="card-art album-art">
                  <img src={photoURL(p.coverId, "thumb")} alt="" loading="lazy" />
                </div>
                <div className="card-title">{p.city || p.region || p.country}</div>
                <div className="card-sub muted">
                  {[p.city ? p.region : "", count(p.count, "photo")].filter(Boolean).join(" · ")}
                </div>
              </Link>
            ))}
          </div>
        </section>
      ))}
      <p className="muted small">{t("Place names from GeoNames (geonames.org), CC BY 4.0.")}</p>
    </>
  );
}

// ── the viewer ───────────────────────────────────────────────────────────

export function Viewer(props: {
  items: PhotoCard[];
  index: number;
  onIndex: (i: number) => void;
  onClose: () => void;
  onFavorite?: (id: string, fav: boolean) => void;
}) {
  const { items, index, onIndex, onClose } = props;
  const p = items[index];
  const [info, setInfo] = useState(() => localStorage.getItem("muncher.photo.info") === "1");
  const [detail, setDetail] = useState<Detail | null>(null);
  const [playing, setPlaying] = useState(false);
  const [fav, setFav] = useState(p?.favorite ?? false);
  const next = useCallback(() => index < items.length - 1 && onIndex(index + 1), [index, items.length, onIndex]);
  const prev = useCallback(() => index > 0 && onIndex(index - 1), [index, onIndex]);

  useEffect(() => setFav(p?.favorite ?? false), [p]);
  useEffect(() => {
    if (!info || !p) return;
    setDetail(null);
    api
      .get<Detail>(`/api/v1/items/${p.id}/photo`)
      .then(setDetail)
      .catch(() => undefined);
  }, [info, p]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "ArrowRight") next();
      else if (e.key === "ArrowLeft") prev();
      else if (e.key === "Escape") onClose();
      else if (e.key === "i") setInfo((v) => !v);
      else if (e.key === " ") {
        e.preventDefault();
        setPlaying((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [next, prev, onClose]);
  // The slideshow: a photo every five seconds, stopping at the end.
  useEffect(() => {
    if (!playing) return;
    const timer = window.setTimeout(() => (index < items.length - 1 ? next() : setPlaying(false)), 5000);
    return () => window.clearTimeout(timer);
  }, [playing, index, items.length, next]);
  useEffect(() => localStorage.setItem("muncher.photo.info", info ? "1" : "0"), [info]);
  if (!p) return null;
  const following = items[index + 1];

  async function toggleFav() {
    const f = !fav;
    setFav(f);
    props.onFavorite?.(p.id, f);
    await api.post(`/api/v1/items/${p.id}/favorite`, { favorite: f }).catch(() => setFav(!f));
  }

  // On the page itself, above the bars: the content area is a stacking
  // context of its own.
  return createPortal(
    <div className="viewer" role="dialog" aria-modal="true" aria-label={p.title}>
      <div className="viewer-bar">
        <button className="icon-btn" onClick={onClose} aria-label={t("Close")}>
          <XIcon aria-hidden />
        </button>
        <span className="viewer-title">
          {p.title} <span className="muted small">{takenText(p.takenAt)}</span>
        </span>
        <span className="spacer" />
        <span className="muted small">
          {index + 1} / {items.length}
        </span>
        <button className={fav ? "icon-btn on" : "icon-btn"} onClick={() => void toggleFav()} aria-pressed={fav} aria-label={t("Favourite")} title={t("Favourite")}>
          <HeartIcon weight={fav ? "fill" : "bold"} aria-hidden />
        </button>
        <button className={playing ? "icon-btn on" : "icon-btn"} onClick={() => setPlaying(!playing)} aria-pressed={playing} title={t("Slideshow (space)")}>
          {playing ? <PauseIcon weight="fill" aria-hidden /> : <PlayIcon weight="fill" aria-hidden />} {t("Slideshow")}
        </button>
        <button className={info ? "icon-btn on" : "icon-btn"} onClick={() => setInfo(!info)} aria-pressed={info} title={t("Details (i)")} aria-label={t("Details")}>
          <InfoIcon aria-hidden />
        </button>
        <a className="icon-btn" href={photoURL(p.id, "original", p.v)} target="_blank" rel="noopener" title={t("Full size")} aria-label={t("Full size")}>
          <ArrowsOutIcon aria-hidden />
        </a>
      </div>
      <div className="viewer-body">
        <button className="viewer-nav prev" onClick={prev} disabled={index === 0} aria-label={t("Previous")}>
          <CaretLeftIcon aria-hidden />
        </button>
        <div className="viewer-stage">
          {p.kind === "homevideo" ? (
            <button className="viewer-video" onClick={() => navigate(`/play/${p.id}`)} aria-label={t("Play {title}", { title: p.title })}>
              <img src={photoURL(p.id, "view", p.v)} alt="" />
              <span className="viewer-play">
                <PlayIcon weight="fill" aria-hidden />
              </span>
            </button>
          ) : (
            <img key={p.id} src={photoURL(p.id, "view", p.v)} alt={p.title} />
          )}
          {following && <link rel="prefetch" href={photoURL(following.id, "view", following.v)} />}
        </div>
        <button className="viewer-nav next" onClick={next} disabled={index >= items.length - 1} aria-label={t("Next")}>
          <CaretRightIcon aria-hidden />
        </button>
        {info && (
          <aside className="viewer-info">
            {!detail ? (
              <p className="muted">{t("Loading…")}</p>
            ) : (
              <dl>
                <dt>{t("Taken")}</dt>
                <dd>{takenText(detail.photo.takenAt) || t("Unknown")}</dd>
                {detail.albums.length > 0 && (
                  <>
                    <dt>{t("Album")}</dt>
                    <dd>{detail.albums.map((a) => a.title).join(" › ")}</dd>
                  </>
                )}
                {detail.photo.width && (
                  <>
                    <dt>{t("Size")}</dt>
                    <dd>
                      {detail.photo.width} × {detail.photo.height}
                      {detail.photo.format ? ` · ${detail.photo.format.toUpperCase()}` : ""}
                    </dd>
                  </>
                )}
                {detail.exif?.camera && (
                  <>
                    <dt>{t("Camera")}</dt>
                    <dd>{detail.exif.camera}</dd>
                  </>
                )}
                {detail.exif?.lens && (
                  <>
                    <dt>{t("Lens")}</dt>
                    <dd>{detail.exif.lens}</dd>
                  </>
                )}
                {(detail.exif?.exposure || detail.exif?.aperture || detail.exif?.iso) && (
                  <>
                    <dt>{t("Exposure")}</dt>
                    <dd>
                      {[
                        detail.exif.exposure && `${detail.exif.exposure} s`,
                        detail.exif.aperture && `ƒ/${detail.exif.aperture}`,
                        detail.exif.focalMm && `${detail.exif.focalMm} mm`,
                        detail.exif.iso && `ISO ${detail.exif.iso}`,
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </dd>
                  </>
                )}
                {detail.place && (
                  <>
                    <dt>{t("Place")}</dt>
                    <dd>
                      {[detail.place.city, detail.place.region, detail.place.country].filter(Boolean).join(", ") || t("Unknown")}
                      <br />
                      <a
                        href={`https://www.openstreetmap.org/?mlat=${detail.place.latitude}&mlon=${detail.place.longitude}#map=14/${detail.place.latitude}/${detail.place.longitude}`}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="small"
                      >
                        {detail.place.latitude.toFixed(5)}, {detail.place.longitude.toFixed(5)} <ArrowSquareOutIcon aria-hidden />
                      </a>
                    </dd>
                  </>
                )}
                {detail.file && (
                  <>
                    <dt>{t("File")}</dt>
                    <dd>
                      {detail.file.name} ·{" "}
                      {detail.file.size < 1048576 ? `${Math.max(1, Math.round(detail.file.size / 1024))} KB` : `${(detail.file.size / 1048576).toFixed(1)} MB`}
                      <br />
                      <a href={`/api/v1/files/${detail.file.id}/download`} download className="small">
                        {t("Download the original")}
                      </a>
                    </dd>
                  </>
                )}
              </dl>
            )}
          </aside>
        )}
      </div>
    </div>,
    document.body,
  );
}

/** A photo or home video opened on its own (from search): its picture and details. */
export function PhotoItem({ item }: { item: ItemDetail }) {
  const [card, setCard] = useState<PhotoCard | null>(null);
  useEffect(() => {
    if (item.kind === "photoalbum") {
      navigate(`/library/${item.libraryId}?view=albums&album=${item.id}`, true);
      return;
    }
    api
      .get<Detail>(`/api/v1/items/${item.id}/photo`)
      .then((d) => setCard(d.photo))
      .catch(() => undefined);
  }, [item]);
  if (!card) return <p className="muted">{t("Loading…")}</p>;
  return <Viewer items={[card]} index={0} onIndex={() => undefined} onClose={() => history.back()} />;
}
