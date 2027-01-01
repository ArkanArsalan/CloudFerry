// The cloud drive of the mock: a small tree in memory, so every file action of the Cloud tab works.
import type { Api, CloudEdit, CloudEntry, CloudJob, Conflicting } from "./api";
import { baseName, clashes, joinPath, parentPath } from "./explorerModel";

const MIN = 60_000;
const DAY = 24 * 60 * MIN;
const MB = 1024 ** 2;
const SYNCED = "Fedora Link";
const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

export type CloudCalls = Pick<Api, "listCloud" | "cloudStartJob" | "cloudJobs" | "cloudCancelJob" | "cloudOpen" | "showLocal" | "pickFolder" |
  "pickFiles" | "cloudMkdir" | "cloudRename" | "cloudMove" | "cloudDeletePreview" | "cloudDelete" | "cloudEdits" | "cloudUploadEdit" | "cloudDiscardEdit" | "onFilesDropped">;

export function mockCloud(fail: () => string | undefined, provider: () => string | undefined): CloudCalls {
  const iso = (ago: number) => new Date(Date.now() - ago).toISOString();
  const dir = (name: string, mod = 20 * DAY, over: Partial<CloudEntry> = {}): CloudEntry => ({ name, is_dir: true, size: -1, mod_time: iso(mod), sync: "", locked: "", google_doc: false, ...over });
  const file = (name: string, size: number, mod: number, over: Partial<CloudEntry> = {}): CloudEntry => ({ name, is_dir: false, size, mod_time: iso(mod), sync: "", locked: "", google_doc: false, ...over });
  const gdoc = (name: string, mod: number): CloudEntry => file(name, -1, mod, { locked: "google_doc", google_doc: true });
  const google = () => provider() === "gdrive";
  const binName = () => (google() ? "Google Drive bin" : provider() === "onedrive" ? "OneDrive recycle bin" : "iCloud trash (Recently Deleted)");
  const tree = new Map<string, CloudEntry[]>(Object.entries({
    "": [dir(SYNCED, 2 * MIN, { sync: "cloud_folder", locked: "cloud_folder" }), dir("Keynote", 40 * DAY), dir("Shared photos", 9 * DAY), dir("Empty folder", 70 * DAY),
      file("Budget 2026.numbers", 412 * 1024, 3 * DAY), file("Holiday film.mov", 1400 * MB, 20 * DAY), file("Recipe.pdf", 1.8 * MB, 90 * DAY)],
    [SYNCED]: [dir("Documents", 180 * MIN, { sync: "on", locked: "synced_folder" }), dir("Pictures", 5 * DAY, { sync: "off" }),
      file(".cloudferry-check", 64, DAY, { locked: "marker" }), file("notes.txt", 2048, 360 * MIN)],
    [`${SYNCED}/Documents`]: [dir("Taxes 2025", 8 * DAY), file("CV.docx", 96 * 1024, 12 * DAY), file("Contract.pdf", 3.2 * MB, 30 * DAY)],
    [`${SYNCED}/Documents/Taxes 2025`]: [file("return.pdf", 220 * 1024, 8 * DAY)],
    [`${SYNCED}/Pictures`]: [],
    Keynote: [file("Launch talk.key", 48 * MB, 40 * DAY), file("Team offsite.key", 12.5 * MB, 120 * DAY)],
    "Shared photos": [dir("Holiday", 9 * DAY), file("IMG_0001.jpg", 3.4 * MB, 9 * DAY), file("IMG_0002.jpg", 2.9 * MB, 9 * DAY)],
    "Shared photos/Holiday": [],
    "Empty folder": [],
  }));
  const jobs: CloudJob[] = [];
  let seq = 0;
  const opened = (path: string) => `/home/arkan/.cache/cloudferry/open/icloud/x/${baseName(path)}`;
  const edit = (path: string, state: CloudEdit["state"]): CloudEdit => ({ id: `e${++seq}`, path, local: opened(path), state });
  let edits = [edit("Recipe.pdf", "modified"), edit("Keynote/Launch talk.key", "conflict")];
  let token = "";
  let doomed: string[] = [];

  const check = async (ms = 300) => {
    await sleep(ms);
    const m = fail();
    if (m) throw new Error(m);
  };
  const entries = (path: string) => {
    const e = tree.get(path);
    if (!e) throw new Error("That folder does not exist in iCloud Drive.");
    return e;
  };
  const find = (path: string) => entries(parentPath(path)).find((e) => e.name === baseName(path));
  const localDir = (path: string) => {
    if (path === SYNCED) return "/home/arkan";
    return path === `${SYNCED}/Documents` || path.startsWith(`${SYNCED}/Documents/`) ? `/home/arkan${path.slice(SYNCED.length)}` : "";
  };
  const freeName = (name: string, dest: string, conflict: Conflicting) => {
    if (!clashes([name], entries(dest)).length) return name;
    if (conflict === "skip") return "";
    if (!conflict) throw new Error(`"${name}" already exists there.`);
    const dot = name.lastIndexOf(".");
    return dot > 0 ? `${name.slice(0, dot)} (1)${name.slice(dot)}` : `${name} (1)`;
  };
  const put = (dest: string, e: CloudEntry, from: string) => {
    entries(dest).push(e);
    if (!e.is_dir) return;
    const to = joinPath(dest, e.name);
    tree.set(to, []);
    for (const c of tree.get(from) ?? []) put(to, { ...c }, joinPath(from, c.name));
  };
  const drop = (path: string) => {
    tree.set(parentPath(path), entries(parentPath(path)).filter((e) => e.name !== baseName(path)));
    for (const k of [...tree.keys()]) if (k === path || k.startsWith(`${path}/`)) tree.delete(k);
  };
  const count = (path: string, e: CloudEntry, out: { files: number; folders: number; bytes: number; local_files: number }) => {
    if (e.is_dir) {
      out.folders++;
      for (const c of tree.get(path) ?? []) count(joinPath(path, c.name), c, out);
    } else {
      out.files++;
      out.bytes += Math.max(0, e.size);
      if (!e.google_doc && localDir(parentPath(path))) out.local_files++;
    }
  };

  return {
    async listCloud(_p, path) {
      await check();
      const inside = path === SYNCED || path.startsWith(`${SYNCED}/`);
      // Google documents exist in Google Drive only.
      if (google() && path === "" && !find("Trip plan")) tree.get("")!.push(gdoc("Trip plan", 2 * DAY), gdoc("Household budget", 6 * DAY));
      if (google() && path === SYNCED && !find(`${SYNCED}/Meeting notes`)) tree.get(SYNCED)!.push(gdoc("Meeting notes", DAY));
      const sorted = [...entries(path)].sort((a, b) => Number(b.is_dir) - Number(a.is_dir) || a.name.localeCompare(b.name));
      return {
        path, cloud_folder: SYNCED, inside_cloud_folder: inside, local_dir: localDir(path), bin: binName(),
        entries: sorted.map((e) => ({ ...e })),
      };
    },
    async cloudStartJob(_p, req) {
      await check(150);
      if (jobs.some((j) => j.state === "running")) throw new Error("Another transfer is running. Wait for it or cancel it first.");
      const sizes = req.paths.map((p) => (req.kind === "upload" ? 24 * MB : Math.max(0, find(p)?.size ?? 12 * MB)));
      const job: CloudJob = {
        id: `j${++seq}`, kind: req.kind, state: "running", bytes_done: 0, bytes_total: Math.max(MB, sizes.reduce((a, b) => a + b, 0)),
        files_done: 0, files_total: req.paths.length, current: baseName(req.paths[0] ?? ""), error: "", results: [],
      };
      jobs.push(job);
      const timer = window.setInterval(() => {
        if (job.state !== "running") return clearInterval(timer);
        job.bytes_done = Math.min(job.bytes_total, job.bytes_done + job.bytes_total / (req.kind === "open" ? 2 : 8));
        if (job.bytes_done < job.bytes_total) return;
        clearInterval(timer);
        try {
          if (req.kind === "upload") {
            for (const p of req.paths) {
              const name = freeName(baseName(p), req.dest, req.conflict);
              if (name) put(req.dest, file(name, 24 * MB, 0), "");
            }
          } else if (req.kind === "copy") {
            for (const p of req.paths) {
              const name = freeName(baseName(p), req.dest, req.conflict);
              if (name) put(req.dest, { ...find(p)!, name, sync: "", locked: "" }, p);
            }
          }
          job.results = req.kind === "open" ? [opened(req.paths[0])] : [];
          if (req.kind === "open" && !localDir(parentPath(req.paths[0])) && !edits.some((e) => e.path === req.paths[0])) edits.push(edit(req.paths[0], "unchanged"));
          job.files_done = job.files_total;
          job.state = "done";
        } catch (e) {
          job.state = "failed";
          job.error = (e as Error).message;
        }
      }, 500);
      return { ...job };
    },
    async cloudJobs() { return jobs.map((j) => ({ ...j })); },
    async cloudCancelJob(_p, id) { const j = jobs.find((x) => x.id === id); if (j) j.state = "cancelled"; },
    async cloudOpen() {},
    async showLocal() {},
    async pickFolder() { return "/home/arkan/Downloads"; },
    async pickFiles() { return ["/home/arkan/Pictures/IMG_0001.jpg", "/home/arkan/Downloads/ticket.pdf"]; },
    async cloudMkdir(_p, path) {
      await check();
      if (clashes([baseName(path)], entries(parentPath(path))).length) throw new Error("That name already exists there.");
      put(parentPath(path), dir(baseName(path), 0), "\0");
    },
    async cloudRename(_p, path, newName) {
      await check();
      const e = find(path)!;
      put(parentPath(path), { ...e, name: newName, mod_time: iso(0) }, path);
      drop(path);
    },
    async cloudMove(_p, paths, destDir, conflict) {
      await check(600);
      for (const p of paths) {
        const name = freeName(baseName(p), destDir, conflict);
        if (!name) continue;
        put(destDir, { ...find(p)!, name }, p);
        drop(p);
      }
    },
    async cloudDeletePreview(_p, paths) {
      await check();
      const out = { files: 0, folders: 0, bytes: 0, local_files: 0 };
      for (const p of paths) count(p, find(p)!, out);
      doomed = paths;
      token = `t${++seq}`;
      return { ...out, bin: binName(), token };
    },
    async cloudDelete(_p, t) {
      await check(500);
      if (!token || t !== token) throw new Error("This list is out of date. Check again.");
      token = "";
      doomed.forEach(drop);
    },
    onFilesDropped: () => () => {},
    async cloudEdits() { return edits.map((e) => ({ ...e })); },
    async cloudUploadEdit(_p, id) {
      await check(150);
      if (jobs.some((j) => j.state === "running")) throw new Error("Another transfer is running. Wait for it or cancel it first.");
      const e = edits.find((x) => x.id === id);
      if (!e) throw new Error("That edited copy is gone.");
      const size = Math.max(MB, find(e.path)?.size ?? MB);
      const job: CloudJob = {
        id: `j${++seq}`, kind: "upload", state: "running", bytes_done: 0, bytes_total: size,
        files_done: 0, files_total: 1, current: baseName(e.path), error: "", results: [],
      };
      jobs.push(job);
      const timer = window.setInterval(() => {
        if (job.state !== "running") return clearInterval(timer);
        job.bytes_done = Math.min(size, job.bytes_done + size / 4);
        if (job.bytes_done < size) return;
        clearInterval(timer);
        const dir = parentPath(e.path);
        const old = find(e.path)!;
        if (e.state === "conflict") {
          const dot = old.name.lastIndexOf(".");
          const name = `${old.name.slice(0, dot)} (conflicted copy ${iso(0).slice(0, 10)})${old.name.slice(dot)}`;
          put(dir, { ...old, name, mod_time: iso(0) }, "");
          job.results = [dir ? `${dir}/${name}` : name];
        } else {
          old.mod_time = iso(0);
          job.results = [e.path];
        }
        edits = edits.filter((x) => x.id !== id);
        job.files_done = 1;
        job.state = "done";
      }, 500);
      return { ...job };
    },
    async cloudDiscardEdit(_p, id) { await check(); edits = edits.filter((e) => e.id !== id); },
  };
}
