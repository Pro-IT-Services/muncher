import { useEffect, useRef, useState } from "react";
import { ApiError, Muncher, parseServer, TWO_FACTOR_SETUP_MESSAGE, type DeviceCode, type SignedIn } from "../api";
import { Monogram, useApp } from "../app";
import { focusEl, restoreFocus } from "../nav";
import { builtInServer, deviceInfo, lastServer, onTv, Keys } from "../platform";

/** needCode: the account has two-factor sign-in, so the password step asks for a code too. */
type Step = { name: "server" } | { name: "code"; server: string; code: DeviceCode } | { name: "password"; server: string; needCode?: boolean };

/**
 * Sign in: type the server's address, then approve the code shown here on a phone or computer
 * (`/link` on the server), or use a user name and password (and a code from an authenticator
 * app when the account has two-factor sign-in). message: why the person was signed out.
 */
export function SignInScreen({ message }: { message?: string }) {
  const { signedIn } = useApp();
  // The last server used; else, on a TV, the address a test build was made with; in a browser
  // during development the app is served next to the API, so that address is offered.
  const [address, setAddress] = useState(() => lastServer().replace(/^https?:\/\//, "") || (onTv ? builtInServer : window.location.host));
  const [step, setStep] = useState<Step>({ name: "server" });
  const [error, setError] = useState(message ?? "");
  const [busy, setBusy] = useState(false);

  /** False when the account can't be used here yet: it must turn on two-factor sign-in first. */
  async function finish(server: string, s: SignedIn): Promise<boolean> {
    if (s.mustSetUpTwoFactor || s.user?.mustSetUpTwoFactor) {
      void new Muncher(server, s.token).signOut().catch(() => {});
      setError(TWO_FACTOR_SETUP_MESSAGE);
      return false;
    }
    signedIn({ server, token: s.token, displayName: s.user?.displayName || s.user?.username || "" });
    return true;
  }

  async function startCode(server: string) {
    try {
      setStep({ name: "code", server, code: await new Muncher(server).startDeviceSignIn(deviceInfo()) });
    } catch {
      setStep({ name: "server" });
    }
  }

  async function connect() {
    const server = parseServer(address);
    if (!server) {
      setError("That doesn't look like an address. Type it the way you open Muncher in a browser, for example 192.168.1.20:8080.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const c = new Muncher(server);
      const info = await c.systemInfo();
      if (info.mode === "setup") setError("This Muncher is not set up yet. Finish the setup in a browser first.");
      else setStep({ name: "code", server, code: await c.startDeviceSignIn(deviceInfo()) });
    } catch {
      setError(`Can't reach Muncher at ${server.replace(/^https?:\/\//, "")}. Check the address and that this TV is on the same network.`);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="screen full" data-main="">
      {step.name === "server" && <ServerStep address={address} setAddress={setAddress} busy={busy} error={error} onConnect={connect} />}
      {step.name === "code" && (
        <CodeStep
          server={step.server}
          code={step.code}
          error={error}
          onApproved={(s) => {
            void finish(step.server, s).then((ok) => {
              if (!ok) setStep({ name: "server" });
            });
          }}
          onFailed={(msg) => {
            setError(msg);
            setStep({ name: "server" });
          }}
          onRenew={() => void startCode(step.server)}
          onPassword={() => {
            setError("");
            setStep({ name: "password", server: step.server });
          }}
          onChangeServer={() => {
            setError("");
            setStep({ name: "server" });
          }}
        />
      )}
      {step.name === "password" && (
        <PasswordStep
          busy={busy}
          error={error}
          needCode={!!step.needCode}
          onBack={() => {
            setError("");
            setStep({ name: "server" });
          }}
          onDeviceCode={() => {
            setError("");
            void startCode(step.server);
          }}
          onSubmit={async (user, pass, code) => {
            setBusy(true);
            setError("");
            try {
              await finish(step.server, await new Muncher(step.server).signIn(user, pass, deviceInfo(), step.needCode ? code : undefined));
            } catch (e) {
              const c = e instanceof ApiError ? e.code : "";
              if (c === "totp_required") {
                // The name and password were right: keep them and ask for the code.
                setStep({ name: "password", server: step.server, needCode: true });
                if (step.needCode) setError("Type the code from your authenticator app, or a recovery code.");
              } else if (c === "totp_invalid") setError("That code is wrong or was used already.");
              else if (c === "totp_unreadable") setError((e as ApiError).message);
              else if (c === "2fa_setup_required") setError(TWO_FACTOR_SETUP_MESSAGE);
              else if (e instanceof ApiError && e.status === 401) setError("The user name or password is wrong.");
              else if (e instanceof ApiError && e.status === 429) setError(e.message);
              else setError("Signing in failed. Check the network.");
            } finally {
              setBusy(false);
            }
          }}
        />
      )}
    </div>
  );
}

/** A text field: Enter opens the TV's keyboard, and Enter on the keyboard submits. */
function Field(props: { value: string; onChange: (v: string) => void; placeholder: string; secret?: boolean; first?: boolean; onDone?: () => void }) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (props.first) requestAnimationFrame(() => focusEl(ref.current));
  }, [props.first]);
  return (
    <input
      ref={ref}
      data-focus=""
      value={props.value}
      placeholder={props.placeholder}
      type={props.secret ? "password" : "text"}
      autoComplete="off"
      spellCheck={false}
      onChange={(e) => props.onChange(e.target.value)}
      onKeyDown={(e) => {
        if (e.keyCode === Keys.enter) props.onDone?.();
      }}
    />
  );
}

function ServerStep(props: { address: string; setAddress: (v: string) => void; busy: boolean; error: string; onConnect: () => void }) {
  return (
    <div className="signin">
      <div className="logo"><Monogram /></div>
      <h1 className="title">Sign in to Muncher</h1>
      <p className="body">Type the address you open Muncher with in a browser.</p>
      <Field value={props.address} onChange={props.setAddress} placeholder="192.168.1.20:8080" first onDone={props.onConnect} />
      {props.error && <p className="body error">{props.error}</p>}
      <div>
        <div className="btn large" data-focus="" tabIndex={-1} onClick={props.onConnect}>
          {props.busy ? "Connecting…" : "Continue"}
        </div>
      </div>
    </div>
  );
}

function CodeStep(props: {
  server: string;
  code: DeviceCode;
  error: string;
  onApproved: (s: SignedIn) => void;
  onFailed: (msg: string) => void;
  onRenew: () => void;
  onPassword: () => void;
  onChangeServer: () => void;
}) {
  const { code } = props;
  useEffect(() => {
    requestAnimationFrame(() => restoreFocus(undefined, document.querySelector("[data-main]") ?? document));
    const c = new Muncher(props.server);
    const until = Date.now() + (code.expiresIn ?? 600) * 1000;
    let stopped = false;
    let timer = 0;
    const poll = async () => {
      if (stopped) return;
      if (Date.now() > until) return props.onRenew();
      try {
        const s = await c.pollDeviceSignIn(code.deviceCode);
        if (s) return props.onApproved(s);
      } catch (e) {
        if (e instanceof ApiError && e.code === "expired_token") return props.onRenew();
        if (e instanceof ApiError && e.code === "access_denied") return props.onFailed("The sign-in was declined.");
        if (e instanceof ApiError && e.status > 0) return props.onFailed(e.message);
        // network trouble: keep trying
      }
      timer = window.setTimeout(poll, Math.max(2, code.interval ?? 5) * 1000);
    };
    timer = window.setTimeout(poll, Math.max(2, code.interval ?? 5) * 1000);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [code.deviceCode]);
  const host = props.server.replace(/^https?:\/\//, "");
  return (
    <div className="signin">
      <div className="logo"><Monogram /></div>
      <h1 className="title">Sign in to Muncher</h1>
      <p className="body">1&nbsp;&nbsp;On your phone or computer, open {host}{code.verificationPath ?? "/link"}</p>
      <p className="body">2&nbsp;&nbsp;Sign in there if you are asked to</p>
      <p className="body">3&nbsp;&nbsp;Enter this code</p>
      <div className="code" aria-label={`Code ${code.userCode}`}>
        {code.userCode.split("").map((ch, i) => (ch === "-" ? <i key={i} /> : <span key={i}>{ch}</span>))}
      </div>
      <p className="caption">This TV signs in by itself once you approve it.</p>
      {props.error && <p className="body error">{props.error}</p>}
      <div>
        <div className="btn" data-focus="" data-default="" tabIndex={-1} onClick={props.onPassword}>
          Use a password instead
        </div>
        <div className="btn" data-focus="" tabIndex={-1} onClick={props.onChangeServer}>
          Change server
        </div>
      </div>
    </div>
  );
}

/**
 * User name and password; for an account with two-factor sign-in, a code field comes up once
 * the server asks for it, and the name and password stay as typed.
 */
function PasswordStep(props: {
  busy: boolean;
  error: string;
  needCode: boolean;
  onSubmit: (u: string, p: string, code: string) => void;
  onBack: () => void;
  onDeviceCode: () => void;
}) {
  const [user, setUser] = useState("");
  const [pass, setPass] = useState("");
  const [code, setCode] = useState("");
  const submit = () => props.onSubmit(user, pass, code.replace(/\s+/g, ""));
  return (
    <div className="signin">
      <div className="logo"><Monogram /></div>
      <h1 className="title">Sign in with a password</h1>
      <Field value={user} onChange={setUser} placeholder="User name" first={!props.needCode} />
      <Field value={pass} onChange={setPass} placeholder="Password" secret onDone={props.needCode ? undefined : submit} />
      {props.needCode && (
        <>
          <Field value={code} onChange={setCode} placeholder="Code from your authenticator app, or a recovery code" first onDone={submit} />
          <div>
            <div className="btn link" data-focus="" tabIndex={-1} onClick={props.onDeviceCode}>
              Or sign in with a code from another device instead
            </div>
          </div>
        </>
      )}
      {props.error && <p className="body error">{props.error}</p>}
      <div>
        <div className="btn large" data-focus="" tabIndex={-1} onClick={submit}>
          {props.busy ? "Signing in…" : "Sign in"}
        </div>
        <div className="btn large" data-focus="" tabIndex={-1} onClick={props.onBack}>
          Back
        </div>
      </div>
    </div>
  );
}
