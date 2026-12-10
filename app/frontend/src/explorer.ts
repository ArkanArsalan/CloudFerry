// Pure helpers of the Cloud tab (Explorer.tsx): paths of the cloud are relative to its root, "" = the root.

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
