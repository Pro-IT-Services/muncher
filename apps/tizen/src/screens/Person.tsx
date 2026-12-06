import type { Person } from "../api";
import { CardView, Rail, useApp, useData, useRestoreFocus } from "../app";
import { useImage } from "../images";
import { watchable } from "../search";
import { initials } from "./Search";

/** A person: their photo, birthday and story, then the titles here they are in. */
export function PersonScreen({ id }: { id: string }) {
  const { api, go } = useApp();
  const { data: person, error } = useData<Person>(`person/${id}`, () => api.person(id));
  const src = useImage(api.imageUrl(person?.imageId), api.token);
  const cards = (person?.items ?? []).filter((c) => watchable.indexOf(c.kind) >= 0);
  useRestoreFocus(cards.length > 0);
  const born = bornOn(person?.birthday);

  return (
    <>
      <Rail current="" />
      <div className="screen" data-main="" data-group="main">
        <div className="library person-page">
          {error && <p className="body error">Can't load this person: {error}</p>}
          {person && (
            <div className="person-head">
              <div className="face">{src ? <img src={src} alt="" /> : initials(person.name)}</div>
              <div className="about">
                <h1 className="page-heading">{person.name}</h1>
                {born && <div className="caption">{born}</div>}
                {person.biography && <p className="body bio">{person.biography}</p>}
              </div>
            </div>
          )}
          {person && cards.length === 0 && <p className="body">No titles here yet.</p>}
          <div className="grid" data-scroll-y="40" data-group="grid">
            {cards.map((c, i) => (
              <CardView
                key={c.id}
                card={c}
                image={api.imageUrl(c.posterId)}
                focusKey={c.id}
                isDefault={i === 0}
                onOpen={() => go({ name: "item", id: c.id })}
              />
            ))}
          </div>
        </div>
      </div>
    </>
  );
}

/** "Born 3 May 1970" from a date (the time, if any, is ignored). */
function bornOn(birthday?: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(birthday ?? "");
  if (!m) return "";
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
  return `Born ${d.toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" })}`;
}
