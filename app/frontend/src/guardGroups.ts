// Groups the files the delete guard stopped by their parent folder. Pure, no runtime imports.
export interface GuardGroup { folder: string; names: string[]; summary: string }

/** One group per parent folder, in first-seen order. Files at the top level go in the group "Home folder". */
export function groupByParent(names: string[], top = "Home folder"): GuardGroup[] {
  const map = new Map<string, string[]>();
  for (const n of names) {
    const i = n.lastIndexOf("/");
    const folder = i > 0 ? n.slice(0, i) : top;
    const file = i > 0 ? n.slice(i + 1) : n;
    const list = map.get(folder);
    if (list) list.push(file); else map.set(folder, [file]);
  }
  return [...map].map(([folder, files]) => ({ folder, names: files, summary: `${folder}: ${files.length} file${files.length === 1 ? "" : "s"}` }));
}
