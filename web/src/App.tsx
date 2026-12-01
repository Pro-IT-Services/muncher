import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type SystemInfo, type User } from "./api";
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

  const load = useCallback(async (notice?: string) => {
    try {
      const info = await api.get<SystemInfo>("/api/v1/system/info");
      if (info.mode === "setup") return setState({ kind: "setup", info });
      try {
        const user = await api.get<User>("/api/v1/auth/me");
        setState({ kind: "ready", info, user });
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) setState({ kind: "login", info, notice });
        else throw e;
      }
    } catch (e) {
      setState({ kind: "error", message: e instanceof Error ? e.message : String(e) });
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  switch (state.kind) {
    case "loading":
      return <div className="center muted">Loading…</div>;
    case "error":
      return (
        <div className="center">
          <div className="card narrow">
            <h1>Can't reach the server</h1>
            <p className="muted">{state.message}</p>
            <button onClick={() => void load()}>Try again</button>
          </div>
        </div>
      );
    case "setup":
      return <Setup info={state.info} onDone={() => void load("Setup is complete. Sign in with your new account.")} />;
    case "login":
      return <Login info={state.info} notice={state.notice} onSignedIn={() => void load()} />;
    case "ready":
      return <Shell info={state.info} user={state.user} onSignedOut={() => void load()} onUserChanged={() => void load()} />;
  }
}
