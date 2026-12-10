import { useState } from "react";
import { api, Pair } from "./api";
import { Dialog } from "./ui";
import { Icon } from "./icons";
import { deleteCountText, guardFolders } from "./model";
import { groupByParent } from "./guardGroups";
import { cloudLabel, cloudTrash, shortCloud } from "./cloud";

/**
 * Shown when the delete guard stopped a sync. Nothing is deleted until the user confirms twice
 * (the button, then the dialog). The confirm is never remembered: a later stop asks again.
 */
export default function DeleteGuard(props: {
  pair: Pair; busy: boolean; act: (f: () => Promise<unknown>) => Promise<boolean>; onDismiss: () => void;
}) {
  const { pair: p, busy, act, onDismiss } = props;
  const [asking, setAsking] = useState(false);
  const trash = cloudTrash(shortCloud(cloudLabel(p)));
  const names = p.would_delete ?? [];
  const count = deleteCountText(names.length);
  const folders = guardFolders(names);
  const where = folders.length === 0 ? "" : folders.length === 1 ? ` in ${folders[0]}` : ` in ${folders.join(", ")}`;
  const files = names.length === 1 ? "file" : "files";
  const groups = groupByParent(names); // the daemon lists at most 50 names, so all fit; counts match the headline
  return (
    <section className="card guard" aria-labelledby="guard-title">
      <h2 id="guard-title"><Icon name="shield" size={20} /> CloudFerry stopped a sync</h2>
      <p>
        <strong>{count}{where} would be deleted.</strong> Nothing has been deleted.
      </p>
      {names.length > 0 && (
        <div className="guard-list" tabIndex={0} role="group" aria-label="Files that would be deleted">
          {groups.map((g) => (
            <details key={g.folder} open={groups.length === 1}>
              <summary>{g.summary}</summary>
              <ul>{g.names.map((n) => <li key={n}>{n}</li>)}</ul>
            </details>
          ))}
        </div>
      )}
      <p className="muted">
        If you allow it, deleted files go to CloudFerry's trash on this computer and to {trash}. You can bring them back from there.
      </p>
      <div className="buttons">
        <button disabled={busy} onClick={() => act(() => api.openFolder(p.name))}>Open the folder to check</button>
        <button className="danger" disabled={busy} onClick={() => setAsking(true)}>Move {count} to trash…</button>
        <button className="quiet" onClick={onDismiss}>Not now</button>
      </div>
      {asking && (
        <Dialog title={`Delete ${count}?`} onClose={() => setAsking(false)}>
          <p>CloudFerry will delete {count}{where} on the other side too. They are moved to the trash, not erased: you can bring them back from the Trash tab.</p>
          <p className="muted">CloudFerry runs one sync now. If it stops again, it asks you again.</p>
          <div className="buttons">
            <button className="danger" disabled={busy} onClick={async () => { setAsking(false); await act(() => api.confirmDeletes(p.name)); }}>
              Yes, delete {names.length >= 50 ? "these" : names.length} {files}
            </button>
            <button onClick={() => setAsking(false)}>Cancel</button>
          </div>
        </Dialog>
      )}
    </section>
  );
}
