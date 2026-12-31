// Mock data layer: every screen and state of docs/UI-PROMPT.md in a plain browser.
// Open the app with ?mock=<state> (see STATES). Actions work on a small in-memory world,
// so toggles, Sync now, Pause, Cancel, conflicts and Restore behave like the real thing.
// No network, no files.
import type {
  Api, Handlers, MockStart, UpdateState,
} from "./api";
import type {
  CheckInfo, Config, Conflict, HistoryEntry, HomeFolderInfo, HomeFolderList, HomeRootFiles, LinkPreview, TrashItem,
} from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import { ROOT_KEY } from "./model";
import { mockCloud } from "./mockCloud";
import { setOS, type System } from "./platform";
import type { DaemonEvent, LoginStep, Pair, Startup } from "./model";

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const iso = (ago: number) => new Date(Date.now() - ago).toISOString();
const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));
const GB = 1024 ** 3;
const MB = 1024 ** 2;

interface World {
  /** The system the scene shows (default Linux). */
  os?: System;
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
  loading: boolean;
  start: MockStart;
  /** Listing the iCloud Drive fails (error state). */
  cloudFail?: string;
  startup: Startup;
  /** Startup card states: GET never answers, GET fails, PUT fails. */
  startupMode?: "loading" | "error" | "fail-save";
  /** Switching cloud is refused with this message. */
  switchFail?: string;
  /** The browser sign-in never finishes (waiting screen). */
  browserHangs?: boolean;
  /** The browser sign-in ends with this error. */
  browserFail?: string;
  /** The keyring is locked: sign-in, sign-out and saving a Google key fail. */
  keyringLocked?: boolean;
  /** Saving a Google key fails with this message of the daemon. */
  keyFail?: string;
  /** Google does not accept the saved key, until another one is saved. */
  keyRefused?: boolean;
  /** The saved config cannot be opened any more, so the key is gone too (the pair still says `own_key`). */
  keyLost?: boolean;
  /** The guide cannot be opened in a browser. */
  guideFail?: boolean;
  /** The app's own update (FR-48); `current` is also the version of the daemon. */
  update: UpdateState;
  /** States sent right after the app subscribed (a frozen step of an update). */
  updateThen?: Partial<UpdateState>[];
  /** A running update has to wait for a sync. */
  updateBusy?: boolean;
  /** A running update fails at the install with this message. */
  updateFail?: string;
  /** "Check for updates" finds a release, `checkManual`: one that only the download page can install. */
  checkFinds?: boolean;
  checkManual?: boolean;
  /** "Check for updates" fails with this message. */
  checkFail?: string;
  /** StartUpdate is refused with this message. */
  startFail?: string;
}

function pair(over: Partial<Pair> = {}): Pair {
  return {
    name: "icloud", local: "/home/arkan", remote: "icloud:Fedora Link", provider: "icloud", linked: true, home_mode: true,
    paused: false, state: "idle", reason: "", outcome: "OK", last_sync: iso(2 * MIN), last_attempt: iso(2 * MIN), next_retry: null,
    pending: 0, conflicts: [], would_delete: [], skipped: [], unreadable: [], web_url: "https://www.icloud.com/iclouddrive/",
    auth_help: "", auth_age_days: 3, provider_label: "iCloud Drive", auth_flow: "apple_id", can_sign_in: true, ...over,
  } as Pair;
}

const ONEDRIVE: Partial<Pair> = {
  name: "onedrive", provider: "onedrive", provider_label: "OneDrive", auth_flow: "browser", remote: "cf-onedrive.onedrive:Fedora Link",
  web_url: "https://onedrive.live.com/", auth_age_days: null,
};
const onedrive = (over: Partial<Pair> = {}) => pair({ ...ONEDRIVE, ...over });
const GDRIVE: Partial<Pair> = {
  name: "gdrive", provider: "gdrive", provider_label: "Google Drive", auth_flow: "browser", remote: "cf-gdrive.drive:Fedora Link",
  web_url: "https://drive.google.com/", auth_age_days: null, own_key: true,
};
const gdrive = (over: Partial<Pair> = {}) => pair({ ...GDRIVE, ...over });
const byProvider = (id?: string) => (id === "gdrive" ? gdrive : id === "onedrive" ? onedrive : pair);
/** The same world on Windows: its home folder and its settings file. */
function onWindows(w: World) {
  const local = "C:\\Users\\Name";
  w.os = "windows";
  w.pairs = w.pairs.map((p) => ({ ...p, local }));
  w.config = { ...w.config, config_path: `${local}\\AppData\\Roaming\\cloudferry\\config.toml`, pairs: w.config.pairs!.map((p) => ({ ...p, local })) };
}
/** Home folders that Windows lets CloudFerry sync, and two that it refuses (the daemon's reasons). */
function windowsFolders(): HomeFolderInfo[] {
  const refused = (name: string, size: number, reason: string) => folder(name, size, false, { reason });
  return [
    folder("Desktop", 120 * MB, true),
    refused("Contoso", 860 * MB, "C:\\Users\\Name\\Contoso\\Team is in a folder that OneDrive manages (C:\\Users\\Name\\Contoso), so CloudFerry does not sync it"),
    refused("Documents", 4.2 * GB, "Windows keeps your Documents folder in another place (C:\\Users\\Name\\OneDrive\\Documents), so CloudFerry does not sync this one"),
    folder("Downloads", 1.8 * GB, true),
    folder("Music", 12.4 * GB, true, { ...both, note: "Windows marks this folder as hidden or as part of the system, so CloudFerry does not sync it" }),
    folder("Pictures", 23.5 * GB, true, both),
    folder("Videos", 41 * GB, false, { where: "cloud", note: "Made on another device. It will be downloaded to your home folder." }),
  ];
}
/** Setup at the sign-in of a new Google Drive pair, which has no key yet. */
function keyStep(w: World) {
  w.folders = folders(false);
  w.root = root(false);
  w.pairs = [gdrive({ ...unlinked, own_key: false })];
  w.start = { step: "signin", provider: "gdrive" };
}
/** Documents holds two items of one name: the daemon stops that folder only (spec #10). */
function sameName(w: World, message: string) {
  w.pairs = [gdrive({ state: "attention", outcome: "PartlyBlocked", reason: `folder Documents needs you: ${message}` })];
  w.folders = w.folders.map((f) => (f.name === "Documents" ? { ...f, outcome: "DuplicateNames" } : f));
}
const THEN = "then sync or check this folder again. Until then it stays stopped.";
const unlinked = { linked: false, state: "unlinked" } as const;
const expired = { state: "auth-required", outcome: "AuthRequired", reason: "The cloud asked for a new sign-in.", auth_age_days: 31 } as const;
const signedOut = { state: "auth-required", outcome: "", paused: true, signed_out: true, reason: "Signed out. Your files are still here." } as const;
const AUTH_URL = "http://127.0.0.1:53682/auth?state=mock-state";
const KEYRING_LOCKED = "Your keyring is locked. Unlock it, then try again. Nothing was changed.";
// The daemon's texts (cmd/cloudferry/loginerr.go, unreadable.go).
const KEY_REQUIRED = "Google Drive needs your own Google key. Add it first, then sign in.";
const KEY_REFUSED = "Google did not accept your Google key. Check the client ID and secret, then try again. Nothing was changed.";
const SET_ASIDE = "Your saved sign-in could not be opened, so it was put aside. You are signed out.";

const folder = (name: string, size: number, on: boolean, over: Partial<HomeFolderInfo> = {}): HomeFolderInfo => ({
  name, state: on ? "on" : "off", reason: "", outcome: on ? "OK" : "", where: "local", size_bytes: size,
  suggested: ["Desktop", "Documents", "Pictures", "Music", "Videos", "Downloads", "Projects"].includes(name), ...over,
} as HomeFolderInfo);

const both = { where: "both", quick_offered: true } as Partial<HomeFolderInfo>;

function folders(on: boolean): HomeFolderInfo[] {
  return [
    folder("Desktop", 120 * MB, on), folder("Documents", 4.2 * GB, on), folder("Downloads", 1.8 * GB, on),
    folder("Games", 38 * GB, false), folder("Music", 12.4 * GB, on, both), folder("Pictures", 23.5 * GB, on, both),
    folder("Projects", 2.1 * GB, on), folder("Videos", 41 * GB, on, both),
    folder("Work notes", 18 * MB, false, { where: "both", note: "A folder with this name already exists in iCloud. It is compared with the iCloud folder first." }),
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
  const ops = ["upload", "download", "upload", "delete-local", "download", "upload", "conflict", "error", "upload", "replaced"];
  for (let i = 0; i < 130; i++) {
    const op = ops[i % ops.length];
    const path = PATHS[i % PATHS.length].replace(".", i > 9 ? `-${i}.` : ".");
    const time = iso(i * 17 * MIN + 40_000);
    const id = 130 - i;
    if (op === "conflict") out.push({ id, time, pair: "icloud", kind: "conflict", op: i % 16 === 6 ? "resolved" : "detected", path, message: i % 16 === 6 ? "kept both" : path.replace(".", ".conflict1.") } as HistoryEntry);
    else if (op === "replaced") out.push({ id, time, pair: "icloud", kind: "conflict", op: i % 20 === 9 ? "replaced-local" : "replaced-cloud", path, message: "the newer version was kept; the older one is in the trash" } as HistoryEntry);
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
  daemon: { notifications: true, auto_start: true, rclone_mode: "own", rclone_config_encrypted: true },
  pairs: [{ name: "icloud", local: "/home/arkan", remote: "icloud:Fedora Link", provider: "icloud", debounce: 5, max_wait: 60, poll_interval: 300, max_delete_percent: 25, trash_retention: "30d", ignore: [], conflicts: "newest" }],
} as Config);

const RELEASE = "https://github.com/ArkanArsalan/CloudFerry/releases/tag/v1.2.0";
const SOURCE_BUILD = "This copy was built from source and does not update itself.";
const noUpdate: UpdateState = {
  phase: "idle", current: "1.0.0-mock", version: "", page_url: "", manual: false, done: 0, total: 0, error: "", partial: false, checked_at: null,
};
const found: Partial<UpdateState> = { phase: "available", current: "v1.1.0", version: "1.2.0", page_url: RELEASE };
const update = (w: World, over: Partial<UpdateState> = {}) => { w.update = { ...noUpdate, ...found, ...over } as UpdateState; };
const downloading: Partial<UpdateState> = { phase: "downloading", done: 19 * MB, total: 42 * MB };
/** An update that already runs: its window opens at the start. */
function updating(w: World, ...then: Partial<UpdateState>[]) {
  update(w, downloading);
  w.updateThen = then;
}

function base(): World {
  return {
    up: true, pairs: [pair()], folders: folders(true), root: root(true), conflicts: [], history: makeHistory(), trash: makeTrash(),
    config: config(), frozen: false, loading: false, start: {}, update: { ...noUpdate },
    startup: { start_at_login: true, enabled: true, managed: true, note: "" },
  };
}

/** Puts a folder (or the home files) into a stage of D-049, with a finished result when it is "checked". */
function setStage(w: World, name: string, state: string, check?: Partial<CheckInfo>, counts?: { up: number; down: number; ren: number; rep?: number }) {
  const i = w.folders.findIndex((f) => f.name === name);
  const c = check ? ({ mode: "full", checked: 0, total: -1, file: "", ...check } as CheckInfo) : undefined;
  if (c && state === "checked") c.result = makePreview(name, counts, c.mode === "quick");
  w.folders[i] = { ...w.folders[i], state, check: c, outcome: "" } as HomeFolderInfo;
}

/** What Start would do for a folder; `counts` overrides the default numbers. */
function makePreview(key: string, counts?: { up: number; down: number; ren: number; rep?: number }, quick = false): LinkPreview {
  const heavy = key === "Documents";
  const nUp = counts ? counts.up : heavy ? 312 : 12;
  const nDown = counts ? counts.down : key === "Shared with family" ? 30 : heavy ? 12 : 2;
  const nRen = counts ? counts.ren : heavy ? 2 : 0;
  const nRep = counts ? (counts.rep ?? 0) : heavy ? 3 : 0;
  const prefix = key === ROOT_KEY ? "" : key + "/";
  const ups = Array.from({ length: Math.min(nUp, 200) }, (_, i) => `${prefix}file-${i + 1}.txt`);
  const downs = Array.from({ length: Math.min(nDown, 30) }, (_, i) => `${prefix}from-iphone-${i + 1}.pdf`);
  const renames = Array.from({ length: nRen }, (_, i) => ({ path: `${prefix}notes-${i + 1}.txt`, local_becomes: `${prefix}notes-${i + 1}.conflict1.txt` }));
  const replaced = Array.from({ length: nRep }, (_, i) => ({ path: `${prefix}report-${i + 1}.docx`, newer: i % 2 === 0 ? "cloud" : "local" }));
  return {
    local: `/home/arkan/${key}`, remote: `icloud:Fedora Link/${key}`,
    uploads: ups, upload_count: nUp, downloads: downs, download_count: nDown,
    renames, rename_count: nRen, replaced, replaced_count: nRep, identical: quick ? 0 : 40,
    created_remote: false, size_only: false, token: `tok-${key}`,
  } as LinkPreview;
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
  ok: { label: "Status: up to date", build: () => {} },
  checking: {
    label: "Status: checking (counts)",
    build: (w) => {
      w.frozen = true;
      setStage(w, "Documents", "checking", { mode: "full", checked: 1240, total: 3500, file: "Documents/Taxes 2025/scan-0042.pdf" });
      setStage(w, "Pictures", "check_queued");
      setStage(w, "Music", "check_queued");
    },
  },
  listing: {
    label: "Status: checking (listing files)",
    build: (w) => {
      w.frozen = true;
      setStage(w, "Documents", "checking", { mode: "full", checked: 0, total: -1, file: "" });
    },
  },
  checked: {
    label: "Status: checked (waits for Start)",
    build: (w) => {
      w.frozen = true;
      setStage(w, "Documents", "checked", { mode: "full", checked: 3500, total: 3500, file: "" });
      setStage(w, "Pictures", "checked", { mode: "full", checked: 900, total: 900, file: "" }, { up: 0, down: 0, ren: 0 });
      setStage(w, "Desktop", "checked", { mode: "full", checked: 40, total: 40, file: "" }, { up: 12, down: 0, ren: 0 });
    },
  },
  review: {
    label: "Status: Review dialog of a checked folder",
    build: (w) => {
      w.frozen = true;
      setStage(w, "Documents", "checked", { mode: "full", checked: 3500, total: 3500, file: "" });
      w.start = { dialog: { kind: "review", key: "Documents" } };
    },
  },
  quick: {
    label: "Status: quick check offered (dialog)",
    build: (w) => {
      w.frozen = true;
      w.start = { dialog: { kind: "quick", key: "Pictures" } };
      const i = w.folders.findIndex((f) => f.name === "Pictures");
      w.folders[i] = { ...w.folders[i], state: "off", outcome: "" };
    },
  },
  "quick-result": {
    label: "Status: quick check result",
    build: (w) => {
      w.frozen = true;
      setStage(w, "Pictures", "checked", { mode: "quick", checked: 8120, total: 8120, file: "" }, { up: 36, down: 4, ren: 1 });
    },
  },
  mixed: {
    label: "Status: mixed stages (banner)",
    build: (w) => {
      w.frozen = true;
      w.pairs = [pair({ state: "syncing", reason: "Setting up Pictures (first sync); other changes wait until it is done" })];
      setStage(w, "Documents", "checking", { mode: "full", checked: 1240, total: 3500, file: "Documents/notes.txt" });
      setStage(w, "Music", "queued");
      setStage(w, "Desktop", "checked", { mode: "full", checked: 40, total: 40, file: "" });
      setStage(w, "Downloads", "checked", { mode: "quick", checked: 200, total: 200, file: "" });
      const i = w.folders.findIndex((f) => f.name === "Pictures");
      w.folders[i] = { ...w.folders[i], state: "linking", progress: { bytes: 7.6 * GB, total_bytes: 23.5 * GB, transfers: 2, file: "Pictures/Holiday/IMG_2041.jpg" } } as HomeFolderInfo;
    },
  },
  "check-failed": {
    label: "Status: a check failed",
    build: (w) => {
      const i = w.folders.findIndex((f) => f.name === "Games");
      w.folders[i] = { ...w.folders[i], state: "off", note: "The check stopped: iCloud did not answer. Nothing was changed. Switch it on to check again." } as HomeFolderInfo;
    },
  },
  toast: {
    label: "Status: a check finishes (toast)",
    build: (w) => {
      setStage(w, "Documents", "check_queued", { mode: "full" });
    },
  },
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
    build: (w) => { w.pairs = [pair(expired)]; },
  },
  "key-missing": { label: "Status: saved sign-in cannot be opened", build: (w) => { w.pairs = [pair({ ...expired, outcome: "KeyMissing" })]; } },
  "auth-help": {
    label: "Status: sign-in outside the app",
    build: (w) => { w.pairs = [pair({ ...expired, can_sign_in: false, auth_flow: "", auth_help: "Run: rclone config reconnect icloud:" })]; },
  },
  "signed-out": {
    label: "Status: signed out",
    build: (w) => { w.pairs = [pair(signedOut)]; },
  },
  "signin-dialog": {
    label: "Status: sign in again (dialog)",
    build: (w) => { w.pairs = [pair(expired)]; w.start = { signInDialog: true }; },
  },
  "signin-keyring": {
    label: "Sign-in dialog: keyring locked",
    build: (w) => { w.keyringLocked = true; w.pairs = [pair(expired)]; w.start = { signInDialog: true }; },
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
  explorer: { label: "Cloud: iCloud Drive", build: (w) => { w.start = { tab: "cloud" }; } },
  "cloud-error": { label: "Cloud: listing fails", build: (w) => { w.cloudFail = "Could not reach iCloud Drive. Check your connection and try again."; w.start = { tab: "cloud" }; } },
  "cloud-signed-out": { label: "Cloud: signed out", build: (w) => { w.pairs = [pair(signedOut)]; w.start = { tab: "cloud" }; } },
  "cloud-auth-expired": { label: "Cloud: sign-in expired", build: (w) => { w.pairs = [pair(expired)]; w.start = { tab: "cloud" }; } },
  trash: { label: "Trash", build: (w) => { w.start = { tab: "trash" }; } },
  "trash-empty": { label: "Trash: empty", build: (w) => { w.trash = []; w.start = { tab: "trash" }; } },
  settings: { label: "Settings", build: (w) => { w.start = { tab: "settings" }; } },
  "settings-onedrive": { label: "Settings: OneDrive", build: (w) => { w.pairs = [onedrive()]; w.start = { tab: "settings" }; } },
  "settings-expired": { label: "Settings: sign-in expired", build: (w) => { w.pairs = [onedrive(expired)]; w.start = { tab: "settings" }; } },
  "switch-confirm": { label: "Settings: switch cloud (confirm)", build: (w) => { w.start = { tab: "settings", switchDialog: "onedrive" }; } },
  "switch-busy": {
    label: "Settings: switch refused",
    build: (w) => { w.switchFail = "A folder check is running. Switch the cloud when it is done."; w.start = { tab: "settings", switchDialog: "onedrive" }; },
  },
  "startup-unmanaged": {
    label: "Settings: startup, not the service",
    build: (w) => { w.startup = { start_at_login: true, enabled: false, managed: false, note: "Applies when CloudFerry runs as the background service" }; w.start = { tab: "settings" }; },
  },
  "startup-note": {
    label: "Settings: startup, systemd note",
    build: (w) => { w.startup = { start_at_login: false, enabled: true, managed: true, note: "Saved, but systemctl could not disable the service: permission denied" }; w.start = { tab: "settings" }; },
  },
  "startup-loading": { label: "Settings: startup loading", build: (w) => { w.startupMode = "loading"; w.start = { tab: "settings" }; } },
  "startup-error": { label: "Settings: startup unreadable", build: (w) => { w.startupMode = "error"; w.start = { tab: "settings" }; } },
  "startup-fail": { label: "Settings: startup save fails", build: (w) => { w.startupMode = "fail-save"; w.start = { tab: "settings" }; } },
  provider: { label: "Setup: choose your cloud", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = []; w.start = { step: "provider" }; } },
  "onedrive-folder": { label: "Setup: OneDrive folder", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = []; w.start = { step: "cloud", provider: "onedrive" }; } },
  "onedrive-signin": { label: "Setup: OneDrive sign in", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [onedrive(unlinked)]; w.start = { step: "signin", provider: "onedrive" }; } },
  "onedrive-waiting": {
    label: "Setup: waiting for the browser",
    build: (w) => { w.browserHangs = true; w.folders = folders(false); w.root = root(false); w.pairs = [onedrive(unlinked)]; w.start = { step: "signin", provider: "onedrive", browser: { waiting: true } }; },
  },
  "onedrive-denied": {
    label: "Setup: OneDrive refused",
    build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [onedrive(unlinked)]; w.start = { step: "signin", provider: "onedrive", browser: { error: "The sign-in was refused in the browser. Nothing was changed." } }; },
  },
  "onedrive-timeout": {
    label: "Setup: OneDrive sign-in timed out",
    build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [onedrive(unlinked)]; w.start = { step: "signin", provider: "onedrive", browser: { error: "The sign-in took longer than 10 minutes. Nothing was changed." } }; },
  },
  "onedrive-port-busy": {
    label: "Setup: OneDrive port busy",
    build: (w) => { w.browserFail = "Another program is using the sign-in port (53682). Close it and try again."; w.folders = folders(false); w.root = root(false); w.pairs = [onedrive(unlinked)]; w.start = { step: "signin", provider: "onedrive" }; },
  },
  "onedrive-ok": { label: "Status: OneDrive up to date", build: (w) => { w.pairs = [onedrive()]; } },
  "onedrive-expired": { label: "Status: OneDrive sign-in expired", build: (w) => { w.pairs = [onedrive(expired)]; } },
  "onedrive-dialog": {
    label: "Status: OneDrive sign in again (dialog)",
    build: (w) => { w.pairs = [onedrive(expired)]; w.start = { signInDialog: true }; },
  },
  "gdrive-folder": { label: "Setup: Google Drive folder", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = []; w.start = { step: "cloud", provider: "gdrive" }; } },
  "gdrive-signin": { label: "Setup: Google Drive sign in", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [gdrive(unlinked)]; w.start = { step: "signin", provider: "gdrive" }; } },
  "gdrive-waiting": {
    label: "Setup: Google, waiting for the browser",
    build: (w) => { w.browserHangs = true; w.folders = folders(false); w.root = root(false); w.pairs = [gdrive(unlinked)]; w.start = { step: "signin", provider: "gdrive", browser: { waiting: true } }; },
  },
  "gdrive-denied": {
    label: "Setup: Google Drive refused",
    build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [gdrive(unlinked)]; w.start = { step: "signin", provider: "gdrive", browser: { error: "The sign-in was refused in the browser. Nothing was changed." } }; },
  },
  "gdrive-key": { label: "Setup: Google key", build: (w) => { keyStep(w); } },
  "gdrive-key-error": {
    label: "Setup: Google key, saving fails",
    build: (w) => { keyStep(w); w.keyFail = "the client ID and the client secret must not start with a quote mark"; },
  },
  "gdrive-key-refused": {
    label: "Setup: Google refuses the key",
    build: (w) => { w.keyRefused = true; w.folders = folders(false); w.root = root(false); w.pairs = [gdrive(unlinked)]; w.start = { step: "signin", provider: "gdrive", browser: { waiting: true } }; },
  },
  "gdrive-key-keyring": { label: "Setup: Google key, keyring locked", build: (w) => { keyStep(w); w.keyringLocked = true; } },
  "gdrive-key-noguide": { label: "Setup: Google key, guide does not open", build: (w) => { keyStep(w); w.guideFail = true; } },
  "gdrive-key-dialog": {
    label: "Sign-in dialog: no Google key",
    build: (w) => { w.pairs = [gdrive({ ...expired, own_key: false })]; w.start = { signInDialog: true }; },
  },
  "gdrive-key-lost": {
    label: "Sign-in dialog: Google key lost, config put aside",
    build: (w) => { w.keyLost = true; w.pairs = [gdrive(expired)]; w.start = { signInDialog: true }; },
  },
  "gdrive-choose": { label: "Setup: Google Drive folders", build: (w) => { w.folders = folders(false); w.root = root(false); w.pairs = [gdrive()]; w.start = { step: "choose", provider: "gdrive" }; } },
  "gdrive-ok": { label: "Status: Google Drive up to date", build: (w) => { w.pairs = [gdrive()]; } },
  "gdrive-expired": { label: "Status: Google Drive sign-in expired", build: (w) => { w.pairs = [gdrive(expired)]; } },
  "gdrive-duplicate": {
    label: "Status: two items with one name (Drive)",
    build: (w) => { sameName(w, `two items named "Report.pdf" are in the same Google Drive folder. Rename one there, ${THEN}`); },
  },
  "gdrive-duplicate-computer": {
    label: "Status: two items with one name (computer)",
    build: (w) => { sameName(w, `two items with the same name, "Résumé.odt", are in the same folder on this computer (the names may differ only in how accents are stored). Rename one, ${THEN}`); },
  },
  "gdrive-cloud": { label: "Cloud: Google Drive with Google files", build: (w) => { w.pairs = [gdrive()]; w.start = { tab: "cloud" }; } },
  "settings-gdrive": { label: "Settings: Google Drive", build: (w) => { w.pairs = [gdrive()]; w.start = { tab: "settings" }; } },
  "settings-gdrive-key": { label: "Settings: no Google key", build: (w) => { w.pairs = [gdrive({ ...signedOut, own_key: false })]; w.start = { tab: "settings", keyForm: true }; } },
  "settings-gdrive-own-key": { label: "Settings: Google key in use", build: (w) => { w.pairs = [gdrive()]; w.start = { tab: "settings", keyForm: true }; } },
  "settings-gdrive-keyring": {
    label: "Settings: Google key, keyring locked",
    build: (w) => { w.keyringLocked = true; w.pairs = [gdrive({ own_key: false })]; w.start = { tab: "settings", keyForm: true }; },
  },
  "switch-gdrive": { label: "Settings: switch to Google Drive", build: (w) => { w.start = { tab: "settings", switchDialog: "gdrive" }; } },
  "switch-from-gdrive": { label: "Settings: switch from Google Drive", build: (w) => { w.pairs = [gdrive()]; w.start = { tab: "settings", switchDialog: "onedrive" }; } },
  empty: { label: "Status: no folders yet", build: (w) => { w.folders = []; w.root = { ...root(false), count: 0, size_bytes: 0 }; w.history = []; } },
  "update-available": { label: "Update: banner", build: (w) => { update(w); } },
  "update-manual": { label: "Update: banner, download page only", build: (w) => { update(w, { manual: true }); } },
  "update-ask": { label: "Update: window from the tray", build: (w) => { update(w); w.start = { view: "update" }; } },
  "update-ask-manual": { label: "Update: window, download page only", build: (w) => { update(w, { manual: true }); w.start = { view: "update" }; } },
  "update-run": { label: "Update: try it (waits, then restarts)", build: (w) => { update(w); w.updateBusy = true; } },
  "update-run-fail": { label: "Update: try it (password cancelled)", build: (w) => { update(w); w.updateFail = "You cancelled the password."; } },
  "update-start-error": { label: "Update: start refused", build: (w) => { update(w); w.startFail = "An update is already running."; w.start = { view: "update" }; } },
  "update-downloading": { label: "Update: downloading", build: (w) => { updating(w); } },
  "update-downloading-unknown": { label: "Update: downloading, size unknown", build: (w) => { updating(w, { done: 0, total: 0 }); } },
  "update-hidden": { label: "Update: runs with the window closed", build: (w) => { update(w); w.updateThen = [downloading]; } },
  "update-waiting": { label: "Update: waiting for a sync", build: (w) => { updating(w, { phase: "waiting" }); w.pairs = [pair({ state: "syncing", pending: 4 })]; } },
  "update-installing": { label: "Update: installing", build: (w) => { updating(w, { phase: "waiting" }, { phase: "installing" }); } },
  "update-restarting": { label: "Update: restarting", build: (w) => { updating(w, { phase: "restarting" }); w.up = false; w.pairs = []; } },
  "update-failed": { label: "Update: password cancelled", build: (w) => { updating(w, { phase: "failed", error: "You cancelled the password." }); } },
  "update-failed-long": {
    label: "Update: a long error of the installer",
    build: (w) => { updating(w, { phase: "failed", error: `E:/var/cache/apt/archives/${"cloudferry_1.2.0_amd64.deb:trying-to-overwrite;".repeat(6)}`.slice(0, 300) }); },
  },
  "update-partial": { label: "Update: partly installed", build: (w) => { updating(w, { phase: "failed", partial: true, error: "The update was only partly installed. Try again." }); } },
  "update-installed": { label: "Update: installed, no restart", build: (w) => { update(w, { phase: "installed" }); } },
  "update-updated": { label: "Update: after the restart (toast)", build: (w) => { update(w, { phase: "idle", current: "v1.2.0", version: "" }); w.start = { view: "updated" }; } },
  // Right after its start the app does not know its own version yet; the event brings it.
  "update-updated-late": { label: "Update: after the restart, version known late", build: (w) => { update(w, { phase: "idle", current: "", version: "" }); w.updateThen = [{ current: "v1.2.0" }]; w.start = { view: "updated" }; } },
  "update-ask-late": { label: "Update: window from the tray, state known late", build: (w) => { update(w, { phase: "idle", current: "", version: "" }); w.updateThen = [found]; w.start = { view: "update" }; } },
  "update-setup": { label: "Update: during the first setup", build: (w) => { updating(w); w.folders = folders(false); w.root = root(false); w.pairs = []; w.start = { step: "welcome" }; } },
  "settings-update-found": { label: "Settings: check finds an update", build: (w) => { update(w, { phase: "idle", version: "" }); w.checkFinds = true; w.start = { tab: "settings" }; } },
  "settings-update-manual": { label: "Settings: check finds an update, download page only", build: (w) => { update(w, { phase: "idle", version: "" }); w.checkFinds = true; w.checkManual = true; w.start = { tab: "settings" }; } },
  "settings-update-error": { label: "Settings: check fails", build: (w) => { update(w, { phase: "idle", version: "" }); w.checkFail = "Could not check for updates. Try again later."; w.start = { tab: "settings" }; } },
  "settings-update-source": { label: "Settings: built from source", build: (w) => { update(w, { phase: "idle", current: "v1.1.0-5-gabc123", version: "" }); w.checkFail = SOURCE_BUILD; w.start = { tab: "settings" }; } },
  "daemon-down": { label: "CloudFerry is not running", build: (w) => { w.up = false; w.pairs = []; } },
  "windows-folders": { label: "Windows: home folders", build: (w) => { w.folders = windowsFolders(); onWindows(w); } },
  "windows-keyring": {
    label: "Windows: key locked",
    build: (w) => { onWindows(w); w.pairs = w.pairs.map((p) => ({ ...p, state: "backoff", outcome: "KeyUnavailable", reason: "Windows Credential Manager cannot be used here.", next_retry: iso(-1 * MIN) })); },
  },
  "windows-daemon-down": { label: "Windows: CloudFerry is not running", build: (w) => { onWindows(w); w.up = false; w.pairs = []; } },
  "windows-settings": {
    label: "Windows: Settings",
    build: (w) => { onWindows(w); w.config.daemon.rclone_config_encrypted = false; w.start = { tab: "settings" }; },
  },
  loading: { label: "Loading skeletons", build: (w) => { w.loading = true; } },
};

export function mockApi(initial: string): Api {
  let current = initial in STATES ? initial : "ok";
  let w = base();
  const hs = new Set<Handlers>();
  let seq = 1000;
  const timers = new Set<number>();

  /** A newer run (or another mock state) ends the one before. */
  let updateRun = 0;
  let skipWait = false;
  const load = (id: string) => {
    timers.forEach((t) => clearInterval(t));
    timers.clear();
    updateRun++;
    current = id;
    w = base();
    STATES[id].build(w);
    setOS(w.os ?? "linux");
    // The sample history and notes are written for iCloud: under another cloud they name that one.
    const p = w.pairs[0];
    if (p?.provider_label && p.provider !== "icloud") {
      const named = (s: string) => s.replace(/iCloud/g, p.provider_label!);
      w.history = w.history.map((e) => ({ ...e, pair: p.name, message: named(e.message) }));
      w.folders = w.folders.map((f) => (f.note ? { ...f, note: named(f.note) } : f));
    }
  };
  load(current);

  const emit = (ev: Omit<DaemonEvent, "seq" | "time">) => hs.forEach((h) => h.onEvent({ ...ev, seq: ++seq, time: new Date().toISOString() }));
  const home = () => w.pairs[0];
  const setUpdate = (over: Partial<UpdateState>) => {
    w.update = { ...w.update, ...over };
    hs.forEach((h) => h.onUpdate({ ...w.update }));
  };
  const playUpdate = () => {
    (w.updateThen ?? []).forEach((over, i) => timers.add(window.setTimeout(() => setUpdate(over), 80 * (i + 1))));
  };
  /** Download, wait, install, restart, as the app does it. */
  const runUpdate = async () => {
    const mine = ++updateRun;
    const gone = () => updateRun !== mine;
    skipWait = false;
    const total = 42 * MB;
    const version = w.update.version;
    setUpdate({ phase: "downloading", done: 0, total, error: "", partial: false });
    for (let i = 1; i <= 5; i++) {
      await sleep(500);
      if (gone()) return;
      setUpdate({ done: (total * i) / 5 });
    }
    if (w.updateBusy) {
      setUpdate({ phase: "waiting" });
      for (let i = 0; i < 12 && !skipWait; i++) {
        await sleep(500);
        if (gone()) return;
      }
    }
    setUpdate({ phase: "installing" });
    await sleep(2500);
    if (gone()) return;
    if (w.updateFail) return setUpdate({ phase: "failed", error: w.updateFail });
    setUpdate({ phase: "restarting" });
    w.up = false;
    hs.forEach((h) => h.onDaemon(false));
    await sleep(2000);
    if (gone()) return;
    w.up = true;
    setUpdate({ phase: "idle", current: `v${version}`, version: "", done: 0, total: 0 });
    hs.forEach((h) => { h.onDaemon(true); h.onNavigate("updated", ""); });
  };
  /** Ends the waiting browser sign-in with "cancelled". */
  let cancelBrowser: (() => void) | undefined;
  const signedIn = () => {
    if (home()) { Object.assign(home(), { state: "idle", outcome: "OK", auth_age_days: home().auth_flow === "browser" ? null : 0, reason: "", signed_out: false, paused: false }); pushState(); }
  };
  const pushState = () => { if (home()) emit({ pair: home().name, kind: "state", data: { ...home() } }); };
  const find = (k: string) => (k === ROOT_KEY ? w.root : w.folders.find((f) => f.name === k));
  const asList = (): HomeFolderList => JSON.parse(JSON.stringify({ mode: "units", home_mode: true, folders: w.folders, root_files: w.root }));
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

  /** Runs the queue of checks: one at a time; the count moves every 300 ms (a folder named Games fails). */
  const runChecks = () => {
    if (w.frozen) return;
    const all = [w.root, ...w.folders] as (HomeFolderInfo | HomeRootFiles)[];
    if (all.some((f) => f.state === "checking")) return;
    const next = all.find((f) => f.state === "check_queued");
    if (!next) return;
    const key = next === w.root ? ROOT_KEY : (next as HomeFolderInfo).name;
    const quick = next.check?.mode === "quick";
    const total = quick ? 600 : 2400;
    next.state = "checking";
    next.check = { mode: quick ? "quick" : "full", checked: 0, total: -1, file: "" } as CheckInfo;
    let n = 0;
    const t = window.setInterval(() => {
      if (next.state !== "checking") { clearInterval(t); timers.delete(t); runChecks(); return; }
      n++;
      const c = next.check!;
      c.total = total;
      c.checked = Math.min(total, n * (total / 8));
      c.file = `${key === ROOT_KEY ? "" : key + "/"}file-${c.checked}.txt`;
      if (key === "Games" && n === 3) {
        next.state = "off"; next.check = undefined;
        next.note = "The check stopped: iCloud did not answer. Nothing was changed. Switch it on to check again.";
        clearInterval(t); timers.delete(t); runChecks();
      } else if (c.checked >= total) {
        c.file = "";
        c.result = makePreview(key, undefined, quick);
        next.state = "checked";
        clearInterval(t); timers.delete(t); runChecks();
      }
    }, 300);
    timers.add(t);
  };

  const reset = () => { hs.forEach((h) => h.onReset()); playUpdate(); };
  const afterLogin = async (): Promise<LoginStep> => { await sleep(500); return { done: true } as LoginStep; };
  const browserStep = () => ({ done: false, state: "browser", waiting: true, browser_url: AUTH_URL }) as LoginStep;

  return {
    mode: "mock",
    async platform() { return w.os ?? "linux"; },
    async getStatus() {
      if (w.loading) await new Promise(() => {});
      await sleep(120);
      if (!w.up) throw new Error("CloudFerry is not running");
      return { daemon: { version: w.update.current, pid: 4242, started: iso(3 * HOUR) }, pairs: w.pairs.map((p) => ({ ...p })), setup_needed: w.pairs.length === 0 } as any;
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
    async signOut() {
      await sleep(400);
      if (w.keyringLocked) throw new Error(KEYRING_LOCKED);
      if (home()) { Object.assign(home(), signedOut); pushState(); }
      return { ...home() };
    },
    async switchProvider(_p, provider) {
      await sleep(500);
      if (w.switchFail) throw new Error(w.switchFail);
      const next = byProvider(provider)(provider === "gdrive" ? { ...signedOut, own_key: false } : signedOut);
      w.pairs = [{ ...next, name: home().name }];
      pushState();
      return { ...home() };
    },
    async setProviderKey(_p, clientID, clientSecret) {
      await sleep(500);
      if (w.keyringLocked) throw new Error(KEYRING_LOCKED);
      if (w.keyFail) throw new Error(w.keyFail);
      if (!clientID !== !clientSecret) throw new Error("give both the client ID and the client secret, or neither to remove your own key");
      if (!clientID && !home().own_key) return { ...home() };
      // Only that there is a key is kept: the values go nowhere.
      Object.assign(home(), signedOut, { own_key: !!clientID, reason: w.keyLost ? SET_ASIDE : "Signed out of Google Drive. Your files are still here." });
      w.keyRefused = w.keyLost = false;
      pushState();
      return { ...home() };
    },
    async getStartup() {
      if (w.startupMode === "loading") await new Promise(() => {});
      await sleep(150);
      if (w.startupMode === "error") throw new Error("CloudFerry did not answer.");
      return { ...w.startup };
    },
    async setStartup(on) {
      await sleep(600);
      if (w.startupMode === "fail-save") throw new Error("The settings folder could not be written.");
      w.startup = { ...w.startup, start_at_login: on, enabled: w.startup.managed && on, note: w.startup.managed ? "" : w.startup.note };
      return { ...w.startup };
    },
    async openGoogleKeyGuide() {
      if (w.guideFail) throw new Error("xdg-open failed");
    },
    async openAuthURL(url) {
      if (url !== AUTH_URL) throw new Error("Only the local sign-in page can be opened.");
    },
    async loginCancel() {
      cancelBrowser?.();
      return { ...home() };
    },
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
    async checkFolder(_p, key, mode) {
      await sleep(250);
      const f = find(key)!;
      f.state = "check_queued"; f.note = undefined as any;
      f.check = { mode, checked: 0, total: -1, file: "" } as CheckInfo;
      runChecks();
    },
    async applyFolder(_p, key, _t) {
      await sleep(300);
      const f = find(key)!;
      if (f.state !== "checked" || f.check?.result?.token !== _t) throw new Error("This folder has no finished check to start. Check it again.");
      f.state = "queued"; f.note = undefined as any; delete f.check;
      home().state = home().state === "idle" ? "syncing" : home().state;
      pushState();
      runQueue();
    },
    async cancelFolder(_p, key) {
      await sleep(200);
      const f = find(key)!;
      f.state = "off"; delete f.progress; delete f.check;
      f.note = "Cancelled by you. Nothing was changed or deleted.";
      settled();
      runChecks();
      runQueue();
    },
    async folderOff(_p, key) { await sleep(300); const f = find(key)!; f.state = "off"; f.outcome = ""; },
    async renameCloudFolder(_p, name) {
      await sleep(600);
      if (name.toLowerCase() === "taken") throw new Error("something named \"" + name + "\" already exists in iCloud. Choose another name, or use \"Use another folder\" to merge with it");
      if (name.toLowerCase() === "nostep") throw new Error("iCloud cannot rename a folder in one step here, so it cannot be renamed safely. Use \"Use another folder\" (switch) instead");
      home().remote = "icloud:" + name; (home() as any).cloud_folder = name; pushState();
    },
    async switchCloudFolder(_p, name) {
      await sleep(600);
      home().remote = "icloud:" + name; (home() as any).cloud_folder = name;
      for (const f of w.folders) if (f.state === "on") { f.state = "check_queued"; f.outcome = ""; }
      pushState();
    },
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
    ...mockCloud(() => w.cloudFail, () => w.pairs[0]?.provider),
    async listTrash() { await sleep(250); return w.trash.map((t) => ({ ...t })); },
    async restoreTrash(_p, runId, path) {
      await sleep(400);
      w.trash = w.trash.filter((t) => !(t.run_id === runId && t.path === path));
      return path;
    },
    async getConfig() { await sleep(100); return JSON.parse(JSON.stringify(w.config)); },
    async addPair(r) {
      await sleep(300);
      const remote = r.provider === "gdrive" ? "cf-gdrive.drive" : r.provider === "onedrive" ? "cf-onedrive.onedrive" : "icloud";
      const keyless = r.provider === "gdrive" ? { own_key: false } : {};
      w.pairs = [byProvider(r.provider)({ name: r.name, remote: `${remote}:${r.remote_path}`, state: "idle", ...keyless })];
      w.config.pairs![0].remote = `icloud:${r.remote_path}`;
      return { ...w.pairs[0] };
    },
    async loginStart(_p, r) {
      await sleep(w.browserHangs ? 0 : 700);
      if ([w.root, ...w.folders].some((f) => ["check_queued", "checking", "queued", "linking"].includes(f.state))) {
        throw new Error("CloudFerry is setting up folders right now. Sign in again when that is done, or cancel the folders that are still working.");
      }
      if (w.keyringLocked) throw new Error(KEYRING_LOCKED);
      if (home()?.provider === "gdrive" && (!home().own_key || w.keyLost)) throw new Error(KEY_REQUIRED);
      if (home()?.auth_flow === "browser") {
        if (w.browserFail) throw new Error(w.browserFail);
        return browserStep();
      }
      if (r.password === "wrong") throw new Error("Apple did not accept this password.");
      return { done: false, state: "s1", question: { name: "config_2fa", help: "Check your iPhone or other Apple device for the code.", secret: false, default: "" } };
    },
    async loginContinue(_p, r) {
      if (r.state === "browser") {
        await new Promise<void>((done, fail) => {
          const t = w.browserHangs ? 0 : window.setTimeout(done, 2500);
          cancelBrowser = () => { clearTimeout(t); fail(new Error("Sign-in was cancelled.")); };
        });
        if (w.keyRefused) throw new Error(KEY_REFUSED);
        signedIn();
        return { done: true } as LoginStep;
      }
      await sleep(600);
      if (r.answer.trim() === "000000") {
        return { done: false, state: "s1", error: "That code is not right. Check it and try again.", question: { name: "config_2fa", help: "Check your iPhone or other Apple device for the code.", secret: false, default: "" } };
      }
      signedIn();
      return afterLogin();
    },
    async openFolder() {},
    async openInCloud() {},
    async openConfigFile() {},
    async openProjectPage() {},
    async updateState() { return { ...w.update }; },
    async checkUpdate() {
      await sleep(900);
      if (w.checkFail) throw new Error(w.checkFail);
      if (["downloading", "waiting", "installing", "restarting", "installed"].includes(w.update.phase)) return { ...w.update };
      const checked_at = new Date().toISOString();
      setUpdate(w.checkFinds ? { ...found, manual: !!w.checkManual, checked_at } : { checked_at });
      return { ...w.update };
    },
    async startUpdate() {
      await sleep(200);
      if (w.startFail) throw new Error(w.startFail);
      runUpdate();
    },
    async updateNow() { skipWait = true; },
    async cancelUpdate() {
      if (w.update.phase !== "downloading" && w.update.phase !== "waiting") return;
      updateRun++;
      setUpdate({ phase: "available", done: 0, total: 0 });
    },
    async openUpdatePage() {},
    subscribe(h) {
      hs.add(h);
      const t = window.setTimeout(() => {
        if (w.progress && home()) h.onEvent({ seq: ++seq, time: new Date().toISOString(), pair: home().name, kind: "progress", data: { ...w.progress } });
        h.onDaemon(w.up);
        runChecks();
        playUpdate();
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
