// The in-between stages of a folder (D-049): check queued, checking, checked (waits for Start), then the first sync.
import type { CheckInfo, LinkPreview } from "./api";
import { Bar, Dialog, Notice } from "./ui";
import { Icon } from "./icons";
import { PreviewBody } from "./Preview";
import { useCloud } from "./cloudContext";

/** States in which a folder can only be cancelled (and Review/Start when checked). */
const IN_BETWEEN = new Set(["check_queued", "checking", "checked", "queued", "linking"]);
export const inBetween = (state: string) => IN_BETWEEN.has(state);

/** States that move by themselves: the folder list is read again every few seconds. */
const MOVING = new Set(["check_queued", "checking", "queued", "linking"]);
export const moving = (state: string) => MOVING.has(state);

const num = (n: number) => n.toLocaleString("en-US");

/** "312 to upload · 12 to download · 3 replaced by a newer version (older kept in the trash) · 2 kept twice", or "Nothing to change". */
export function checkSummary(r: LinkPreview): string {
  const parts = [
    r.upload_count > 0 ? `${num(r.upload_count)} to upload` : "",
    r.download_count > 0 ? `${num(r.download_count)} to download` : "",
    (r.replaced_count ?? 0) > 0 ? `${num(r.replaced_count)} replaced by a newer version (older kept in the trash)` : "",
    r.rename_count > 0 ? `${num(r.rename_count)} kept twice` : "",
  ].filter(Boolean);
  return parts.length > 0 ? parts.join(" · ") : "Nothing to change";
}

/** "Checking… 1,240 of 3,500 files" or "Listing files…" while the total is still unknown. */
export function checkingText(c: CheckInfo | null | undefined): string {
  if (!c || c.total < 0) return "Listing files…";
  return `Checking… ${num(c.checked)} of ${num(c.total)} files`;
}

export function checkPercent(c: CheckInfo | null | undefined): number | null {
  if (!c || c.total <= 0) return null;
  return Math.min(100, Math.round((c.checked / c.total) * 100));
}

/** The line of a folder row in the check stages (the first sync keeps its own progress line). */
export function StageDetail(props: {
  name: string; state: string; check?: CheckInfo | null; ahead: number; busy: boolean;
  onCancel: () => void; onReview: () => void; onStart: () => void;
}) {
  const { name, state, check, ahead, busy } = props;
  const cancel = <button disabled={busy} onClick={props.onCancel} aria-label={`Cancel ${name}`}>Cancel</button>;
  if (state === "check_queued") {
    return (
      <div className="frow-link" data-stage={state}>
        <div className="frow-bar"><span className="muted">Waiting to be checked ({ahead} ahead)</span></div>
        {cancel}
      </div>
    );
  }
  if (state === "checking") {
    return (
      <div className="frow-link" data-stage={state}>
        <div className="frow-bar">
          <Bar value={checkPercent(check)} label={`Checking ${name}`} />
          <span className="muted trunc">
            {checkingText(check)}{check?.mode === "quick" ? " (quick check)" : ""}{check?.file ? ` · comparing ${check.file}` : ""}
          </span>
        </div>
        {cancel}
      </div>
    );
  }
  if (state === "checked") {
    const r = check?.result;
    return (
      <div className="frow-link checked" data-stage={state}>
        <div className="frow-bar">
          <span className="summary">
            {check?.mode === "quick" && <span className="chip warn quick-chip"><Icon name="search" size={12} />Quick check</span>}
            {r ? checkSummary(r) : "Checked"}
          </span>
          {check?.mode === "quick" && <span className="muted">Compared size and date only. A difference it missed is not lost: the overwritten copy goes to the trash.</span>}
        </div>
        <span className="stage-buttons">
          <button disabled={busy || !r} onClick={props.onReview} aria-label={`Review ${name}`}>Review</button>
          <button className="primary" disabled={busy || !r} onClick={props.onStart} aria-label={`Start syncing ${name}`}>Start</button>
          {cancel}
        </span>
      </div>
    );
  }
  return null;
}

/** Full or quick check, asked only for large folders that exist on both sides. */
export function QuickDialog(props: { name: string; busy: boolean; onPick: (mode: "full" | "quick") => void; onClose: () => void }) {
  const { name: cloud } = useCloud();
  return (
    <Dialog title={`Check ${props.name} first`} onClose={props.onClose}>
      <p className="muted">CloudFerry compares this folder with {cloud} before it syncs anything. If it finds nothing to decide, syncing starts by itself; otherwise it waits for your Start.</p>
      <div className="choices">
        <button className="primary choice" disabled={props.busy} autoFocus onClick={() => props.onPick("full")}>
          <b>Full check</b><span>Safest. Can take hours for large folders.</span>
        </button>
        <button className="choice" disabled={props.busy} onClick={() => props.onPick("quick")}>
          <b>Quick check</b><span>Minutes. Compares size and date only.</span>
        </button>
      </div>
      <div className="buttons"><button onClick={props.onClose}>Cancel</button></div>
    </Dialog>
  );
}

/** The details of a finished check: what Start would do. */
export function ReviewDialog(props: { name: string; check: CheckInfo; busy: boolean; onStart: () => void; onClose: () => void }) {
  const r = props.check.result;
  return (
    <Dialog title={`Review ${props.name}`} onClose={props.onClose} wide>
      {props.check.mode === "quick" && (
        <Notice tone="warn">Quick check: only size and date were compared. A difference it missed is not lost: the overwritten copy goes to the trash.</Notice>
      )}
      {r ? (
        <>
          <p className="muted">This is what Start will do. No file is deleted: files that differ on both sides are kept as two versions.</p>
          <PreviewBody preview={r} />
        </>
      ) : <p className="muted">The result is not available. Cancel and check again.</p>}
      <div className="buttons">
        <button className="primary" disabled={props.busy || !r} onClick={props.onStart}>Start</button>
        <button onClick={props.onClose}>Close</button>
      </div>
    </Dialog>
  );
}
