import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type SystemInfo, type User } from "./api";
import { browserLanguage, setLanguage, t, useLanguage } from "./i18n";
import { setFeatures } from "./features";
import { Setup } from "./pages/Setup";
import { Login } from "./pages/Login";
import { Shell } from "./pages/Shell";
import { Invite, TwoFactorGate } from "./pages/Invite";
import { match, navigate, useLocation } from "./router";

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

  // An invite link opens its own page, signed in or not. (The code is taken
  // out of the address before the location is read.)
  const [code, setCode] = useState(takeInviteCode);
  const onInvitePage = useLocation().path === "/invite";
  useEffect(() => {
    // Another invite link opened in this tab changes only the part after '#'.
    const taken = () => {
      const c = takeInviteCode();
      if (c) setCode(c);
    };
    window.addEventListener("hashchange", taken);
    return () => window.removeEventListener("hashchange", taken);
  }, []);
  const invite = onInvitePage ? code : undefined;
  const joined = () => {
    sessionStorage.removeItem(INVITE_KEY);
    navigate("/", true);
    void load();
  };
  const signOut = async () => {
    await api.post("/api/v1/auth/logout").catch(() => undefined);
    void load();
  };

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
      if (invite !== undefined) return <Invite info={state.info} code={invite} onSignedIn={joined} onSignOut={() => void signOut()} />;
      return <Login info={state.info} notice={state.notice} onSignedIn={() => void load()} />;
    case "ready":
      if (invite !== undefined) return <Invite info={state.info} code={invite} signedInAs={state.user} onSignedIn={joined} onSignOut={() => void signOut()} />;
      if (state.user.mustSetUpTwoFactor) return <TwoFactorGate user={state.user} onDone={() => void load()} onSignOut={() => void signOut()} />;
      return <Shell info={state.info} user={state.user} onSignedOut={() => void load()} onUserChanged={() => void load()} />;
  }
}

const INVITE_KEY = "muncher.invite";

/**
 * takeInviteCode reads an invite link's code (/invite#<code>, or the older
 * /invite/<code>) and takes it out of the address, so it stays out of the
 * history; this tab keeps it until the account is made, for a reload.
 */
function takeInviteCode(): string {
  let code: string | undefined;
  if (location.pathname === "/invite" && location.hash.length > 1) {
    try {
      code = decodeURIComponent(location.hash.slice(1));
    } catch {
      code = "";
    }
  } else code = match("/invite/:code", location.pathname)?.code;
  if (code !== undefined) {
    history.replaceState(null, "", "/invite");
    // Only what a code can look like is kept; anything else is no invite.
    code = /^[A-Za-z0-9_-]{1,64}$/.test(code) ? code : "";
    sessionStorage.setItem(INVITE_KEY, code);
    return code;
  }
  return location.pathname === "/invite" ? (sessionStorage.getItem(INVITE_KEY) ?? "") : "";
}
