// Mock data layer: every screen and state of docs/UI-PROMPT.md in a plain browser.
// Open the app with ?mock=<state> (see STATES). Actions work on a small in-memory world,
// so toggles, Sync now, Pause, Cancel, conflicts and Restore behave like the real thing.
// No network, no files.
import type {
  Api, Handlers, MockStart,
} from "./api";
import type {
  Config, Conflict, HistoryEntry, HomeFolderInfo, HomeFolderList, HomeRootFiles, LinkPreview, LoginStep, Pair, TrashItem,
} from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import { DaemonEvent, ROOT_KEY } from "./model";

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const iso = (ago: number) => new Date(Date.now() - ago).toISOString();
const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));
const GB = 1024 ** 3;
const MB = 1024 ** 2;

interface World {
  up: boolean;
  pairs: Pair[];
  folders: HomeFolderInfo[];
  root: HomeRootFiles;
  conflicts: Conflict[];
  history: HistoryEntry[];
  trash: TrashItem[];
  config: Config;
  /** Progress event of the running sync. */
  progress?: { bytes: number; total_bytes: number; transfers: number; file: string };
  /** Nothing moves by itself (screenshots); only the user's actions animate. */
  frozen: boolean;
  sizeOnly: boolean;
  loading: boolean;
  start: MockStart;
}

function pair(over: Partial<Pair> = {}): Pair {
  return {
    name: "icloud", local: "/home/arkan", remote: "icloud:Fedora Link", provider: "icloud", linked: true, home_mode: true,
    paused: false, state: "idle", reason: "", outcome: "OK", last_sync: iso(2 * MIN), last_attempt: iso(2 * MIN), next_retry: null,
    pending: 0, conflicts: [], would_delete: [], skipped: [], unreadable: [], web_url: "https://www.icloud.com/iclouddrive/",
    auth_help: "", auth_age_days: 3, ...over,
  } as Pair;
}

const folder = (name: string, size: number, on: boolean, over: Partial<HomeFolderInfo> = {}): HomeFolderInfo => ({
  name, state: on ? "on" : "off", reason: "", outcome: on ? "OK" : "", where: "local", size_bytes: size,
  suggested: ["Desktop", "Documents", "Pictures", "Music", "Videos", "Downloads", "Projects"].includes(name), ...over,
} as HomeFolderInfo);

function folders(on: boolean): HomeFolderInfo[] {
  return [
    folder("Desktop", 120 * MB, on), folder("Documents", 4.2 * GB, on), folder("Downloads", 1.8 * GB, on),
    folder("Games", 38 * GB, false), folder("Music", 12.4 * GB, on), folder("Pictures", 23.5 * GB, on),
    folder("Projects", 2.1 * GB, on), folder("Videos", 41 * GB, on),
    folder("Work notes", 18 * MB, false, { where: "both", note: "A folder with this name already exists in iCloud. Check the preview before switching it on." }),
    folder("Shared with family", 0, false, { where: "cloud", note: "Made on another device. It will be downloaded to your home folder." }),
  ];
}

const root = (on: boolean): HomeRootFiles => ({ state: on ? "on" : "off", count: 7, size_bytes: 3.4 * MB, outcome: on ? "OK" : "" } as HomeRootFiles);

const PATHS = [
  "Documents/Taxes 2025/return.pdf", "Documents/notes.txt", "Pictures/Holiday/IMG_2041.jpg", "Pictures/Holiday/IMG_2042.jpg",
  "Projects/cloudferry/README.md", "Desktop/shopping list.md", "Music/Albums/track 01.flac", "Downloads/invoice-1182.pdf",
  "Documents/Budget.ods", "Videos/birthday.mp4",
];

function makeHistory(): HistoryEntry[] {
  const out: HistoryEntry[] = [];
  const ops = ["upload", "download", "upload", "delete-local", "download", "upload", "conflict", "error"];
  for (let i = 0; i < 130; i++) {
    const op = ops[i % ops.length];
    const path = PATHS[i % PATHS.length].replace(".", i > 9 ? `-${i}.` : ".");
    const time = iso(i * 17 * MIN + 40_000);
    const id = 130 - i;
    if (op === "conflict") out.push({ id, time, pair: "icloud", kind: "conflict", op: i % 16 === 6 ? "resolved" : "detected", path, message: i % 16 === 6 ? "kept both" : path.replace(".", ".conflict1.") } as HistoryEntry);
    else if (op === "error") out.push({ id, time, pair: "icloud", kind: "error", op: "", path: "", message: "Could not reach iCloud. Trying again soon." } as HistoryEntry);
    else out.push({ id, time, pair: "icloud", kind: "transfer", op, path, message: "" } as HistoryEntry);
  }
  return out;
}

function makeTrash(): TrashItem[] {
  const run = (ago: number, id: string, items: [string, number][]) =>
    items.map(([path, size]) => ({ pair: "icloud", run_id: id, run_time: iso(ago), path, size }) as TrashItem);
  return [
    ...run(3 * HOUR, "r3", [["Documents/old draft.docx", 41_000], ["Documents/scan-0042.pdf", 2.4 * MB], ["Desktop/untitled.txt", 120]]),
    ...run(DAY + 2 * HOUR, "r2", [["Pictures/Holiday/IMG_1988.jpg", 3.1 * MB], ["Downloads/setup.rpm", 88 * MB]]),
    ...run(6 * DAY, "r1", [["Projects/cloudferry/notes.conflict1.txt", 4_200], ["Music/Albums/demo.mp3", 6.2 * MB], ["Documents/Budget-old.ods", 210_000]]),
  ];
}

function makeConflicts(n: number): Conflict[] {
  const all: Conflict[] = [
    { pair: "icloud", path: "Documents/notes.txt", copy: "Documents/notes.conflict1.txt", time: iso(30 * MIN), original_size: 2.1 * MB, original_mtime: iso(10 * MIN), copy_size: 2.0 * MB, copy_mtime: iso(5 * HOUR) },
    { pair: "icloud", path: "Projects/plan.md", copy: "Projects/plan.conflict1.md", time: iso(DAY), original_size: 9_800, original_mtime: iso(DAY + HOUR), copy_size: 12_400, copy_mtime: iso(DAY + 2 * HOUR) },
    { pair: "icloud", path: "Desktop/Budget.ods", copy: "Desktop/Budget.conflict2.ods", time: iso(2 * DAY), original_size: 88_000, original_mtime: iso(2 * DAY), copy_size: 88_500, copy_mtime: null },
  ] as Conflict[];
  return all.slice(0, n);
}

const config = (): Config => ({
  config_path: "/home/arkan/.config/cloudferry/config.toml",
  daemon: { notifications: true, rclone_mode: "own", rclone_config_encrypted: true },
  pairs: [{ name: "icloud", local: "/home/arkan", remote: "icloud:Fedora Link", provider: "icloud", debounce: 5, max_wait: 60, poll_interval: 300, max_delete_percent: 25, trash_retention: "30d", ignore: [] }],
} as Config);

function base(): World {
  return {
    up: true, pairs: [pair()], folders: folders(true), root: root(true), conflicts: [], history: makeHistory(), trash: makeTrash(),
    config: config(), frozen: false, sizeOnly: false, loading: false, start: {},
  };
}

interface StateDef { label: string; build: (w: World) => void }

export const STATES: Record<string, StateDef> = {
  welcome: { label: "Setup: welcome", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = []; w.start = { step: "welcome" }; } },
  cloud: { label: "Setup: cloud folder", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = []; w.start = { step: "cloud" }; } },
  signin: { label: "Setup: sign in", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [pair({ linked: false, state: "unlinked" })]; w.start = { step: "signin" }; } },
  "signin-error": { label: "Setup: wrong password", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [pair({ linked: false, state: "unlinked" })]; w.start = { step: "signin", signinError: "Apple did not accept this password." }; } },
  twofa: { label: "Setup: 2FA code", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [pair({ linked: false, state: "unlinked" })]; w.start = { step: "twofa" }; } },
  "twofa-error": { label: "Setup: wrong code", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [pair({ linked: false, state: "unlinked" })]; w.start = { step: "twofa", twofaError: "That code is not right. Check it and try again." }; } },
  choose: { label: "Setup: choose folders", build: (w) => { w.folders = folders(false); w.root = root(false); w.start = { step: "choose" }; } },
  preview: { label: "Setup: preview", build: (w) => { w.folders = folders(false); w.root = root(false); w.start = { step: "preview" }; } },
  "preview-warning": { label: "Setup: preview with warning", build: (w) => { w.folders = folders(false); w.root = root(false); w.sizeOnly = true; w.start = { step: "preview" }; } },
  start: { label: "Setup: start", build: (w) => { w.folders = folders(false); w.root = root(false); w.start = { step: "start" }; } },
  "start-progress": {
    label: "Setup: first sync running",
    build: (w) => {
      w.folders = folders(false); w.root = root(false);
      w.folders[0] = { ...w.folders[0], state: "on", outcome: "OK" };
      w.folders[1] = { ...w.folders[1], state: "linking", progress: { bytes: 1.7 * GB, total_bytes: 4.2 * GB, transfers: 4, file: "Documents/Taxes 2025/scan-0042.pdf" } } as HomeFolderInfo;
      w.folders[2] = { ...w.folders[2], state: "queued" };
      w.pairs = [pair({ state: "syncing", reason: "Setting up Documents (first sync); other changes wait until it is done" })];
      w.start = { step: "start", startRunning: true }; w.frozen = true;
    },
  },
  ok: { label: "Status: up to date", build: () => {} },
  syncing: {
    label: "Status: syncing + linking",
    build: (w) => {
      w.frozen = true;
      w.pairs = [pair({ state: "syncing", pending: 12 })];
      w.progress = { bytes: 380 * MB, total_bytes: 1.2 * GB, transfers: 12, file: "Pictures/Holiday/IMG_2041.jpg" };
      const i = w.folders.findIndex((f) => f.name === "Videos");
      w.folders[i] = { ...w.folders[i], state: "linking", progress: { bytes: 7.6 * GB, total_bytes: 41 * GB, transfers: 2, file: "Videos/birthday.mp4" } } as HomeFolderInfo;
      const j = w.folders.findIndex((f) => f.name === "Games");
      w.folders[j] = { ...w.folders[j], state: "queued" };
    },
  },
  pending: { label: "Status: changes waiting", build: (w) => { w.pairs = [pair({ state: "pending", pending: 3 })]; } },
  paused: { label: "Status: paused", build: (w) => { w.pairs = [pair({ state: "paused", paused: true, pending: 5 })]; } },
  offline: { label: "Status: offline", build: (w) => { w.pairs = [pair({ state: "offline", reason: "No network" })]; } },
  retrying: {
    label: "Status: retrying",
    build: (w) => { w.pairs = [pair({ state: "backoff", outcome: "Failed", reason: "iCloud did not answer (timeout). Your files are safe.", next_retry: iso(-2 * MIN) })]; },
  },
  keyring: {
    label: "Status: keyring locked",
    build: (w) => { w.pairs = [pair({ state: "backoff", outcome: "KeyUnavailable", reason: "Cannot reach the keyring: unlock your keyring.", next_retry: iso(-1 * MIN) })]; },
  },
  "auth-expired": {
    label: "Status: sign-in expired",
    build: (w) => { w.pairs = [pair({ state: "auth-required", reason: "iCloud asked for a new sign-in.", auth_age_days: 31 })]; },
  },
  "signin-dialog": {
    label: "Status: sign in again (dialog)",
    build: (w) => { w.pairs = [pair({ state: "auth-required", reason: "iCloud asked for a new sign-in.", auth_age_days: 31 })]; w.start = { signInDialog: true }; },
  },
  "needs-you": {
    label: "Status: needs you (delete guard)",
    build: (w) => {
      const names = Array.from({ length: 40 }, (_, i) => `Documents/Taxes 2025/scan-${String(i + 1).padStart(4, "0")}.pdf`);
      w.pairs = [pair({ state: "attention", outcome: "PartlyBlocked", reason: "Documents needs you: too many files would be deleted", would_delete: names })];
      w.folders = w.folders.map((f) => (f.name === "Documents" ? { ...f, outcome: "DeleteGuard" } : f));
    },
  },
  activity: { label: "Activity", build: (w) => { w.start = { tab: "activity" }; } },
  conflicts: { label: "Conflicts", build: (w) => { w.conflicts = makeConflicts(3); w.pairs = [pair({ conflicts: w.conflicts.map((c) => c.copy) })]; w.start = { tab: "conflicts" }; } },
  "conflicts-empty": { label: "Conflicts: none", build: (w) => { w.start = { tab: "conflicts" }; } },
  trash: { label: "Trash", build: (w) => { w.start = { tab: "trash" }; } },
  "trash-empty": { label: "Trash: empty", build: (w) => { w.trash = []; w.start = { tab: "trash" }; } },
  settings: { label: "Settings", build: (w) => { w.start = { tab: "settings" }; } },
  empty: { label: "Status: no folders yet", build: (w) => { w.folders = []; w.root = { ...root(false), count: 0, size_bytes: 0 }; w.history = []; } },
  "daemon-down": { label: "CloudFerry is not running", build: (w) => { w.up = false; w.pairs = []; } },
  loading: { label: "Loading skeletons", build: (w) => { w.loading = true; } },
};

export function mockApi(initial: string): Api {
  let current = initial in STATES ? initial : "ok";
  let w = base();
  const hs = new Set<Handlers>();
  let seq = 1000;
  const timers = new Set<number>();

  const load = (id: string) => {
    timers.forEach((t) => clearInterval(t));
    timers.clear();
    current = id;
    w = base();
    STATES[id].build(w);
  };
  load(current);

  const emit = (ev: Omit<DaemonEvent, "seq" | "time">) => hs.forEach((h) => h.onEvent({ ...ev, seq: ++seq, time: new Date().toISOString() }));
  const home = () => w.pairs[0];
  const pushState = () => { if (home()) emit({ pair: home().name, kind: "state", data: { ...home() } }); };
  const find = (k: string) => (k === ROOT_KEY ? w.root : w.folders.find((f) => f.name === k));
  const asList = (): HomeFolderList => ({ mode: "units", home_mode: true, folders: w.folders.map((f) => ({ ...f })), root_files: { ...w.root } });
  const settled = () => {
    const busy = [w.root, ...w.folders].some((f) => f.state === "queued" || f.state === "linking");
    if (!busy && home()?.state === "syncing") { home().state = "idle"; home().reason = ""; home().last_sync = iso(0); }
    pushState();
  };

  /** Runs the queue of first links: one at a time, progress every 400 ms. */
  const runQueue = () => {
    if (w.frozen) return;
    const all = [w.root, ...w.folders] as (HomeFolderInfo | HomeRootFiles)[];
    if (all.some((f) => f.state === "linking")) return;
    const next = all.find((f) => f.state === "queued");
    if (!next) return settled();
    next.state = "linking";
    const total = Math.max(20 * MB, ("size_bytes" in next ? next.size_bytes : 0) || 50 * MB);
    next.progress = { bytes: 0, total_bytes: total, transfers: 2, file: "" } as any;
    home().state = "syncing";
    home().reason = "Setting up a folder (first sync); other changes wait until it is done";
    pushState();
    const t = window.setInterval(() => {
      if (next.state !== "linking") { clearInterval(t); timers.delete(t); runQueue(); return; }
      next.progress!.bytes += total / 8;
      if (next.progress!.bytes >= total) {
        next.state = "on"; next.outcome = "OK"; delete next.progress;
        clearInterval(t); timers.delete(t);
        runQueue();
      }
    }, 400);
    timers.add(t);
  };

  const preview = (key: string): LinkPreview => {
    const f = find(key);
    const heavy = key === "Documents";
    const ups = Array.from({ length: heavy ? 200 : 12 }, (_, i) => `${key === ROOT_KEY ? "" : key + "/"}file-${i + 1}.txt`);
    const downs = key === "Shared with family" ? Array.from({ length: 30 }, (_, i) => `Shared with family/photo-${i + 1}.jpg`) : [`${key}/from-iphone.pdf`, `${key}/scan.jpg`];
    const renames = key === "Documents" || key === "Work notes" ? [{ path: `${key}/notes.txt`, local_becomes: `${key}/notes.conflict1.txt` }, { path: `${key}/plan.md`, local_becomes: `${key}/plan.conflict1.md` }] : [];
    return {
      local: `/home/arkan/${key}`, remote: `icloud:Fedora Link/${key}`,
      uploads: ups, upload_count: heavy ? 312 : ups.length, downloads: downs, download_count: downs.length,
      renames, rename_count: renames.length, identical: f && "size_bytes" in f ? 40 : 0,
      created_remote: false, size_only: w.sizeOnly && (key === "Documents" || key === "Pictures"), token: `tok-${key}`,
    };
  };

  const reset = () => hs.forEach((h) => h.onReset());
  const afterLogin = async (): Promise<LoginStep> => { await sleep(500); return { done: true }; };

  return {
    mode: "mock",
    async getStatus() {
      if (w.loading) await new Promise(() => {});
      await sleep(120);
      if (!w.up) throw new Error("CloudFerry is not running");
      return { daemon: { version: "1.0.0-mock", pid: 4242, started: iso(3 * HOUR) }, pairs: w.pairs.map((p) => ({ ...p })), setup_needed: w.pairs.length === 0 } as any;
    },
    async syncNow() {
      if (!home() || home().state === "syncing") return;
      home().state = "syncing"; home().pending = 4;
      w.progress = { bytes: 0, total_bytes: 40 * MB, transfers: 4, file: "Documents/notes.txt" };
      pushState();
      let n = 0;
      const t = window.setInterval(() => {
        n++;
        emit({ pair: home().name, kind: "progress", data: { ...w.progress!, bytes: n * 10 * MB } });
        if (n >= 4) {
          clearInterval(t); timers.delete(t);
          home().state = "idle"; home().pending = 0; home().last_sync = iso(0); w.progress = undefined;
          emit({ pair: home().name, kind: "transfer", data: { op: "upload", path: "Documents/notes.txt" } });
          pushState();
        }
      }, 600);
      timers.add(t);
    },
    async syncAll() { await this.syncNow(""); },
    async pause() { if (home()) { home().paused = true; home().state = "paused"; pushState(); } },
    async resume() { if (home()) { home().paused = false; home().state = "idle"; pushState(); } },
    async pauseAll() { await this.pause(""); },
    async resumeAll() { await this.resume(""); },
    async confirmDeletes() {
      await sleep(300);
      home().would_delete = []; home().state = "syncing"; home().reason = ""; home().outcome = "OK";
      w.folders = w.folders.map((f) => ({ ...f, outcome: f.state === "on" ? "OK" : f.outcome }));
      pushState();
      const t = window.setTimeout(() => { home().state = "idle"; home().last_sync = iso(0); pushState(); }, 1500);
      timers.add(t);
    },
    async listFolders() { await sleep(250); return asList(); },
    async previewFolder(_p, key) { await sleep(350); return preview(key); },
    async applyFolder(_p, key) {
      await sleep(300);
      const f = find(key)!;
      f.state = "queued"; f.note = undefined as any;
      home().state = home().state === "idle" ? "syncing" : home().state;
      pushState();
      runQueue();
    },
    async cancelFolder(_p, key) {
      await sleep(200);
      const f = find(key)!;
      f.state = "off"; delete f.progress;
      f.note = "Stopped by you. Nothing was deleted; switching it on again continues safely.";
      settled();
      runQueue();
    },
    async folderOff(_p, key) { await sleep(300); const f = find(key)!; f.state = "off"; f.outcome = ""; },
    async listConflicts() { await sleep(200); return w.conflicts.map((c) => ({ ...c })); },
    async resolveConflict(r) {
      await sleep(400);
      w.conflicts = w.conflicts.filter((c) => c.copy !== r.copy);
      if (home()) home().conflicts = w.conflicts.map((c) => c.copy);
      w.history.unshift({ id: w.history.length + 1, time: iso(0), pair: r.pair, kind: "conflict", op: "resolved", path: r.copy, message: `kept ${r.keep}` } as HistoryEntry);
      pushState();
    },
    async listHistory(f) {
      await sleep(350);
      const q = f.q.toLowerCase();
      const all = w.history.filter((e) => (!f.kind || e.kind === f.kind) && (!f.before || e.id < f.before)
        && (!q || e.path.toLowerCase().includes(q) || e.message.toLowerCase().includes(q)));
      const limit = f.limit || 50;
      const page = all.slice(0, limit);
      return { entries: page, next_before: all.length > limit ? page[page.length - 1].id : 0 };
    },
    async listTrash() { await sleep(250); return w.trash.map((t) => ({ ...t })); },
    async restoreTrash(_p, runId, path) {
      await sleep(400);
      w.trash = w.trash.filter((t) => !(t.run_id === runId && t.path === path));
      return path;
    },
    async getConfig() { await sleep(100); return JSON.parse(JSON.stringify(w.config)); },
    async addPair(r) {
      await sleep(300);
      w.pairs = [pair({ name: r.name, remote: `icloud:${r.remote_path}`, state: "idle" })];
      w.config.pairs![0].remote = `icloud:${r.remote_path}`;
      return { ...w.pairs[0] };
    },
    async loginStart(_p, r) {
      await sleep(700);
      if (r.password === "wrong") throw new Error("Apple did not accept this password.");
      return { done: false, state: "s1", question: { name: "config_2fa", help: "Check your iPhone or other Apple device for the code.", secret: false, default: "" } };
    },
    async loginContinue(_p, r) {
      await sleep(600);
      if (r.answer.trim() === "000000") {
        return { done: false, state: "s1", error: "That code is not right. Check it and try again.", question: { name: "config_2fa", help: "Check your iPhone or other Apple device for the code.", secret: false, default: "" } };
      }
      if (home()) { home().state = "idle"; home().auth_age_days = 0; home().reason = ""; pushState(); }
      return afterLogin();
    },
    async openFolder() {},
    async openInCloud() {},
    async openConfigFile() {},
    async openProjectPage() {},
    subscribe(h) {
      hs.add(h);
      const t = window.setTimeout(() => {
        if (w.progress && home()) h.onEvent({ seq: ++seq, time: new Date().toISOString(), pair: home().name, kind: "progress", data: { ...w.progress } });
        h.onDaemon(w.up);
      }, 0);
      return () => { clearTimeout(t); hs.delete(h); };
    },
    dev: {
      states: Object.entries(STATES).map(([id, s]) => ({ id, label: s.label })),
      current: () => current,
      set(id) {
        if (!(id in STATES)) return;
        load(id);
        const u = new URL(window.location.href);
        u.searchParams.set("mock", id);
        window.history.replaceState(null, "", u);
        reset();
      },
      start: () => w.start,
    },
  };
}
