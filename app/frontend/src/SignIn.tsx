import { FormEvent, useEffect, useRef, useState } from "react";
import { api, LoginStep, MockStart, Pair } from "./api";
import { CopyHelp, Dialog, Notice, Spinner, errText } from "./ui";
import { accountName, authFlow, browserSignIn, cloudLabel, googleKeyProblem, isKeyringError, needsGoogleKey, shortCloud, signInAttempt, signInState, signOutNote } from "./cloud";
import { Icon } from "./icons";
import { KeyStep } from "./OwnKey";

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

/** What the Google key step needs on top of a sign-in. */
interface GoogleProps {
  /** The pair as it is when the sign-in opens. */
  info?: Pair;
  /** The pair after its key was saved. */
  onPair?: (p: Pair) => void;
  /** The key step is shown (true) or left (false). */
  onKeyStep?: (shown: boolean) => void;
}

/** The sign-in of the pair's cloud: in the browser (OneDrive, Google Drive) or with the Apple ID form (iCloud). */
export function SignIn(props: SignInProps & GoogleProps & {
  flow: "apple_id" | "browser";
  label: string;
  /** Mock states only: show an error, the code step or the waiting screen straight away. */
  preset?: Pick<MockStart, "signinError" | "twofaError" | "browser">;
}) {
  if (props.flow !== "browser") return <AppleSignIn {...props} />;
  return props.label === "Google Drive" ? <GoogleSignIn {...props} /> : <BrowserSignIn {...props} />;
}

/** Google Drive: the user's own key first (D-077), then the sign-in in the browser. */
function GoogleSignIn(props: SignInProps & GoogleProps & { label: string; preset?: Pick<MockStart, "browser"> }) {
  const [keyStep, setKeyStep] = useState(() => needsGoogleKey(props.info));
  const [keyError, setKeyError] = useState("");
  const [note, setNote] = useState(() => signOutNote(props.info));
  const [preset, setPreset] = useState(props.preset);
  const { onKeyStep } = props;
  useEffect(() => { onKeyStep?.(keyStep); }, [keyStep, onKeyStep]);

  if (keyStep) {
    return (
      <KeyStep pair={props.pair} error={keyError} note={note} hideTitle={props.hideTitle} cancelLabel={props.cancelLabel ?? "Not now"} onCancel={props.onCancel}
        onSaved={(after) => {
          setNote(signOutNote(after)); // for example: the old sign-in was put aside
          setKeyStep(false);
          props.onPair?.(after);
        }} />
    );
  }
  return (
    <BrowserSignIn {...props} preset={preset} note={note} onKey={(message) => {
      setPreset(undefined); // a mock state shows its first screen once
      setKeyError(message);
      setKeyStep(true);
    }} />
  );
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
  const [attempt] = useState(() => signInAttempt(pair, () => api.loginCancel(pair)));
  // "Not now" and closing the dialog both remove this form.
  useEffect(() => { attempt.enter(); return () => attempt.leave(); }, [attempt]);

  const after = (st: LoginStep) => {
    attempt.answered(!!st.done);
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
    attempt.sent();
    try {
      after(await api.loginStart(pair, { apple_id: appleId.trim(), password: pw }));
    } catch (x) {
      attempt.answered(false);
      setErr(errText(x));
    } finally {
      setBusy(false);
    }
  };

  const submitCode = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    attempt.sent();
    try {
      after(await api.loginContinue(pair, { state: login?.state ?? "", answer: code.trim() }));
    } catch (x) {
      attempt.answered(false);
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
 * OneDrive and Google Drive: the sign-in happens in the web browser, run by the daemon. The app opens the page,
 * waits, and cancels the sign-in when the user leaves this screen.
 */
function BrowserSignIn(props: SignInProps & {
  label: string;
  preset?: Pick<MockStart, "browser">;
  note?: string;
  /** Google Drive only: go to the key step. `message` is the daemon's reason, "" when the user asked. */
  onKey?: (message: string) => void;
}) {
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
      if (props.onKey && googleKeyProblem(errText(x))) return props.onKey(errText(x));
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

  // A wrong client ID is refused in the browser only and never comes back here: the user has to get to the key.
  const changeKey = props.onKey && (
    <button type="button" className="link-btn" onClick={() => { stop(); props.onKey!(""); }}>Change Google key</button>
  );

  return (
    <div className="browser-signin" ref={box} tabIndex={-1}>
      {!props.hideTitle && <h2>Sign in to {shortCloud(label)}</h2>}
      {phase === "idle" ? (
        <>
          {props.note && <Notice tone="warn">{props.note}</Notice>}
          <p>Sign in with your {account} account in your web browser. CloudFerry never sees your password.</p>
          {account === "Google" && <p>Google will warn you that the app is "unverified". This is normal for your own key.</p>}
          {info && <p className="muted" role="status">{info}</p>}
          {err && <p className="field-error" role="alert"><Icon name="alert" size={16} /> {err}</p>}
          <div className="buttons">
            <button type="button" className="primary" autoFocus onClick={start}>
              <Icon name="external" size={16} /> {err ? "Try again" : `Sign in with ${account}`}
            </button>
            <button type="button" className="quiet" onClick={onCancel}>{props.cancelLabel ?? "Not now"}</button>
            {changeKey}
          </div>
        </>
      ) : (
        <>
          <p className="working" role="status">
            <Spinner /> {phase === "starting" ? "Getting the sign-in page ready…" : `Waiting for you to sign in with ${account}…`}
          </p>
          {phase === "waiting" && <p className="muted">Finish signing in in your browser, then come back here. This screen waits for up to 10 minutes.</p>}
          {phase === "waiting" && changeKey && <p className="muted">A warning that the app is "unverified" is normal for your own key. If Google says that the client was not found or is invalid, change your key.</p>}
          {openErr && (
            <>
              <p className="field-error" role="alert"><Icon name="alert" size={16} /> The browser did not open: {openErr}</p>
              <p className="muted">Open this address in your browser: <code>{url}</code></p>
            </>
          )}
          <div className="buttons">
            {phase === "waiting" && <button type="button" disabled={!url} onClick={() => open(url)}><Icon name="external" size={16} /> Open the page again</button>}
            <button type="button" className="quiet" onClick={cancel}>Cancel</button>
            {changeKey}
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
  const [keyStep, setKeyStep] = useState(() => needsGoogleKey(props.pair));
  // Fixed when the dialog opens: the pair changes while the sign-in finishes.
  const [{ label, flow, title }] = useState(() => ({
    label: cloudLabel(props.pair),
    flow: authFlow(props.pair),
    title: signInState(props.pair) === "signed-out" ? `Sign in to ${shortCloud(cloudLabel(props.pair))}` : "Sign in again",
  }));
  return (
    <Dialog title={done ? "Signed in" : keyStep ? "Add your Google key" : title} onClose={props.onClose} keepOnBackdrop={!done}>
      {done ? (
        <>
          <p>You are signed in. {props.note ?? "CloudFerry will sync again now."}</p>
          <div className="buttons"><button className="primary" autoFocus onClick={props.onSignedIn}>Done</button></div>
        </>
      ) : (
        <SignIn pair={props.pair.name} flow={flow} label={label} phase={phase} onPhase={setPhase} onDone={() => setDone(true)}
          onCancel={props.onClose} cancelLabel="Not now" hideTitle info={props.pair} onKeyStep={setKeyStep} preset={props.preset ? { browser: props.preset } : undefined} />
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
