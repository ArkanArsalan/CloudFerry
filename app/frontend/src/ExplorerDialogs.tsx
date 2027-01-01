import { useEffect, useState } from "react";
import { api, CloudDeletePreview, CloudEntry, CloudListing, Conflicting } from "./api";
import { canDropInto, crumbs, hasTime, isGoogleDoc, joinPath, localText, lockReason, nameError, plural, syncText } from "./explorerModel";
import { formatBytes, formatTime } from "./model";
import { Dialog, errText, Notice, Skeleton } from "./ui";
import { Icon } from "./icons";

export function Confirm(props: { title: string; ok: string; danger?: boolean; onDone: (yes: boolean) => void; children: React.ReactNode }) {
  return (
    <Dialog title={props.title} onClose={() => props.onDone(false)}>
      {props.children}
      <div className="buttons end">
        <button onClick={() => props.onDone(false)}>Cancel</button>
        <button className={props.danger ? "danger-fill" : "primary"} onClick={() => props.onDone(true)}>{props.ok}</button>
      </div>
    </Dialog>
  );
}

/** Names that are taken: nothing is ever overwritten. null = cancel. */
export function ClashDialog(props: { names: string[]; onDone: (c: Conflicting | null) => void }) {
  const { names } = props;
  return (
    <Dialog title={names.length === 1 ? `"${names[0]}" is already there` : names.length ? `${names.length} names are already there` : "That name is already there"} onClose={() => props.onDone(null)}>
      <p>Nothing is overwritten. Keep both adds a number to the new one; Skip leaves it out.</p>
      {names.length > 1 && <ul className="xp-names">{names.map((n) => <li key={n}>{n}</li>)}</ul>}
      <div className="buttons end">
        <button onClick={() => props.onDone(null)}>Cancel</button>
        <button onClick={() => props.onDone("skip")}>Skip</button>
        <button className="primary" onClick={() => props.onDone("keep_both")}>Keep both</button>
      </div>
    </Dialog>
  );
}

export function NewFolderDialog(props: { entries: CloudEntry[]; onDone: (name: string | null) => void }) {
  const [name, setName] = useState("");
  const err = nameError(name, props.entries);
  return (
    <Dialog title="New folder" onClose={() => props.onDone(null)}>
      <form onSubmit={(e) => { e.preventDefault(); if (!err) props.onDone(name); }}>
        <label className="xp-field">Name
          <input autoFocus value={name} onChange={(e) => setName(e.target.value)} aria-invalid={!!name && !!err} aria-describedby="newfolder-err" />
        </label>
        <p id="newfolder-err" className="xp-field-err">{name ? err : ""}</p>
        <div className="buttons end">
          <button type="button" onClick={() => props.onDone(null)}>Cancel</button>
          <button type="submit" className="primary" disabled={!!err}>Create</button>
        </div>
      </form>
    </Dialog>
  );
}

/** Choose a cloud folder for "Move to…" and "Copy to…". */
export function FolderPicker(props: { pair: string; label: string; start: string; sources: string[]; move: boolean; onDone: (dest: string | null) => void }) {
  const [path, setPath] = useState(props.start);
  const [listing, setListing] = useState<CloudListing | null>(null);
  const [err, setErr] = useState("");
  const [again, setAgain] = useState(0);
  useEffect(() => {
    let live = true;
    setListing(null);
    setErr("");
    api.listCloud(props.pair, path).then((l) => { if (live) setListing(l); }, (e) => { if (live) setErr(errText(e)); });
    return () => { live = false; };
  }, [props.pair, path, again]);
  const folders = listing?.entries.filter((e) => e.is_dir) ?? [];
  const allowed = canDropInto(path, props.sources, props.move);
  const verb = props.move ? "Move" : "Copy";
  return (
    <Dialog title={`${verb} ${props.sources.length === 1 ? `"${props.sources[0].split("/").pop()}"` : plural(props.sources.length, "item")}`} onClose={() => props.onDone(null)}>
      <nav aria-label="Destination path">
        <ol className="xp-crumbs">
          {crumbs(path, props.label).map((c, i, all) => (
            <li key={c.path}>
              {i > 0 && <Icon name="chevron" size={14} />}
              {i === all.length - 1 ? <span aria-current="page">{c.label}</span> : <button onClick={() => setPath(c.path)}>{c.label}</button>}
            </li>
          ))}
        </ol>
      </nav>
      <div className="xp-picker">
        {err ? <><Notice tone="bad">{err}</Notice><button onClick={() => setAgain((n) => n + 1)}>Try again</button></>
          : !listing ? <Skeleton rows={4} label="Loading the folder" />
          : folders.length === 0 ? <p className="muted xp-picker-empty">No folders in here.</p>
          : (
            <ul>
              {folders.map((f) => {
                const p = joinPath(path, f.name);
                const self = !canDropInto(p, props.sources, false);
                return <li key={f.name}><button className="xp-pick" disabled={self} onClick={() => setPath(p)}><Icon name="folder" size={18} /><span>{f.name}</span></button></li>;
              })}
            </ul>
          )}
      </div>
      <div className="buttons end">
        <button onClick={() => props.onDone(null)}>Cancel</button>
        <button className="primary" disabled={!listing || !allowed} onClick={() => props.onDone(path)}>{verb} here</button>
      </div>
    </Dialog>
  );
}

/** What deleting would do, then the delete itself by the token of that preview. */
export function DeleteDialog(props: { pair: string; paths: string[]; onClose: () => void; onDeleted: () => void; onFailed: () => void }) {
  const [preview, setPreview] = useState<CloudDeletePreview | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [again, setAgain] = useState(0);
  useEffect(() => {
    let live = true;
    setPreview(null);
    setErr("");
    api.cloudDeletePreview(props.pair, props.paths).then((p) => { if (live) setPreview(p); }, (e) => { if (live) { setErr(errText(e)); props.onFailed(); } });
    return () => { live = false; };
  }, [again]);
  const go = () => {
    setBusy(true);
    api.cloudDelete(props.pair, preview!.token).then(props.onDeleted, (e) => { setBusy(false); setPreview(null); setErr(errText(e)); props.onFailed(); });
  };
  const name = props.paths.length === 1 ? `"${props.paths[0].split("/").pop()}"` : plural(props.paths.length, "item");
  return (
    <Dialog title={`Delete ${name}?`} onClose={() => { if (!busy) props.onClose(); }} keepOnBackdrop>
      {err ? <Notice tone="bad">{err}</Notice> : !preview ? <Skeleton rows={2} label="Counting what would be deleted" /> : (
        <>
          <dl className="xp-figures">
            <div><dt>Files</dt><dd>{preview.files}</dd></div>
            <div><dt>Folders</dt><dd>{preview.folders}</dd></div>
            <div><dt>Size</dt><dd>{formatBytes(preview.bytes)}</dd></div>
          </dl>
          <p>{preview.bin ? <>Goes to the <strong>{preview.bin}</strong>, where you can get it back.</> : "This cloud has no bin, so CloudFerry will not delete here."}</p>
          {preview.local_files > 0 && (
            <Notice tone="warn">{plural(preview.local_files, "file")} will also leave your computer (kept in CloudFerry's trash).</Notice>
          )}
        </>
      )}
      <div className="buttons end">
        <button onClick={props.onClose} disabled={busy} autoFocus>Cancel</button>
        {err
          ? <button className="primary" onClick={() => setAgain((n) => n + 1)}>Check again</button>
          : <button className="danger-fill" disabled={!preview || !preview.bin || busy} onClick={go}>{busy ? "Deleting…" : "Delete"}</button>}
      </div>
    </Dialog>
  );
}

export function PropertiesDialog(props: { items: CloudEntry[]; path: string; label: string; localDir: string; onClose: () => void }) {
  const { items } = props;
  const one = items.length === 1 ? items[0] : null;
  const size = items.reduce((n, e) => n + (e.is_dir || e.size < 0 ? 0 : e.size), 0);
  const folders = items.filter((e) => e.is_dir).length;
  const where = [props.label, ...props.path.split("/").filter(Boolean)].join(" / ");
  const rows: [string, string][] = one
    ? [
        ["Kind", one.is_dir ? "Folder" : isGoogleDoc(one) ? "Google Docs, Sheets or Slides file" : "File"],
        ["Size", one.is_dir || one.size < 0 ? "Not counted" : formatBytes(one.size)],
        ["Modified", hasTime(one.mod_time) ? formatTime(one.mod_time) : "Unknown"],
        ["In the cloud", where],
        ["On this computer", localText(one, props.localDir)],
        ["Sync", syncText(one, props.localDir)],
      ]
    : [
        ["Selected", [folders && plural(folders, "folder"), items.length - folders && plural(items.length - folders, "file")].filter(Boolean).join(", ")],
        ["Size of files", formatBytes(size)],
        ["In the cloud", where],
      ];
  const locked = items.find(isGoogleDoc) ?? items.find((e) => e.locked);
  return (
    <Dialog title={one ? one.name : "Properties"} onClose={props.onClose}>
      <dl className="xp-props">
        {rows.map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
      </dl>
      {locked && <p className="xp-note"><Icon name="lock" size={16} />{lockReason(locked)}</p>}
      <div className="buttons end"><button onClick={props.onClose} autoFocus>Close</button></div>
    </Dialog>
  );
}
