import "./polyfills";
import { createRoot } from "react-dom/client";
import { AppProvider } from "./app";
import { startNav } from "./nav";
import { onTv, registerKeys } from "./platform";
import { PlayerScreen } from "./player/Player";
import { HomeScreen } from "./screens/Home";
import { ItemScreen } from "./screens/Item";
import { LibraryScreen } from "./screens/Library";
import { PersonScreen } from "./screens/Person";
import { SearchScreen } from "./screens/Search";
import { SignInScreen } from "./screens/SignIn";
import "./styles.css";

registerKeys();
startNav();

// A TV shows the 1920 × 1080 page as it is; a desktop browser scales it to the window.
if (!onTv) {
  const fit = () => {
    const z = Math.min(window.innerWidth / 1920, window.innerHeight / 1080);
    (document.documentElement.style as unknown as Record<string, string>).zoom = String(z);
  };
  fit();
  window.addEventListener("resize", fit);
}

createRoot(document.getElementById("root")!).render(
  <AppProvider>
    {(route) => {
      // Each screen is keyed by its place in the history, so it starts fresh when shown again.
      switch (route.name) {
        case "signin":
          return <SignInScreen key="signin" message={route.message} />;
        case "home":
          return <HomeScreen key="home" />;
        case "search":
          return <SearchScreen key="search" />;
        case "person":
          return <PersonScreen key={`person-${route.id}`} id={route.id} />;
        case "library":
          return <LibraryScreen key={`library-${route.id}`} id={route.id} title={route.title} />;
        case "item":
          return <ItemScreen key={`item-${route.id}`} id={route.id} />;
        case "play":
          return <PlayerScreen key={`play-${route.id}`} id={route.id} startMs={route.startMs} versionId={route.versionId} audio={route.audio} subtitle={route.subtitle} />;
      }
    }}
  </AppProvider>,
);
