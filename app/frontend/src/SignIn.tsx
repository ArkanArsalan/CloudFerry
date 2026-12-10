import { FormEvent, useEffect, useRef, useState } from "react";
import { api, LoginStep, MockStart, Pair } from "./api";
import { CopyHelp, Dialog, Spinner, errText } from "./ui";
import { accountName, authFlow, browserSignIn, cloudLabel, isKeyringError, shortCloud, signInState } from "./cloud";
import { Icon } from "./icons";

export type SignInPhase = "signin" | "twofa";

const MOCK_QUESTION: LoginStep = {
  done: false, state: "s1",
  question: { name: "config_2fa", help: "Check your iPhone or other Apple device for the code.", secret: false, default: "" },
};

interface SignInProps {
  pair: string;
  phase: SignInPhase;
  onPhase: (p: SignInPhase) => void;
  onDone: () => void;
  onCancel: () => void;
  cancelLabel?: string;
  hideTitle?: boolean;
}

/** The sign-in of the pair's cloud: in the browser (OneDrive) or with the Apple ID form (iCloud). */
export function SignIn(props: SignInProps & {
  flow: "apple_id" | "browser";
  label: string;
  /** Mock states only: show an error, the code step or the waiting screen straight away. */
  preset?: Pick<MockStart, "signinError" | "twofaError" | "browser">;
}) {
  return props.flow === "browser" ? <BrowserSignIn {...props} /> : <AppleSignIn {...props} />;
}

/**
 * Apple ID + password, then the 6-digit code. The password goes straight to the daemon and is
 * dropped from the form as soon as it is sent. Used by the first-run flow and by "Sign in again".
 */
function AppleSignIn(props: SignInProps & { preset?: { signinError?: string; twofaError?: string } }) {
  const { pair, phase, onPhase, onDone, onCancel, preset } = props;
  const [appleId, setAppleId] = useState(preset ? "arkan@example.com" : "");
  const [password, setPassword] = useState("");
  const [login, setLogin] = useState<LoginStep | null>(preset && phase === "twofa" ? MOCK_QUESTION : null);
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState(phase === "signin" ? preset?.signinError ?? "" : preset?.twofaError ?? "");
  const [info, setInfo] = useState("");

  const after = (st: LoginStep) => {
    setLogin(st);
    setCode(st.question?.default ?? "");
    if (st.done) return onDone();
    setErr(st.error ?? "");
    onPhase("twofa");
  };

  const submitPassword = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    setInfo("");
    const pw = password;
    setPassword("");
    try {
      after(await api.loginStart(pair, { apple_id: appleId.trim(), password: pw }));
    } catch (x) {
      setErr(errText(x));
    } finally {
      setBusy(false);
    }
  };

  const submitCode = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    try {
      after(await api.loginContinue(pair, { state: login?.state ?? "", answer: code.trim() }));
    } catch (x) {
      setErr(errText(x));
    } finally {
      setBusy(false);
    }
  };

  const sendAgain = () => {
    setErr("");
    setCode("");
    setInfo("Enter your password again and Apple will send a new code.");
    onPhase("signin");
  };

  if (phase === "twofa") {
    return (
      <form onSubmit={submitCode} aria-labelledby="signin-title">
        {!props.hideTitle && <h2 id="signin-title">Enter the code</h2>}
        <p className="lead small">Check your iPhone or other Apple device for the code.</p>
        {login?.question?.help && login.question.help !== "Check your iPhone or other Apple device for the code." && <p className="muted">{login.question.help}</p>}
        <label htmlFor="code">6-digit code</label>
        <input id="code" className="code-input" inputMode="numeric" autoComplete="one-time-code" autoFocus maxLength={8}
          type={login?.question?.secret ? "password" : "text"} placeholder="000000"
          value={code} onChange={(e) => setCode(e.target.value)} aria-invalid={!!err} aria-describedby={err ? "signin-err" : undefined} />
        {err && <p id="signin-err" className="field-error" role="alert"><Icon name="alert" size={16} /> {err}</p>}
        {busy && <p className="working"><Spinner /> Checking the code…</p>}
        <div className="buttons">
          <button type="submit" className="primary" disabled={busy || !code.trim()}>{busy ? "Checking…" : "Continue"}</button>
          <button type="button" className="link-btn" disabled={busy} onClick={sendAgain}>Send again</button>
          <button type="button" className="quiet" disabled={busy} onClick={onCancel}>{props.cancelLabel ?? "Not now"}</button>
        </div>
      </form>
    );
  }

  return (
    <form onSubmit={submitPassword} aria-labelledby="signin-title">
      {!props.hideTitle && <h2 id="signin-title">Sign in to iCloud</h2>}
      {info && <p className="muted">{info}</p>}
      <label htmlFor="appleid">Apple ID (email)</label>
      <input id="appleid" type="email" autoComplete="username" autoFocus value={appleId} onChange={(e) => setAppleId(e.target.value)} />
      <label htmlFor="pw">Password</label>
      <input id="pw" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)}
        aria-invalid={!!err && !isKeyringError(err)} aria-describedby={err ? "signin-err" : undefined} />
      {err && <p id="signin-err" className="field-error" role="alert"><Icon name="alert" size={16} /> {err}</p>}
      <p className="muted note-line"><Icon name="lock" size={14} /> Your password is sent only to Apple and is not stored by CloudFerry. Use your regular Apple ID password.</p>
      {busy && <p className="working"><Spinner /> Talking to Apple. This can take a moment…</p>}
      <div className="buttons">
        <button type="submit" className="primary" disabled={busy || !appleId.trim() || !password}>{busy ? "Signing in…" : "Sign in"}</button>
        <button type="button" className="quiet" disabled={busy} onClick={onCancel}>{props.cancelLabel ?? "Not now"}</button>
      </div>
    </form>
  );
}

/**
 * OneDrive: the sign-in happens in the web browser, run by the daemon. The app opens the page,
 * waits, and cancels the sign-in when the user leaves this screen.
 */
function BrowserSignIn(props: SignInProps & { label: string; preset?: Pick<MockStart, "browser"> }) {
  const { pair, label, onDone, onCancel, preset } = props;
  const account = accountName(label);
  const [phase, setPhase] = useState<"idle" | "starting" | "waiting">(preset?.browser?.waiting ? "waiting" : "idle");
  const [url, setUrl] = useState("");
  const [err, setErr] = useState(preset?.browser?.error ?? "");
  const [openErr, setOpenErr] = useState("");
  const [info, setInfo] = useState("");
  const run = useRef(0); // answers of a cancelled attempt are ignored
  const active = useRef(false);
  const box = useRef<HTMLDivElement>(null);

  const open = async (u: string) => {
    setOpenErr("");
    try { await api.openAuthURL(u); } catch (x) { setOpenErr(errText(x)); }
  };
  const stop = () => {
    run.current++;
    if (!active.current) return;
    active.current = false;
    api.loginCancel(pair).catch(() => {});
  };
  const stopRef = useRef(stop);
  stopRef.current = stop;
  useEffect(() => () => stopRef.current(), []);

  const start = async () => {
    const mine = ++run.current;
    active.current = true;
    setPhase("starting");
    box.current?.focus(); // the pressed button goes away: keep the focus on this screen
    setErr("");
    setInfo("");
    setOpenErr("");
    try {
      const done = await browserSignIn(api, pair, () => run.current === mine, (u) => { setUrl(u); setPhase("waiting"); open(u); });
      if (done) { active.current = false; onDone(); }
    } catch (x) {
      if (run.current !== mine) return;
      active.current = false;
      setErr(errText(x));
      setPhase("idle");
    }
  };

  // A mock state opens on the waiting screen: start the (never ending) sign-in behind it.
  useEffect(() => {
    if (preset?.browser?.waiting) start();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const cancel = () => {
    stop();
    setPhase("idle");
    setUrl("");
    setInfo("Sign-in cancelled. Nothing was changed.");
  };

  return (
    <div className="browser-signin" ref={box} tabIndex={-1}>
      {!props.hideTitle && <h2>Sign in to {shortCloud(label)}</h2>}
      {phase === "idle" ? (
        <>
          <p>Sign in with your {account} account in your web browser. CloudFerry never sees your password.</p>
          {info && <p className="muted" role="status">{info}</p>}
          {err && <p className="field-error" role="alert"><Icon name="alert" size={16} /> {err}</p>}
          <div className="buttons">
            <button type="button" className="primary" autoFocus onClick={start}>
              <Icon name="external" size={16} /> {err ? "Try again" : `Sign in with ${account}`}
            </button>
            <button type="button" className="quiet" onClick={onCancel}>{props.cancelLabel ?? "Not now"}</button>
          </div>
        </>
      ) : (
        <>
          <p className="working" role="status">
            <Spinner /> {phase === "starting" ? "Getting the sign-in page ready…" : `Waiting for you to sign in with ${account}…`}
          </p>
          {phase === "waiting" && <p className="muted">Finish signing in in your browser, then come back here. This screen waits for up to 10 minutes.</p>}
          {openErr && (
            <>
              <p className="field-error" role="alert"><Icon name="alert" size={16} /> The browser did not open: {openErr}</p>
              <p className="muted">Open this address in your browser: <code>{url}</code></p>
            </>
          )}
          <div className="buttons">
            {phase === "waiting" && <button type="button" disabled={!url} onClick={() => open(url)}><Icon name="external" size={16} /> Open the page again</button>}
            <button type="button" className="quiet" onClick={cancel}>Cancel</button>
          </div>
        </>
      )}
    </div>
  );
}

/** "Sign in again" as a dialog: the sign-in of the pair's cloud, then it closes by itself. */
export function SignInDialog(props: { pair: Pair; note?: string; onClose: () => void; onSignedIn: () => void; preset?: MockStart["browser"] }) {
  const [phase, setPhase] = useState<SignInPhase>("signin");
  const [done, setDone] = useState(false);
  // Fixed when the dialog opens: the pair changes while the sign-in finishes.
  const [{ label, flow, title }] = useState(() => ({
    label: cloudLabel(props.pair),
    flow: authFlow(props.pair),
    title: signInState(props.pair) === "signed-out" ? `Sign in to ${shortCloud(cloudLabel(props.pair))}` : "Sign in again",
  }));
  return (
    <Dialog title={done ? "Signed in" : title} onClose={props.onClose} keepOnBackdrop={!done}>
      {done ? (
        <>
          <p>You are signed in. {props.note ?? "CloudFerry will sync again now."}</p>
          <div className="buttons"><button className="primary" autoFocus onClick={props.onSignedIn}>Done</button></div>
        </>
      ) : (
        <SignIn pair={props.pair.name} flow={flow} label={label} phase={phase} onPhase={setPhase} onDone={() => setDone(true)}
          onCancel={props.onClose} cancelLabel="Not now" hideTitle preset={props.preset ? { browser: props.preset } : undefined} />
      )}
    </Dialog>
  );
}

/** What a page shows when its pair needs a sign-in: the button, or the instructions with Copy. */
export function SignInPrompt(props: { pair: Pair; onSignIn: () => void }) {
  if (!props.pair.can_sign_in) return <CopyHelp text={props.pair.auth_help} />;
  return (
    <div className="buttons">
      <button type="button" className="primary" onClick={props.onSignIn}>
        <Icon name="user" size={16} /> {props.pair.signed_out ? "Sign in" : "Sign in again"}
      </button>
    </div>
  );
}
