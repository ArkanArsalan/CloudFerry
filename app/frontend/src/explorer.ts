// Pure helpers of the Cloud tab (Explorer.tsx): paths of the cloud are relative to its root, "" = the root.

import { words } from "./platform.ts";

export interface Crumb { label: string; path: string }

export const ROOT_LABEL = "iCloud Drive";

/** "A/B" -> ["A", "B"]; "" -> []. */
export function splitPath(path: string): string[] {
  return path.split("/").filter((p) => p !== "");
}

export function joinPath(dir: string, name: string): string {
  return dir ? `${dir}/${name}` : name;
}

/** The clickable trail: the root first, then one crumb per folder. */
export function crumbs(path: string, rootLabel = ROOT_LABEL): Crumb[] {
  const out: Crumb[] = [{ label: rootLabel, path: "" }];
  let acc = "";
  for (const part of splitPath(path)) {
    acc = joinPath(acc, part);
    out.push({ label: part, path: acc });
  }
  return out;
}

/** Size text of a row: nothing for folders and for sizes the cloud does not give (-1). */
export function sizeText(isDir: boolean, size: number, fmt: (n: number) => string): string {
  return isDir || size < 0 ? "" : fmt(size);
}

/** Badge text for the "sync" field of an entry; "" when there is none. */
export function syncBadge(sync: string): string {
  switch (sync) {
    case "cloud_folder": return "Synced by CloudFerry";
    case "on": return "On";
    case "off": return "Off";
    default: return "";
  }
}

/** False for a missing, unparsable or zero time (Go's "0001-01-01T00:00:00Z"): show nothing then. */
export function hasTime(iso: string | null | undefined): boolean {
  if (!iso) return false;
  const t = Date.parse(iso);
  return !Number.isNaN(t) && new Date(t).getUTCFullYear() >= 1971;
}

/* ---- file actions (spec #8) ---- */

export type Conflicting = "" | "keep_both" | "skip";
export type JobKind = "open" | "download" | "upload" | "copy";

export interface CloudJobRequest { kind: JobKind; paths: string[]; dest: string; conflict: Conflicting }

export interface CloudJob {
  id: string; kind: JobKind; state: string; bytes_done: number; bytes_total: number;
  files_done: number; files_total: number; current: string; error: string; results: string[] | null;
}

export interface CloudDeletePreview { files: number; folders: number; bytes: number; local_files: number; bin: string; token: string }

/** Files dropped from the computer; `target` is the cloud folder of the drop target. */
export interface FilesDropped { paths: string[]; target: string }

/** Opening a file larger than this asks first. */
export const BIG_FILE = 500 * 1024 * 1024;

interface Item { name: string; is_dir: boolean; locked?: string; sync?: string }

export function baseName(path: string): string {
  return path.replace(/\/+$/, "").split("/").pop() ?? "";
}

export function parentPath(path: string): string {
  return splitPath(path).slice(0, -1).join("/");
}

export interface Selection { names: string[]; anchor: string }
export const NO_SELECTION: Selection = { names: [], anchor: "" };

/** A click as in a file manager: plain selects one, Ctrl toggles, Shift takes the range from the anchor. */
export function select(sel: Selection, order: string[], name: string, mod: { ctrl?: boolean; shift?: boolean } = {}): Selection {
  if (mod.shift) {
    const a = order.indexOf(sel.anchor);
    const b = order.indexOf(name);
    if (a >= 0 && b >= 0) {
      const range = order.slice(Math.min(a, b), Math.max(a, b) + 1);
      return { names: mod.ctrl ? [...new Set([...sel.names, ...range])] : range, anchor: sel.anchor };
    }
  }
  if (mod.ctrl) {
    const has = sel.names.includes(name);
    return { names: has ? sel.names.filter((n) => n !== name) : [...sel.names, name], anchor: name };
  }
  return { names: [name], anchor: name };
}

/** A Google Docs, Sheets or Slides file (spec #10): it exists only in Google Drive. */
export function isGoogleDoc(e: Item): boolean {
  return e.locked === "google_doc";
}

export function lockReason(e: Item): string {
  switch (e.locked) {
    case "google_doc": return "Google Docs, Sheets and Slides stay in Google Drive; open them there.";
    case "cloud_folder": return "CloudFerry syncs through this folder, so it cannot be renamed, moved or deleted here.";
    case "synced_folder": return `${e.name} is switched on for sync. Switch it off on the Status page first.`;
    case "marker": return "CloudFerry uses this to keep your files safe, so it cannot be renamed, moved or deleted.";
    default: return "";
  }
}

export type ActionId = "web" | "open" | "show" | "download" | "cut" | "clip" | "paste" | "copy" | "move" | "rename" | "delete" | "properties";

/** What may be done with a selection; `note` says why something is missing. Locked items are all or nothing. */
export function actionsFor(items: Item[], ctx: { bin: string; localDir: string; canPaste?: boolean }): { actions: ActionId[]; note: string } {
  if (items.length === 0) return { actions: [], note: "" };
  // One Google document in the selection takes every file action away.
  const doc = items.find(isGoogleDoc);
  if (doc) return { actions: ["web", "properties"], note: lockReason(doc) };
  const one = items.length === 1 ? items[0] : null;
  const locked = items.find((e) => e.locked);
  const actions: ActionId[] = [];
  if (one) actions.push("open");
  if (one && ctx.localDir && one.sync !== "off") actions.push("show");
  actions.push("download");
  if (!locked) actions.push("cut");
  actions.push("clip");
  if (one?.is_dir && ctx.canPaste) actions.push("paste");
  actions.push("copy");
  if (!locked) {
    actions.push("move");
    if (one) actions.push("rename");
    if (ctx.bin) actions.push("delete");
  }
  actions.push("properties");
  let note = locked ? lockReason(locked) : "";
  if (!note && !ctx.bin) note = "Delete is not offered for this cloud: deleted files could not be brought back.";
  return { actions, note };
}

/** Why these items cannot be cut (or copied), or "". */
export function takeBlocker(cut: boolean, items: Item[]): string {
  const stop = items.find(isGoogleDoc) ?? (cut ? items.find((e) => e.locked) : undefined);
  return stop ? lockReason(stop) : "";
}

/** "On this computer" of Properties; `localDir` mirrors the folder of the entry ("" = none). */
export function localText(e: Item, localDir: string): string {
  if (isGoogleDoc(e)) return "Not synced: it stays in Google Drive";
  return localDir && e.sync !== "off" ? words().path(joinPath(localDir, e.name)) : "Not synced";
}

/** "Sync" of Properties. */
export function syncText(e: Item, localDir: string): string {
  if (isGoogleDoc(e)) return "Not synced";
  return syncBadge(e.sync ?? "") || (localDir ? "Synced with this folder" : "Not synced");
}

/** The names that already exist in the destination, ignoring case. */
export function clashes(names: string[], existing: { name: string }[]): string[] {
  const have = new Set(existing.map((e) => e.name.toLowerCase()));
  return names.filter((n) => have.has(n.toLowerCase()));
}

/** Why a new name cannot be used, or "". `current` is the name being renamed. */
export function nameError(name: string, existing: { name: string }[], current = ""): string {
  if (!name.trim()) return "Type a name.";
  if (name === "." || name === ".." || name.includes("/")) return 'A name cannot be ".", ".." or contain "/".';
  if (name.toLowerCase().startsWith(".cloudferry-")) return 'Names starting with ".cloudferry-" are used by CloudFerry.';
  const others = existing.filter((e) => e.name !== current);
  return clashes([name], others).length ? `Something named "${name}" is already here.` : "";
}

/** A folder can take these items unless it is one of them, inside one, or (for a move) where they already are. */
export function canDropInto(dest: string, sources: string[], move: boolean): boolean {
  return sources.every((s) => dest !== s && !dest.startsWith(`${s}/`) && !(move && parentPath(s) === dest));
}

/** A move that takes files off this computer: they are mirrored here and the destination is not. */
export function leavesComputer(items: Item[], localDir: string, destLocalDir: string): boolean {
  return !!localDir && !destLocalDir && items.some((e) => e.sync !== "off");
}

/** What Ctrl+X or Ctrl+C took: entries of the folder `dir`; `localDir` is its mirror here. */
export interface Clipboard<T extends Item = Item> { pair: string; cut: boolean; dir: string; localDir: string; items: T[] }

/** Why the clipboard cannot be pasted into `dest`, or "". */
export function pasteBlocker(clip: Clipboard, pair: string, dest: string): string {
  if (clip.pair !== pair) return "Paste works within one account. These came from another one.";
  const sources = clip.items.map((e) => joinPath(clip.dir, e.name));
  if (canDropInto(dest, sources, clip.cut)) return "";
  if (clip.cut && clip.dir === dest) return `Already in this folder. Open another folder, then paste.`;
  return "A folder cannot be pasted into itself.";
}

/** A copy opened from the cloud that CloudFerry follows (spec #8, phase 3). */
export interface CloudEdit { id: string; path: string; local: string; state: "unchanged" | "modified" | "conflict" }

/** The edits the user has to decide about: changed ones, conflicts first. */
export function pendingEdits(edits: CloudEdit[]): CloudEdit[] {
  return edits.filter((e) => e.state !== "unchanged").sort((a, b) => Number(b.state === "conflict") - Number(a.state === "conflict") || a.path.localeCompare(b.path));
}

/** What to say once an edit is uploaded; `target` is where it went. "" = nothing to say. */
export function uploadedText(edit: CloudEdit, target: string | undefined): string {
  if (!target) return "";
  if (target !== edit.path) return `Uploaded your changes as "${baseName(target)}". The cloud file was not overwritten.`;
  return edit.state === "conflict" ? `Uploaded "${baseName(target)}" under its original name.` : "";
}

export function jobRunning(j: { state: string }): boolean {
  return j.state === "running" || j.state === "queued";
}

export function jobPercent(j: { bytes_done: number; bytes_total: number }): number | null {
  return j.bytes_total > 0 ? Math.min(100, Math.round((j.bytes_done / j.bytes_total) * 100)) : null;
}

export function jobTitle(j: { kind: JobKind; state: string }): string {
  const words: Record<JobKind, [string, string, string]> = {
    open: ["Opening", "Opened", "Could not open"],
    download: ["Saving to this computer", "Saved to this computer", "Could not save"],
    upload: ["Uploading", "Uploaded", "Upload failed"],
    copy: ["Copying", "Copied", "Copy failed"],
  };
  if (jobRunning(j)) return words[j.kind][0];
  if (j.state === "done") return words[j.kind][1];
  return j.state.startsWith("cancel") ? "Cancelled" : words[j.kind][2];
}

/** The daemon refused because the name is taken. */
export function isExistsError(message: string): boolean {
  return /already (exists|there)|name is taken/i.test(message);
}

export function plural(n: number, one: string): string {
  return `${n} ${one}${n === 1 ? "" : "s"}`;
}
