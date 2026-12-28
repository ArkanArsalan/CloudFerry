// The user's own Google key (spec #10, FR-46, D-077): the step before a Google sign-in, and Settings > Cloud.
// It is sent once and never read back.
import { FormEvent, ReactNode, useId, useRef, useState } from "react";
import { api, Pair } from "./api";
import { CopyHelp, Notice, errText } from "./ui";
import { Icon } from "./icons";
import { afterKeyChange, googleKeyProblem, isKeyringError, keyToSend, OWN_KEY_HELP, OwnKeyValues } from "./cloud";
import { Store } from "./store";

type Change = "save" | "remove";
const REMOVE: OwnKeyValues = { id: "", secret: "" };

/** Sends a new key to the daemon, or removes the saved one. `firstError` is why the user is asked for a key. */
function useKeyChange(pair: string, done: (after: Pair, what: Change) => unknown, failed?: () => unknown, firstError = "") {
  const [busy, setBusy] = useState<Change | "">("");
  const [error, setError] = useState(firstError);
  const [last, setLast] = useState<Change>("save");
  const held = useRef<OwnKeyValues | null>(null); // for "Try again" after a locked keyring; never shown

  const send = async (what: Change, key: OwnKeyValues = REMOVE) => {
    if (busy) return;
    setBusy(what);
    setError("");
    setLast(what);
    held.current = what === "save" ? key : null;
    try {
      const after = await api.setProviderKey(pair, key.id, key.secret);
      held.current = null;
      await done(after, what);
    } catch (e) {
      setError(errText(e));
      if (!isKeyringError(errText(e))) held.current = null; // nothing to try again as it is
      await failed?.();
    } finally {
      setBusy("");
    }
  };
  const clear = () => {
    held.current = null;
    setError("");
  };
  return { busy, error, held, send, clear, retry: (what: Change) => last === what && isKeyringError(error) };
}

type KeyChange = ReturnType<typeof useKeyChange>;

function ErrorLine(props: { id?: string; text: string }) {
  if (!props.text) return null;
  return <p id={props.id} className="field-error" role="alert"><Icon name="alert" size={16} /> {props.text}</p>;
}

/**
 * What a key is, the guide and the two fields. `children` are the buttons beside the submit button.
 * While sending, the buttons are only marked as disabled, so they keep the keyboard focus.
 */
function KeyForm(props: { change: KeyChange; submit: string; footnote?: string; focus?: "guide" | "id"; children: ReactNode }) {
  const { change } = props;
  const uid = useId();
  const [id, setId] = useState("");
  const [secret, setSecret] = useState("");
  const [guideFailed, setGuideFailed] = useState(false);
  const next = keyToSend({ id, secret }, change.held.current, change.error);
  const invalid = !!change.error && !isKeyringError(change.error) && googleKeyProblem(change.error) !== "required";
  const described = change.error ? `${uid}err ${uid}note` : `${uid}note`;

  const openGuide = async () => {
    setGuideFailed(false);
    try { await api.openGoogleKeyGuide(); } catch { setGuideFailed(true); }
  };
  const save = (e: FormEvent) => {
    e.preventDefault();
    if (!next || change.busy) return;
    setId("");
    setSecret("");
    change.send("save", next);
  };

  return (
    <form className="key-form" onSubmit={save}>
      <p>Google Drive needs a free key of your own. You make it once at Google. It takes about 11 steps.</p>
      <div className="buttons">
        <button type="button" autoFocus={props.focus === "guide"} onClick={openGuide}><Icon name="external" size={16} /> Open the guide</button>
      </div>
      {guideFailed && (
        <>
          <ErrorLine text="The browser did not open. Copy this address into your browser:" />
          <CopyHelp text={OWN_KEY_HELP} />
        </>
      )}
      <p>In the guide, take care of two things:</p>
      <ul>
        <li>Choose "Desktop app" as the type.</li>
        <li>Publish the app at the end. If you leave it in "Testing", Google signs you out after a week.</li>
      </ul>
      <label htmlFor={`${uid}id`}>Client ID</label>
      <input id={`${uid}id`} type="text" autoComplete="off" spellCheck={false} autoFocus={props.focus === "id"} value={id} readOnly={!!change.busy}
        onChange={(e) => setId(e.target.value)} aria-invalid={invalid} aria-describedby={described} />
      <label htmlFor={`${uid}secret`}>Client secret</label>
      <input id={`${uid}secret`} type="password" autoComplete="new-password" value={secret} readOnly={!!change.busy}
        onChange={(e) => setSecret(e.target.value)} aria-invalid={invalid} aria-describedby={described} />
      <ErrorLine id={`${uid}err`} text={change.error} />
      <div id={`${uid}note`}>
        <p className="muted note-line"><Icon name="lock" size={14} /> The key is stored only on this computer, in CloudFerry's own settings.</p>
        {props.footnote && <p className="muted">{props.footnote}</p>}
      </div>
      <div className="buttons">
        <button type="submit" className="primary" aria-disabled={!!change.busy || !next}>
          {change.busy === "save" ? "Saving…" : change.retry("save") ? "Try again" : props.submit}
        </button>
        {props.children}
      </div>
    </form>
  );
}

/** The key step of a Google sign-in: in setup and in the sign-in dialog. */
export function KeyStep(props: {
  pair: string;
  /** The daemon's message when the sign-in sent the user here. */
  error: string;
  note: string;
  cancelLabel: string;
  hideTitle?: boolean;
  onCancel: () => void;
  onSaved: (after: Pair) => void;
}) {
  const change = useKeyChange(props.pair, props.onSaved, undefined, props.error);
  return (
    <div>
      {!props.hideTitle && <h2>Add your Google key</h2>}
      {props.note && <Notice tone="warn">{props.note}</Notice>}
      <KeyForm change={change} submit="Save and continue" focus={googleKeyProblem(props.error) === "refused" ? "id" : "guide"}>
        <button type="button" className="quiet" aria-disabled={!!change.busy} onClick={() => { if (!change.busy) props.onCancel(); }}>{props.cancelLabel}</button>
      </KeyForm>
    </div>
  );
}

/** Settings > Cloud, Google Drive only. */
export function OwnKey(props: { store: Store; pair: Pair }) {
  const { store, pair } = props;
  const inUse = !!pair.own_key;
  const [open, setOpen] = useState(!!api.dev?.start().keyForm);
  const [changing, setChanging] = useState(false);
  const [cancelled, setCancelled] = useState(false); // the focus goes back to "Change key…"
  const summary = useRef<HTMLElement>(null);
  const change = useKeyChange(pair.name, async (after, what) => {
    const then = afterKeyChange(after, what === "remove");
    setChanging(false);
    setCancelled(false);
    await store.refresh();
    summary.current?.focus(); // the pressed button goes away; a dialog gives the focus back here
    if (then.signIn) store.openSignIn(pair.name);
    else store.toast(then.message, "info");
  }, store.refresh); // a failure after the sign-out leaves the pair signed out

  const remove = (quiet: boolean) => (
    <button type="button" className={quiet ? "quiet" : undefined} aria-disabled={!!change.busy}
      onClick={() => change.send("remove")}>
      {change.busy === "remove" ? "Removing…" : change.retry("remove") ? "Try again" : "Remove key"}
    </button>
  );

  return (
    <details className="own-key" open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary ref={summary}>
        <span>
          <strong>Google key</strong>
          <span className="muted">
            {inUse ? <><Icon name="check" size={14} /> Your own key is in use.</> : "No key yet. You need one to sign in to Google Drive."}
          </span>
        </span>
      </summary>
      {inUse && !changing ? (
        <>
          <p className="muted">CloudFerry does not show a saved key again. Removing the key signs you out of Google Drive, and you need a new key to sign in again. Nothing is deleted.</p>
          <ErrorLine text={change.error} />
          <div className="buttons">
            <button type="button" autoFocus={cancelled} aria-disabled={!!change.busy}
              onClick={() => { if (!change.busy) { change.clear(); setChanging(true); } }}>Change key…</button>
            {remove(false)}
          </div>
        </>
      ) : (
        <KeyForm change={change} submit={pair.signed_out ? "Save and continue" : "Save and sign out"} focus={changing ? "guide" : undefined}
          footnote={inUse
            ? "Saving a new key signs you out of Google Drive, and you sign in again. Nothing is deleted."
            : "Saving or removing a key signs you out of Google Drive. You need a key to sign in again. Nothing is deleted."}>
          {inUse ? (
            <button type="button" className="quiet" aria-disabled={!!change.busy}
              onClick={() => { if (!change.busy) { change.clear(); setChanging(false); setCancelled(true); } }}>Cancel</button>
          ) : remove(true)}
        </KeyForm>
      )}
    </details>
  );
}
