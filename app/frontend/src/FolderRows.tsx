import type { ReactNode } from "react";
import type { HomeFolderInfo, HomeRootFiles } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import { formatBytes } from "./model";

/** Key of the "files directly in your home folder" row (not a valid folder name). */
export const ROOT_KEY = "/";

/** "counting…" while the daemon is still measuring (size_bytes is -1). */
export function sizeText(n: number): string {
  return n < 0 ? "counting…" : formatBytes(n);
}

/** True while any shown size is still being counted. */
export function counting(folders: HomeFolderInfo[]): boolean {
  return folders.some((f) => f.size_bytes < 0);
}

/**
 * One row per folder directly in the home folder, plus the root-files row.
 * The caller decides what a toggle means (select in setup, preview in the app).
 */
export default function FolderRows(props: {
  folders: HomeFolderInfo[];
  root: HomeRootFiles | null | undefined;
  isOn: (key: string) => boolean;
  onToggle: (key: string, next: boolean) => void;
  disabled: (key: string) => boolean;
  extra?: (key: string) => ReactNode;
}) {
  const { folders, root, isOn, onToggle, disabled, extra } = props;

  const row = (key: string, title: string, sub: string, size: string, note: string, off: boolean) => (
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
            disabled={off} onChange={(e) => onToggle(key, e.target.checked)} />
          <span className="track" aria-hidden="true" />
        </label>
      </div>
      {extra?.(key)}
    </li>
  );

  return (
    <ul className="frows">
      {root && row(ROOT_KEY, "Files directly in your home folder",
        `${root.count} file${root.count === 1 ? "" : "s"}, not inside any folder`, sizeText(root.size_bytes), "", disabled(ROOT_KEY))}
      {folders.map((f) => row(f.name, f.name, `~/${f.name}`, sizeText(f.size_bytes),
        f.reason || f.note || (f.where === "cloud" ? "Only in iCloud so far. It will be downloaded to your home folder." : ""),
        disabled(f.name)))}
    </ul>
  );
}
