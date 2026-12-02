import { useState } from "react";
import { api } from "../api";
import { Alert, Backdrop } from "../components";
import { LANGUAGES, language, setLanguage, t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** Asks a user who has not chosen a language yet for one (their first sign-in). */
export function LanguagePrompt({ onChosen }: { onChosen: () => void }) {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  async function choose(code: string) {
    setBusy(code);
    setError("");
    try {
      await setLanguage(code);
      await api.patch("/api/v1/me", { language: code });
      onChosen();
    } catch (e) {
      setError(message(e));
      setBusy("");
    }
  }

  return (
    <Backdrop onClose={() => void choose(language())}>
      <div className="card modal language-prompt" role="dialog" aria-modal="true" aria-labelledby="language-title">
        <h2 id="language-title">{t("Choose your language")}</h2>
        <p className="muted">{t("Muncher shows its menus, and titles and descriptions where they are translated, in this language. You can change it later under Account.")}</p>
        <div className="language-grid">
          {LANGUAGES.map((l) => (
            <button
              key={l.code}
              lang={l.code}
              className={l.code === language() ? "language-choice current" : "language-choice"}
              disabled={busy !== ""}
              onClick={() => void choose(l.code)}
            >
              <strong>{l.name}</strong>
              {l.name !== l.english && <span className="muted small">{l.english}</span>}
            </button>
          ))}
        </div>
        <Alert>{error}</Alert>
      </div>
    </Backdrop>
  );
}
