import { useCallback, useEffect, useState } from "react";
import { api, type Library, type SystemInfo, type User } from "../api";
import { closeEvents, useLiveEvent } from "../events";
import { match, navigate, useLocation } from "../router";
import { AskHost } from "../components";
import { Home } from "./Home";
import { LibraryPage } from "./Library";
import { ItemPage } from "./Item";
import { Player } from "./Player";
import { AccountPage } from "./Account";
import { AdminPage } from "./AdminPage";
import { CollectionPage, PersonPage, SearchPage } from "./Browse";
import { LinkPage } from "./Link";
import { AboutPage } from "./About";
import { TopBar, type NavItem } from "./TopBar";
import { LanguagePrompt } from "./LanguagePrompt";
import { ManagePage } from "./Manage";
import { DiscoverHome, DiscoverTitlePage, useRequestLimits } from "./Discover";
import { RequestsPage } from "./Requests";
import { WatchlistPage } from "./Watchlist";
import { IssuePage, IssuesPage } from "./Issues";
import { MusicBar, PlaylistPage, PlaylistsPage } from "./Music";
import { initMusic, resetMusic, useMusic } from "../music";
import { BookBar, Reader } from "./Books";
import { initBook, resetBook, useBook } from "../audiobook";
import { t } from "../i18n";
import { features } from "../features";
import { shown, type Place } from "../nav";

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
  if (play)
    return (
      <>
        <Player key={play.id} itemId={play.id} isAdmin={isAdmin} />
        <AskHost />
      </>
    );
  const read = match("/read/:id", path);
  if (read) return <Reader key={read.id} fileId={read.id} />;


  // Every place the bar can show, in the usual order; each person arranges
  // and hides them (Account), and admins switch some off for everyone.
  const f = features();
  const places: Place[] = [
    { id: "home", to: "/", label: t("Home"), active: path === "/" },
    ...libraries.map((l) => ({ id: `library:${l.id}`, to: `/library/${l.id}`, label: l.name, active: path === `/library/${l.id}` })),
  ];
  if (hasMusic && f.playlists) places.push({ id: "playlists", to: "/playlists", label: t("Playlists"), active: path.startsWith("/playlist") });
  places.push({ id: "watchlist", to: "/watchlist", label: t("Watchlist"), active: path === "/watchlist" });
  if (discover) places.push({ id: "discover", to: "/discover", label: t("Discover"), active: path.startsWith("/discover") });
  if (requests) places.push({ id: "requests", to: "/requests", label: t("Requests"), active: path === "/requests" });
  if (isAdmin && f.issues) places.push({ id: "issues", to: "/issues", label: t("Problems"), active: path.startsWith("/issues") });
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
  else if (match("/playlists", path) && f.playlists) page = <PlaylistsPage />;
  else if ((m = match("/playlist/:id", path)) && f.playlists) page = <PlaylistPage key={m.id} id={m.id} />;
  else if ((m = match("/admin/library/:id", path)) && isAdmin) page = <ManagePage key={m.id} id={m.id} libraries={libraries} />;
  else if ((m = match("/item/:id", path))) page = <ItemPage key={m.id} id={m.id} isAdmin={isAdmin} />;
  else if ((m = match("/person/:id", path))) page = <PersonPage key={m.id} id={m.id} />;
  else if ((m = match("/collection/:id", path))) page = <CollectionPage key={m.id} id={m.id} />;
  else if (match("/watchlist", path)) page = <WatchlistPage />;
  else if (match("/search", path)) page = <SearchPage query={params.get("q") ?? ""} />;
  else if (match("/account", path)) page = <AccountPage user={user} places={places} onChanged={props.onUserChanged} />;
  else if (match("/link", path)) page = <LinkPage />;
  else if (match("/about", path)) page = <AboutPage version={props.info.version} />;
  else if (match("/admin", path) && isAdmin) page = <AdminPage me={user} libraries={libraries} section="overview" />;
  else if ((m = match("/admin/:section", path)) && isAdmin)
    page = <AdminPage key="server" me={user} libraries={libraries} section={m.section} />;
  else if (match("/discover", path))
    page = <DiscoverHome list={params.get("list") ?? "trending"} query={params.get("q") ?? ""} />;
  else if ((m = match("/discover/:type/:id", path)))
    page = <DiscoverTitlePage key={path} mediaType={m.type} tmdbId={m.id} isAdmin={isAdmin} />;
  else if (match("/requests", path))
    page = <RequestsPage isAdmin={isAdmin} status={params.get("status") ?? "open"} mine={params.get("mine") === "1"} />;
  else if (match("/issues", path) && f.issues) page = <IssuesPage isAdmin={isAdmin} status={params.get("status") ?? "open"} />;
  else if ((m = match("/issues/:id", path)) && f.issues) page = <IssuePage key={m.id} id={m.id} isAdmin={isAdmin} />;
  else page = <Home libraries={libraries} isAdmin={isAdmin} />;

  const nav: NavItem[] = shown(places, user.nav);
  const account: NavItem[] = [{ to: "/account", label: t("Account"), active: path === "/account" }];
  if (isAdmin) account.push({ to: "/admin", label: t("Server"), active: path === "/admin" || path.startsWith("/admin/") });
  account.push({ to: "/about", label: t("About Muncher"), active: path === "/about" });

  return (
    <div className={showMusic || showBook ? "shell with-player" : "shell"}>
      <TopBar items={nav} account={account} userName={user.displayName || user.username} search={path === "/search" ? (params.get("q") ?? "") : ""} onSignOut={() => void signOut()} />
      <main className="content">{page}</main>
      {!user.language && <LanguagePrompt onChosen={props.onUserChanged} />}
      {showMusic && <MusicBar />}
      {showBook && <BookBar />}
      <AskHost />
    </div>
  );
}
