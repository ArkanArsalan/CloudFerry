import type { ReactNode } from "react";
import { useCloud } from "./cloudContext";
import type { HomeFolderInfo, HomeRootFiles, ProgressData } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import { formatBytes } from "./model";
import { words } from "./platform";

import { ROOT_KEY } from "./model";
export { ROOT_KEY };

/** "counting…" while the daemon is still measuring (size_bytes is -1). */
export function sizeText(n: number): string {
  return n < 0 ? "counting…" : formatBytes(n);
}

/** True while any shown size is still being counted. */
export function counting(folders: HomeFolderInfo[]): boolean {
  return folders.some((f) => f.size_bytes < 0);
}

/** True while a folder's first link is queued or running in the daemon. */
export const settingUp = (state?: string) => state === "queued" || state === "linking";

/** "Documents": 45.0 MB of 307.0 MB (15%) · current file */
export function progressText(p?: ProgressData | null): string {
  if (!p) return "Starting…";
  const pct = p.total_bytes > 0 ? Math.min(100, Math.round((p.bytes / p.total_bytes) * 100)) : null;
  return `${pct === null ? "" : pct + "% · "}${formatBytes(p.bytes)}${p.total_bytes > 0 ? " of " + formatBytes(p.total_bytes) : ""}${p.file ? " · " + p.file : ""}`;
}

/** The live state of one first link: a waiting text, or a progress bar. */
export function LinkState(props: { state: string; progress?: ProgressData | null; label: string }) {
  const { state, progress, label } = props;
  if (state === "queued") return <span className="muted">Waiting for its turn…</span>;
  const pct = progress && progress.total_bytes > 0 ? Math.min(100, Math.round((progress.bytes / progress.total_bytes) * 100)) : undefined;
  return (
    <div className="progress">
      <progress max={100} value={pct} aria-label={`Setting up ${label}`} />
      <span className="muted">{progressText(progress)}</span>
    </div>
  );
}

/**
 * One row per folder directly in the home folder, plus the root-files row.
 * The caller decides what a toggle means (select in setup, preview in the app).
 */
export default function FolderRows(props: {
  folders: HomeFolderInfo[];
  /** The pair's local folder, which is the home folder. */
  home?: string;
  root: HomeRootFiles | null | undefined;
  isOn: (key: string) => boolean;
  onToggle: (key: string, next: boolean) => void;
  disabled: (key: string) => boolean;
  extra?: (key: string) => ReactNode;
  /** Stops a queued or running first link (shown as a Cancel button). */
  onCancel?: (key: string) => void;
}) {
  const { folders, root, isOn, onToggle, disabled, extra, onCancel } = props;
  const { name: cloud } = useCloud();

  const row = (key: string, title: string, sub: string, size: string, note: string, off: boolean, state?: string, progress?: ProgressData | null) => (
    <li key={key} className={`frow ${isOn(key) ? "on" : ""}`}>
      <div className="frow-main">
        <div className="frow-text">
          <strong>{title}</strong>
          <span className="muted">{sub}</span>
          {note && <span className="note">{note}</span>}
        </div>
        <span className={`size ${size === "counting…" ? "counting" : ""}`}>{size}</span>
        <label className="switch">
          <input type="checkbox" role="switch" aria-label={`Sync ${title}`} checked={isOn(key)}
            disabled={off || settingUp(state)} onChange={(e) => onToggle(key, e.target.checked)} />
          <span className="track" aria-hidden="true" />
        </label>
      </div>
      {settingUp(state) && (
        <div className="frow-link">
          <LinkState state={state!} progress={progress} label={title} />
          {onCancel && <button onClick={() => onCancel(key)} aria-label={`Cancel setting up ${title}`}>Cancel</button>}
        </div>
      )}
      {extra?.(key)}
    </li>
  );

  return (
    <ul className="frows">
      {root && row(ROOT_KEY, "Files directly in your home folder",
        `${root.count} file${root.count === 1 ? "" : "s"}, not inside any folder`, sizeText(root.size_bytes), root.note ?? "", disabled(ROOT_KEY), root.state, root.progress)}
      {folders.map((f) => row(f.name, f.name, words().homePath(props.home, f.name), sizeText(f.size_bytes),
        f.reason || f.note || (f.where === "cloud" ? `Only in ${cloud} so far. It will be downloaded to your home folder.` : ""),
        disabled(f.name), f.state, f.progress))}
    </ul>
  );
}
