import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type SystemInfo, type User } from "./api";
import { browserLanguage, setLanguage, t, useLanguage } from "./i18n";
import { setFeatures } from "./features";
import { Setup } from "./pages/Setup";
import { Login } from "./pages/Login";
import { Shell } from "./pages/Shell";

type State =
  | { kind: "loading" }
  | { kind: "error"; message: string }
  | { kind: "setup"; info: SystemInfo }
  | { kind: "login"; info: SystemInfo; notice?: string }
  | { kind: "ready"; info: SystemInfo; user: User };

export function App() {
  const [state, setState] = useState<State>({ kind: "loading" });
  // Every screen re-renders in the new language when it changes.
  useLanguage();

  const load = useCallback(async (notice?: string) => {
    try {
      const info = await api.get<SystemInfo>("/api/v1/system/info");
      setFeatures(info.features);
      // Before sign-in: the browser's language, else the server's default.
      const fallback = browserLanguage() || info.defaultLanguage || "en";
      if (info.mode === "setup") {
        await setLanguage(browserLanguage() || "en");
        return setState({ kind: "setup", info });
      }
      try {
        const user = await api.get<User>("/api/v1/auth/me");
        await setLanguage(user.language || fallback);
        setState({ kind: "ready", info, user });
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          await setLanguage(fallback);
          setState({ kind: "login", info, notice });
        } else throw e;
      }
    } catch (e) {
      setState({ kind: "error", message: e instanceof Error ? e.message : String(e) });
    }
  }, []);

  useEffect(() => {
    void load();
    // After an admin changes what the server offers, or the account changes.
    const reload = () => void load();
    window.addEventListener("muncher:reload", reload);
    return () => window.removeEventListener("muncher:reload", reload);
  }, [load]);

  switch (state.kind) {
    case "loading":
      return <div className="center muted">{t("Loading…")}</div>;
    case "error":
      return (
        <div className="center">
          <div className="card narrow">
            <h1>{t("Can't reach the server")}</h1>
            <p className="muted">{state.message}</p>
            <button onClick={() => void load()}>{t("Try again")}</button>
          </div>
        </div>
      );
    case "setup":
      return <Setup info={state.info} onDone={() => void load(t("Setup is complete. Sign in with your new account."))} />;
    case "login":
      return <Login info={state.info} notice={state.notice} onSignedIn={() => void load()} />;
    case "ready":
      return <Shell info={state.info} user={state.user} onSignedOut={() => void load()} onUserChanged={() => void load()} />;
  }
}
