import { useState } from "react";
import { api } from "./api";
import { Dialog } from "./ui";

/** Plain-words version of an error from the rename or switch call. */
export function cloudFolderError(e: unknown, mode: "rename" | "switch"): string {
  const m = String((e as any)?.message ?? e ?? "").replace(/^(conflict|bad request|rename unsupported): /, "");
  if (mode === "rename" && /one step|rename_unsupported/.test(m)) {
    return "iCloud cannot rename this folder safely. Choose \"Use another folder…\" instead: it keeps the old folder and checks your files against the new one.";
  }
  return m || "That did not work. Nothing was changed.";
}

/**
 * Rename the iCloud folder ("Rename…") or start using another one ("Use another folder…").
 * Nothing local is deleted in either case, and the old folder of a switch stays in iCloud.
 */
export function CloudFolderDialog(props: { pair: string; current: string; mode: "rename" | "switch"; onClose: () => void; onDone: () => void }) {
  const rename = props.mode === "rename";
  const [name, setName] = useState(rename ? props.current : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ok = name.trim() !== "" && name.trim() !== props.current;

  async function go() {
    setBusy(true);
    setError("");
    try {
      await (rename ? api.renameCloudFolder(props.pair, name.trim()) : api.switchCloudFolder(props.pair, name.trim()));
      props.onDone();
    } catch (e) {
      setError(cloudFolderError(e, props.mode));
      setBusy(false);
    }
  }

  return (
    <Dialog title={rename ? "Rename the iCloud folder" : "Use another iCloud folder"} onClose={busy ? () => {} : props.onClose}>
      <p>
        {rename
          ? "The folder is renamed in iCloud; your files stay inside it."
          : "CloudFerry starts using this folder. If it exists, its files are merged with yours after a check. The old folder stays in iCloud untouched."}
      </p>
      <label>
        Folder name in iCloud Drive
        <input type="text" value={name} autoFocus disabled={busy} onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter" && ok && !busy) go(); }} />
      </label>
      {!rename && <p className="muted">Your folders are checked again against the new folder before anything syncs. Nothing on this computer is deleted.</p>}
      {error && <p role="alert" className="notice bad">{error}</p>}
      <div className="buttons">
        <button disabled={busy} onClick={props.onClose}>Cancel</button>
        <button className="primary" disabled={!ok || busy} onClick={go}>{busy ? "Working…" : rename ? "Rename" : "Use this folder"}</button>
      </div>
    </Dialog>
  );
}
