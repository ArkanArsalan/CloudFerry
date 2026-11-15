import { FormEvent, useState } from "react";
import { api, LoginStep } from "./api";
import { Dialog, Spinner, errText } from "./ui";
import { Icon } from "./icons";

export type SignInPhase = "signin" | "twofa";

const MOCK_QUESTION: LoginStep = {
  done: false, state: "s1",
  question: { name: "config_2fa", help: "Check your iPhone or other Apple device for the code.", secret: false, default: "" },
};

/**
 * Apple ID + password, then the 6-digit code. The password goes straight to the daemon and is
 * dropped from the form as soon as it is sent. Used by the first-run flow and by "Sign in again".
 */
export function SignIn(props: {
  pair: string;
  phase: SignInPhase;
  onPhase: (p: SignInPhase) => void;
  onDone: () => void;
  onCancel: () => void;
  cancelLabel?: string;
  hideTitle?: boolean;
  /** Mock states only: show an error or the code step straight away. */
  preset?: { signinError?: string; twofaError?: string };
}) {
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
        aria-invalid={!!err} aria-describedby={err ? "signin-err" : undefined} />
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

/** "Sign in again" as a dialog: the same two steps, then it closes by itself. */
export function SignInDialog(props: { pair: string; onClose: () => void; onSignedIn: () => void; preset?: boolean }) {
  const [phase, setPhase] = useState<SignInPhase>("signin");
  const [done, setDone] = useState(false);
  return (
    <Dialog title={done ? "Signed in" : "Sign in again"} onClose={props.onClose}>
      {done ? (
        <>
          <p>You are signed in. CloudFerry will sync again now.</p>
          <div className="buttons"><button className="primary" onClick={props.onSignedIn}>Done</button></div>
        </>
      ) : (
        <SignIn pair={props.pair} phase={phase} onPhase={setPhase} onDone={() => setDone(true)} onCancel={props.onClose} cancelLabel="Not now" hideTitle
          preset={props.preset ? {} : undefined} />
      )}
    </Dialog>
  );
}
