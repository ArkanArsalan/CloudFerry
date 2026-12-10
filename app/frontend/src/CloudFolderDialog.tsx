import { useState } from "react";
import { api, Pair } from "./api";
import { Store } from "./store";
import { SignInPrompt } from "./SignIn";
import { useCloud } from "./cloudContext";
import { isKeyringError, signInState } from "./cloud";
import { Dialog } from "./ui";

/** Plain-words version of an error from the rename or switch call. */
export function cloudFolderError(e: unknown, mode: "rename" | "switch", cloud: string): string {
  const m = String((e as any)?.message ?? e ?? "").replace(/^(conflict|bad request|rename unsupported): /, "");
  if (mode === "rename" && /one step|rename_unsupported/.test(m)) {
    return `${cloud} cannot rename this folder safely. Choose \"Use another folder…\" instead: it keeps the old folder and checks your files against the new one.`;
  }
  return m || "That did not work. Nothing was changed.";
}

/**
 * Rename the cloud folder ("Rename…") or start using another one ("Use another folder…").
 * Nothing local is deleted in either case, and the old folder of a switch stays in iCloud.
 */
export function CloudFolderDialog(props: { store: Store; pair: Pair; current: string; mode: "rename" | "switch"; onClose: () => void; onDone: () => void }) {
  const { store, pair } = props;
  const { label, name: cloud } = useCloud();
  const rename = props.mode === "rename";
  const [name, setName] = useState(rename ? props.current : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ok = name.trim() !== "" && name.trim() !== props.current;

  async function go() {
    setBusy(true);
    setError("");
    try {
      await (rename ? api.renameCloudFolder(pair.name, name.trim()) : api.switchCloudFolder(pair.name, name.trim()));
      props.onDone();
    } catch (e) {
      setError(cloudFolderError(e, props.mode, cloud));
      await store.refresh(); // a sign-in error flags the pair: offer to sign in
      setBusy(false);
    }
  }

  return (
    <Dialog title={rename ? `Rename the ${cloud} folder` : `Use another ${cloud} folder`} onClose={busy ? () => {} : props.onClose}>
      <p>
        {rename
          ? `The folder is renamed in ${cloud}; your files stay inside it.`
          : `CloudFerry starts using this folder. If it exists, its files are merged with yours after a check. The old folder stays in ${cloud} untouched.`}
      </p>
      <label>
        Folder name in {label}
        <input type="text" value={name} autoFocus disabled={busy} onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter" && ok && !busy) go(); }} />
      </label>
      {!rename && <p className="muted">Your folders are checked again against the new folder before anything syncs. Nothing on this computer is deleted.</p>}
      {error && <p role="alert" className="notice bad">{error}</p>}
      {error && signInState(pair) && <SignInPrompt pair={pair} onSignIn={() => store.openSignIn(pair.name, { after: go })} />}
      <div className="buttons">
        <button disabled={busy} onClick={props.onClose}>Cancel</button>
        <button className="primary" disabled={!ok || busy} onClick={go}>{busy ? "Working…" : isKeyringError(error) ? "Try again" : rename ? "Rename" : "Use this folder"}</button>
      </div>
    </Dialog>
  );
}
