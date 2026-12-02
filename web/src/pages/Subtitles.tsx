import { useEffect, useState, type FormEvent } from "react";
import { api, type ItemDetail, type SubtitleResult, type SubtitleSettings } from "../api";
import { Alert, Backdrop, Field, ask } from "../components";
import { count } from "../format";
import { t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** The OpenSubtitles account used to download subtitles. */
export function SubtitlesPanel() {
  const [s, setS] = useState<SubtitleSettings | null>(null);
  const [key, setKey] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [languages, setLanguages] = useState("");
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);

  const apply = (v: SubtitleSettings) => {
    setS(v);
    setUsername(v.username);
    setLanguages(v.languages.join(", "));
  };
  useEffect(() => {
    api
      .get<SubtitleSettings>("/api/v1/admin/settings/subtitles")
      .then(apply)
      .catch((e) => setError(message(e)));
  }, []);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNote("");
    const body: Record<string, unknown> = {
      username,
      languages: languages
        .split(/[\s,]+/)
        .map((l) => l.trim())
        .filter(Boolean),
    };
    if (key.trim()) body.apiKey = key.trim();
    if (password) body.password = password;
    try {
      apply(await api.put<SubtitleSettings>("/api/v1/admin/settings/subtitles", body));
      setKey("");
      setPassword("");
      setNote(t("Saved."));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  async function forget() {
    if (!(await ask(t("Remove the OpenSubtitles key and password?")))) return;
    try {
      apply(await api.put<SubtitleSettings>("/api/v1/admin/settings/subtitles", { apiKey: "", password: "", username: "", languages: s?.languages ?? [] }));
      setNote(t("Removed."));
    } catch (e) {
      setError(message(e));
    }
  }

  if (!s) return <Alert>{error}</Alert>;
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Subtitle downloads")}</h2>
        {s.hasKey && s.hasPassword ? (
          <span className="badge ok-badge">{t("OpenSubtitles set up")}</span>
        ) : (
          <span className="badge muted-badge">{t("Not set up")}</span>
        )}
      </div>
      <p className="muted small">
        {t("Download subtitles from")}{" "}
        <a href="https://www.opensubtitles.com/" target="_blank" rel="noopener noreferrer">
          OpenSubtitles.com
        </a>{" "}
        {t(
          "into managed libraries. You need a free account and an API consumer key (your profile → API consumers). Free accounts can download a limited number of subtitles a day. The key and password are stored encrypted and never shown again.",
        )}
      </p>
      <form onSubmit={submit}>
        <div className="grid2">
          <Field label={s.hasKey ? t("Replace the API key") : t("API key")}>
            <input
              type="password"
              value={key}
              onChange={(e) => setKey(e.target.value)}
              autoComplete="off"
              spellCheck={false}
              placeholder={s.hasKey ? t("••••••••  (leave empty to keep)") : ""}
            />
          </Field>
          <Field label={t("Languages")} hint={t("Searched by default, e.g. sk, cs, en")}>
            <input value={languages} onChange={(e) => setLanguages(e.target.value)} placeholder="en" />
          </Field>
          <Field label={t("Username")}>
            <input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
          <Field label={s.hasPassword ? t("Replace the password") : t("Password")}>
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="new-password"
              placeholder={s.hasPassword ? t("••••••••  (leave empty to keep)") : ""}
            />
          </Field>
        </div>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy}>
            {t("Save")}
          </button>
          {(s.hasKey || s.hasPassword) && (
            <button type="button" className="danger" onClick={() => void forget()}>
              {t("Remove account")}
            </button>
          )}
        </div>
      </form>
    </section>
  );
}

/** Search OpenSubtitles for one movie or episode and save a subtitle next to it. */
export function SubtitleDialog({ item, onClose }: { item: ItemDetail; onClose: () => void }) {
  const [lang, setLang] = useState("");
  const [results, setResults] = useState<SubtitleResult[] | null>(null);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState<number | "search" | null>(null);

  async function search(e?: FormEvent) {
    e?.preventDefault();
    setBusy("search");
    setError("");
    try {
      setResults(await api.get<SubtitleResult[]>(`/api/v1/admin/items/${item.id}/subtitles${lang ? `?language=${encodeURIComponent(lang)}` : ""}`));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(null);
    }
  }
  useEffect(() => {
    void search(); // once on open, with the default languages
  }, []);

  async function download(r: SubtitleResult) {
    setBusy(r.fileId);
    setError("");
    setNote("");
    try {
      await api.post(`/api/v1/admin/items/${item.id}/subtitles`, { fileId: r.fileId, language: r.language, forced: r.forced });
      setNote(
        t("Saving the {language} subtitle next to the file. It shows up in the player in a moment; undo it from the library's Manage page.", {
          language: r.language.toUpperCase(),
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(null);
    }
  }

  return (
    <Backdrop onClose={onClose}>
      <div className="card modal modal-wide" onClick={(e) => e.stopPropagation()} role="dialog" aria-label={t("Find subtitles")}>
        <h2>{t("Find subtitles for {title}", { title: item.title })}</h2>
        <form className="inline-form" onSubmit={search}>
          <label>
            <span className="muted small">{t("Language")}</span>{" "}
            <input value={lang} onChange={(e) => setLang(e.target.value.toLowerCase())} maxLength={3} size={4} placeholder={t("default")} />
          </label>
          <button disabled={busy !== null}>{busy === "search" ? t("Searching…") : t("Search")}</button>
        </form>
        <Alert>{error}</Alert>
        <Alert kind="ok">{note}</Alert>
        {results && results.length === 0 && <p className="muted">{t("No subtitles found.")}</p>}
        {results && results.length > 0 && (
          <ul className="list compact">
            {results.map((r) => (
              <li key={r.fileId}>
                <div className="grow">
                  <span className="badge muted-badge">{r.language.toUpperCase()}</span>{" "}
                  {r.hashMatch && <span className="badge ok-badge">{t("Made for this file")}</span>}{" "}
                  <span className="path">{r.release || t("No release name")}</span>
                  <div className="muted small">
                    {[count(r.downloads, "download"), r.hearingImpaired ? t("for the hard of hearing") : "", r.forced ? t("foreign parts only") : ""]
                      .filter(Boolean)
                      .join(" · ")}
                  </div>
                </div>
                <button className="small" disabled={busy !== null} onClick={() => void download(r)}>
                  {busy === r.fileId ? t("Saving…") : t("Download")}
                </button>
              </li>
            ))}
          </ul>
        )}
        <div className="actions">
          <span className="spacer" />
          <button onClick={onClose}>{t("Close")}</button>
        </div>
      </div>
    </Backdrop>
  );
}
