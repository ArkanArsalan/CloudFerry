// A folder set up the old way (one local folder paired with one cloud folder), still usable.
import { api, Pair } from "./api";
import { Bar, CopyHelp } from "./ui";
import DeleteGuard from "./DeleteGuard";
import { Progress, formatBytes, guardStopped, pairDetail, percent, relativeTime, stateText } from "./model";

export function PairCard(props: {
  pair: Pair; progress?: Progress; busy: boolean; now: number; conflicts: number;
  showConflicts: () => void; openSignIn: () => void; openFolders: () => void;
  act: (f: () => Promise<unknown>) => Promise<boolean>;
}) {
  const { pair: p, progress, busy, now, act, conflicts } = props;
  const pct = percent(progress);
  const detail = pairDetail(p);
  return (
    <section className="card legacy" aria-label={p.name}>
      <div className="card-head row">
        <h2>{p.name}</h2>
        <span className={`chip ${p.state === "idle" ? "ok" : p.state === "syncing" || p.state === "pending" ? "info" : p.state === "auth-required" || p.state === "error" || p.state === "blocked" ? "bad" : "warn"}`}>{stateText(p.state)}</span>
      </div>
      <p className="muted paths">{p.local} ↔ {p.remote}</p>
      {detail && (p.state === "auth-required" && !p.can_sign_in ? <CopyHelp text={detail} /> : <p>{detail}</p>)}
      {p.state === "syncing" && (
        <div className="banner-progress">
          <Bar value={pct} label="Sync progress" />
          <p className="muted">{progress ? `${pct === null ? "" : pct + "% · "}${formatBytes(progress.bytes)}${progress.total_bytes > 0 ? " of " + formatBytes(progress.total_bytes) : ""}${progress.file ? " · " + progress.file : ""}` : "Starting…"}</p>
        </div>
      )}
      {guardStopped(p) && <DeleteGuard pair={p} busy={busy} act={act} onDismiss={() => {}} />}
      <p className="muted">Last sync: {relativeTime(p.last_sync, now)} · {p.pending} change{p.pending === 1 ? "" : "s"} waiting</p>
      <div className="buttons">
        <button disabled={busy || p.paused || !p.linked || p.state === "syncing"} onClick={() => act(() => api.syncNow(p.name))}>Sync now</button>
        {p.paused
          ? <button disabled={busy} onClick={() => act(() => api.resume(p.name))}>Resume</button>
          : <button disabled={busy} onClick={() => act(() => api.pause(p.name))}>Pause</button>}
        <button onClick={() => act(() => api.openFolder(p.name))}>Open folder</button>
        {p.linked && <button onClick={props.openFolders}>Folders…</button>}
        {p.state === "auth-required" && p.can_sign_in && <button className="primary" onClick={props.openSignIn}>Sign in again</button>}
        {conflicts > 0 && <button onClick={props.showConflicts}>Conflicts ({conflicts})</button>}
      </div>
    </section>
  );
}
