import { useEffect, useState, type FormEvent } from "react";
import { api, type Features } from "../api";
import { Alert } from "../components";
import { reloadApp } from "../features";
import { t } from "../i18n";
import { Link } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** Optional parts of Muncher, switched on or off for everyone. */
export function FeaturesPanel() {
  const [f, setF] = useState<Features | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  useEffect(() => {
    api
      .get<Features>("/api/v1/admin/settings/features")
      .then(setF)
      .catch((e) => setError(message(e)));
  }, []);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!f) return;
    setError("");
    setNote("");
    try {
      setF(await api.put<Features>("/api/v1/admin/settings/features", f));
      setNote(t("Saved."));
      reloadApp(); // the bar and pages follow at once
    } catch (err) {
      setError(message(err));
    }
  }

  if (!f) return <Alert>{error}</Alert>;
  return (
    <section className="panel">
      <h2>{t("Features")}</h2>
      <p className="muted small">
        {t("A part switched off disappears for everyone from the top bar and the web app. What it holds is kept, and comes back when you switch it on again.")}
      </p>
      <form onSubmit={save}>
        <label className="check">
          <input type="checkbox" checked={f.issues} onChange={(e) => setF({ ...f, issues: e.target.checked })} />
          <span>
            <strong>{t("Problem reports")}</strong> · {t("People report a wrong picture, sound, subtitles or details, and you answer them.")}
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={f.playlists} onChange={(e) => setF({ ...f, playlists: e.target.checked })} />
          <span>
            <strong>{t("Playlists")}</strong> · {t("People make their own lists of songs.")}
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={f.recommendations} onChange={(e) => setF({ ...f, recommendations: e.target.checked })} />
          <span>
            <strong>{t("Recommendations")}</strong> ·{" "}
            {t("Each person gets picks from the libraries on Home, and More like this on titles, from what they watched. Worked out on this server; nothing is sent anywhere.")}
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={!!f.watchOrderList} onChange={(e) => setF({ ...f, watchOrderList: e.target.checked })} />
          <span>
            <strong>{t("Full watch order on anime pages")}</strong> ·{" "}
            {t("Every series, film and special of the story, also the ones not in the library. The default for everyone; each person can choose otherwise in their account.")}
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={f.adminTwoFactor !== false} onChange={(e) => setF({ ...f, adminTwoFactor: e.target.checked })} />
          <span>
            <strong>{t("Administrators need two-factor sign-in")}</strong> ·{" "}
            {t("Admins must turn on two-factor sign-in before they can use the admin pages. Only the owner can change this.")}
          </span>
        </label>
        <p className="muted small">
          {t("Requests and Discover are switched on and off with the other request settings:")} <Link to="/admin/requests">{t("Requests")}</Link>
        </p>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary">{t("Save")}</button>
        </div>
      </form>
    </section>
  );
}
