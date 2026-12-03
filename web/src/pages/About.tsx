import { Logo } from "../components";
import { N_, t } from "../i18n";

/** Where this version's source code is. */
const SOURCE = "https://github.com/Pro-IT-Services/muncher";

/** gives is translated where shown; note (TMDb's required notice) and licence names stay in English. */
type Credit = { name: string; url: string; gives: string; note?: string; licence?: string };

/** Where Muncher's data comes from. TMDb's terms ask for their notice in an
 *  About or credits part of the app, so it is here rather than on every page. */
const CREDITS: Credit[] = [
  {
    name: "TMDb",
    url: "https://www.themoviedb.org/",
    gives: N_("Movie and TV details, people and artwork."),
    note: "This product uses the TMDb API but is not endorsed or certified by TMDb.",
  },
  { name: "OMDb", url: "https://www.omdbapi.com/", gives: N_("IMDb, Rotten Tomatoes and Metacritic ratings, when the server has a key.") },
  { name: "fanart.tv", url: "https://fanart.tv/", gives: N_("Logos, banners and extra artwork, when the server has a key.") },
  { name: "MusicBrainz", url: "https://musicbrainz.org/", gives: N_("Artist, album and song details.") },
  { name: "Cover Art Archive", url: "https://coverartarchive.org/", gives: N_("Album covers.") },
  {
    name: "GeoNames",
    url: "https://www.geonames.org/",
    gives: N_("Place names for photos, looked up on the server without going online."),
    licence: "CC BY 4.0",
  },
];

export function AboutPage({ version }: { version: string }) {
  return (
    <div className="about">
      <header className="about-head">
        <Logo size={44} />
        <p className="muted">{t("Version {version}", { version })}</p>
      </header>
      <p>{t("Your own server for movies, shows, music, books and photos.")}</p>
      {/* The AGPL's "Appropriate Legal Notices" and the offer of the source (its section 13), in English like TMDb's notice.
          A modified version must point SOURCE at its own source code. */}
      <p className="muted small">
        Copyright © 2026 Pro IT Services. Muncher is free software under the{" "}
        <a href={`${SOURCE}/blob/main/LICENSE`} target="_blank" rel="noopener noreferrer">
          GNU Affero General Public License, version 3 or later
        </a>
        , and comes with no warranty.{" "}
        <a href={SOURCE} target="_blank" rel="noopener noreferrer">
          Source code
        </a>
      </p>
      <h2>{t("Credits")}</h2>
      <p className="muted">{t("Book details come from the books themselves. The rest comes from these services:")}</p>
      <ul className="credits">
        {CREDITS.map((c) => (
          <li key={c.name}>
            <a href={c.url} target="_blank" rel="noopener noreferrer">
              {c.name}
            </a>
            <span>{t(c.gives)}</span>
            {c.note && <span className="muted small">{c.note}</span>}
            {c.licence && <span className="muted small">{t("Licensed under {licence}.", { licence: c.licence })}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}
