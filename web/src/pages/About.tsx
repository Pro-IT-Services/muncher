import { Logo } from "../components";

type Credit = { name: string; url: string; gives: string; note?: string };

/** Where Muncher's data comes from. TMDb's terms ask for their notice in an
 *  About or credits part of the app, so it is here rather than on every page. */
const CREDITS: Credit[] = [
  {
    name: "TMDb",
    url: "https://www.themoviedb.org/",
    gives: "Movie and TV details, people and artwork.",
    note: "This product uses the TMDb API but is not endorsed or certified by TMDb.",
  },
  { name: "OMDb", url: "https://www.omdbapi.com/", gives: "IMDb, Rotten Tomatoes and Metacritic ratings, when the server has a key." },
  { name: "fanart.tv", url: "https://fanart.tv/", gives: "Logos, banners and extra artwork, when the server has a key." },
  { name: "MusicBrainz", url: "https://musicbrainz.org/", gives: "Artist, album and song details." },
  { name: "Cover Art Archive", url: "https://coverartarchive.org/", gives: "Album covers." },
  {
    name: "GeoNames",
    url: "https://www.geonames.org/",
    gives: "Place names for photos, looked up on the server without going online.",
    note: "Licensed under CC BY 4.0.",
  },
];

export function AboutPage({ version }: { version: string }) {
  return (
    <div className="about">
      <header className="about-head">
        <Logo size={44} />
        <p className="muted">Version {version}</p>
      </header>
      <p>Your own server for movies, shows, music, books and photos.</p>
      <h2>Credits</h2>
      <p className="muted">Book details come from the books themselves. The rest comes from these services:</p>
      <ul className="credits">
        {CREDITS.map((c) => (
          <li key={c.name}>
            <a href={c.url} target="_blank" rel="noopener noreferrer">
              {c.name}
            </a>
            <span>{c.gives}</span>
            {c.note && <span className="muted small">{c.note}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}
