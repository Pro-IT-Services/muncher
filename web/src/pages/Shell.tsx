import { useCallback, useEffect, useState } from "react";
import { api, type Library, type SystemInfo, type User } from "../api";
import { Logo } from "../components";
import { closeEvents, useLiveEvent } from "../events";
import { Link, match, navigate, useLocation } from "../router";
import { Home } from "./Home";
import { LibraryPage } from "./Library";
import { ItemPage } from "./Item";
import { Player } from "./Player";
import { AccountPage } from "./Account";
import { AdminPage } from "./AdminPage";
import { CollectionPage, PersonPage, SearchBox, SearchPage } from "./Browse";
import { LinkPage } from "./Link";
import { NotificationBell } from "./Notifications";
import { ManagePage } from "./Manage";
import { DiscoverHome, DiscoverTitlePage, useRequestLimits } from "./Discover";
import { RequestsPage } from "./Requests";
import { IssuePage, IssuesPage } from "./Issues";
import { MusicBar, PlaylistPage, PlaylistsPage } from "./Music";
import { initMusic, resetMusic, useMusic } from "../music";
import { BookBar, Reader } from "./Books";
import { initBook, resetBook, useBook } from "../audiobook";

export function Shell(props: { info: SystemInfo; user: User; onSignedOut: () => void; onUserChanged: () => void }) {
  const { user } = props;
  const isAdmin = user.role === "owner" || user.role === "admin";
  const { path, search } = useLocation();
  const params = new URLSearchParams(search);
  const [libraries, setLibraries] = useState<Library[]>([]);
  const limits = useRequestLimits();
  const requests = !!limits?.enabled;
  const discover = requests && !!limits?.canRequest;
  useEffect(() => initMusic(user.id), [user.id]);
  useEffect(() => void initBook(user.id), [user.id]);
  const music = useMusic();
  const book = useBook();
  // One player bar at a time: the one last started.
  const [lastAudio, setLastAudio] = useState<"music" | "book">("music");
  useEffect(() => {
    const on = (e: Event) => setLastAudio((e as CustomEvent).detail === "book" ? "book" : "music");
    window.addEventListener("muncher:audio", on);
    return () => window.removeEventListener("muncher:audio", on);
  }, []);
  const showBook = !!book.book && (lastAudio === "book" || music.index < 0);
  const showMusic = music.index >= 0 && !showBook;
  const hasMusic = libraries.some((l) => l.kind === "music");
  const hasBooks = libraries.some((l) => l.kind === "book");
  const hasPhotos = libraries.some((l) => l.kind === "photo");

  const loadLibraries = useCallback(() => {
    api.get<Library[]>("/api/v1/libraries").then(setLibraries).catch(() => undefined);
  }, []);
  useEffect(loadLibraries, [loadLibraries]);
  useLiveEvent("library.updated", loadLibraries);
  useLiveEvent("resync", loadLibraries);

  async function signOut() {
    closeEvents();
    resetMusic();
    resetBook();
    await api.post("/api/v1/auth/logout").catch(() => undefined);
    navigate("/", true);
    props.onSignedOut();
  }

  // The player takes the whole window.
  const play = match("/play/:id", path);
  if (play) return <Player itemId={play.id} />;
  const read = match("/read/:id", path);
  if (read) return <Reader key={read.id} fileId={read.id} />;

  let page;
  let m: Record<string, string> | null;
  if ((m = match("/library/:id", path)))
    page = (
      <LibraryPage
        key={m.id}
        id={m.id}
        libraries={libraries}
        genre={params.get("genre") ?? ""}
        view={params.get("view") ?? ""}
        album={params.get("album") ?? ""}
        place={params.get("place") ?? ""}
        isAdmin={isAdmin}
      />
    );
  else if (match("/playlists", path)) page = <PlaylistsPage />;
  else if ((m = match("/playlist/:id", path))) page = <PlaylistPage key={m.id} id={m.id} />;
  else if ((m = match("/admin/library/:id", path)) && isAdmin) page = <ManagePage key={m.id} id={m.id} libraries={libraries} />;
  else if ((m = match("/item/:id", path))) page = <ItemPage key={m.id} id={m.id} isAdmin={isAdmin} />;
  else if ((m = match("/person/:id", path))) page = <PersonPage key={m.id} id={m.id} />;
  else if ((m = match("/collection/:id", path))) page = <CollectionPage key={m.id} id={m.id} />;
  else if (match("/search", path)) page = <SearchPage query={params.get("q") ?? ""} />;
  else if (match("/account", path)) page = <AccountPage user={user} onChanged={props.onUserChanged} />;
  else if (match("/link", path)) page = <LinkPage />;
  else if (match("/admin", path) && isAdmin) page = <AdminPage me={user} libraries={libraries} />;
  else if (match("/discover", path))
    page = <DiscoverHome list={params.get("list") ?? "trending"} query={params.get("q") ?? ""} />;
  else if ((m = match("/discover/:type/:id", path)))
    page = <DiscoverTitlePage key={path} mediaType={m.type} tmdbId={m.id} isAdmin={isAdmin} />;
  else if (match("/requests", path))
    page = <RequestsPage isAdmin={isAdmin} status={params.get("status") ?? "open"} mine={params.get("mine") === "1"} />;
  else if (match("/issues", path)) page = <IssuesPage isAdmin={isAdmin} status={params.get("status") ?? "open"} />;
  else if ((m = match("/issues/:id", path))) page = <IssuePage key={m.id} id={m.id} isAdmin={isAdmin} />;
  else page = <Home libraries={libraries} isAdmin={isAdmin} />;

  return (
    <div className={showMusic || showBook ? "shell with-player" : "shell"}>
      <header className="topbar">
        <Link to="/" className="plain">
          <Logo size={28} />
        </Link>
        <nav className="nav">
          <Link to="/" className={path === "/" ? "active" : ""}>
            Home
          </Link>
          {libraries.map((l) => (
            <Link key={l.id} to={`/library/${l.id}`} className={path === `/library/${l.id}` ? "active" : ""}>
              {l.name}
            </Link>
          ))}
          {hasMusic && (
            <Link to="/playlists" className={path.startsWith("/playlist") ? "active" : ""}>
              Playlists
            </Link>
          )}
          {discover && (
            <Link to="/discover" className={path.startsWith("/discover") ? "active" : ""}>
              Discover
            </Link>
          )}
        </nav>
        <span className="spacer" />
        <SearchBox initial={path === "/search" ? (params.get("q") ?? "") : ""} />
        {requests && (
          <Link to="/requests" className={path === "/requests" ? "nav-btn active" : "nav-btn"}>
            Requests
          </Link>
        )}
        {isAdmin && (
          <Link to="/issues" className={path.startsWith("/issues") ? "nav-btn active" : "nav-btn"}>
            Problems
          </Link>
        )}
        <NotificationBell />
        {isAdmin && (
          <Link to="/admin" className={path === "/admin" ? "nav-btn active" : "nav-btn"}>
            Server
          </Link>
        )}
        <Link to="/account" className={path === "/account" ? "nav-btn active" : "nav-btn"}>
          {user.displayName || user.username}
        </Link>
        <button onClick={() => void signOut()}>Sign out</button>
      </header>
      <main className="content">{page}</main>
      {showMusic && <MusicBar />}
      {showBook && <BookBar />}
      <footer className="muted footnote">
        Muncher {props.info.version} · Metadata and artwork from{" "}
        <a href="https://www.themoviedb.org/" target="_blank" rel="noopener noreferrer">
          TMDb
        </a>
        . This product uses the TMDb API but is not endorsed or certified by TMDb.
        {hasBooks && " Book details come from the books themselves."}
        {hasPhotos && " Place names from GeoNames (geonames.org), CC BY 4.0."}
        {hasMusic && (
          <>
            {" "}
            Music data from{" "}
            <a href="https://musicbrainz.org/" target="_blank" rel="noopener noreferrer">
              MusicBrainz
            </a>{" "}
            and the{" "}
            <a href="https://coverartarchive.org/" target="_blank" rel="noopener noreferrer">
              Cover Art Archive
            </a>
            .
          </>
        )}
      </footer>
    </div>
  );
}
