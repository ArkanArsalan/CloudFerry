// Plain helpers: wording and the shapes of the event data (docs/API.md).
import type {
  AddPairRequest as BaseAddPairRequest, Conflict, LoginStep as BaseLoginStep, Pair as BasePair,
} from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";

export type { Conflict };

/** The bindings plus the fields of specs #5-#7, so the app typechecks before and after they are generated. */
export type Pair = BasePair & {
  /** "iCloud Drive", "OneDrive" or "Google Drive". */
  provider_label?: string;
  /** "apple_id", "browser" or "" (no in-app sign-in). */
  auth_flow?: string;
  can_sign_in?: boolean;
};
export type AddPairRequest = BaseAddPairRequest & { provider?: string };
/** `waiting` and `browser_url`: the browser sign-in is running (spec #6). */
export type LoginStep = BaseLoginStep & { waiting?: boolean; browser_url?: string };
/** GET/PUT /v1/startup (spec #5). */
export interface Startup { start_at_login: boolean; enabled: boolean; managed: boolean; note: string }

export interface DaemonEvent {
  seq: number;
  time: string;
  pair: string;
  kind: "state" | "progress" | "transfer" | "conflict" | "error" | "notice";
  data: any;
}

export interface Progress {
  bytes: number;
  total_bytes: number;
  transfers: number;
  file: string;
  /** Set while a home folder is first linked in the background: the folder ("" = files directly in home) and "link". */
  folder?: string;
  phase?: string;
}

export interface Activity {
  key: string;
  time: string;
  pair: string;
  kind: "transfer" | "conflict" | "error";
  text: string;
}

export const ACTIVITY_LIMIT = 50;

/** Key of the "files directly in your home folder" row (not a valid folder name). */
export const ROOT_KEY = "/";

const STATE_TEXT: Record<string, string> = {
  unlinked: "Not linked yet",
  idle: "Up to date",
  pending: "Changes waiting to sync",
  syncing: "Syncing…",
  backoff: "Will try again soon",
  offline: "Offline",
  "auth-required": "Sign-in needed",
  blocked: "Stopped to protect your files",
  attention: "A folder needs you",
  error: "Something went wrong",
  paused: "Paused",
};

export function stateText(state: string): string {
  return STATE_TEXT[state] ?? state;
}

export const ATTENTION = new Set(["auth-required", "blocked", "attention", "error", "unlinked"]);

export type Overall = "down" | "attention" | "syncing" | "offline" | "paused" | "ok";

export function overall(up: boolean | null, pairs: Pair[]): Overall {
  if (up !== true) return "down";
  if (pairs.some((p) => ATTENTION.has(p.state))) return "attention";
  if (pairs.some((p) => p.state === "syncing" || p.state === "pending")) return "syncing";
  if (pairs.some((p) => p.state === "offline" || p.state === "backoff")) return "offline";
  if (pairs.length > 0 && pairs.every((p) => p.paused)) return "paused";
  return "ok";
}

export const OVERALL_TEXT: Record<Overall, string> = {
  down: "CloudFerry is not running",
  attention: "Needs attention",
  syncing: "Syncing…",
  offline: "Waiting for the network",
  paused: "Paused",
  ok: "All synced",
};

/** The reason in plain English, with the extra detail the daemon gives. */
export function pairDetail(p: Pair): string {
  if (p.state === "auth-required" && p.auth_help) return p.auth_help;
  if ((p.state === "blocked" || p.state === "attention") && (p.would_delete?.length ?? 0) > 0) {
    const n = p.would_delete!.length;
    return `${p.reason || "Too many deletions"} (${n} file${n === 1 ? "" : "s"} would be deleted). Nothing was deleted.`;
  }
  return p.reason;
}

export function relativeTime(iso: string | null | undefined, now: number): string {
  if (!iso) return "never";
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (s < 10) return "just now";
  if (s < 60) return `${s} seconds ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} minute${m === 1 ? "" : "s"} ago`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} hour${h === 1 ? "" : "s"} ago`;
  return `${Math.round(h / 24)} days ago`;
}

const OP_TEXT: Record<string, string> = {
  upload: "Uploaded",
  download: "Downloaded",
  "delete-local": "Deleted here (moved to trash)",
  "delete-remote": "Deleted in the cloud",
  conflict: "Conflict",
  "replaced-local": "Replaced by the newer version from this computer (older cloud version in the trash):",
  "replaced-cloud": "Replaced by the newer cloud version (older version on this computer in the trash):",
};

export function activityFromEvent(ev: DaemonEvent): Activity | null {
  const base = { key: `${ev.seq}`, time: ev.time, pair: ev.pair };
  switch (ev.kind) {
    case "transfer":
      return { ...base, kind: "transfer", text: `${OP_TEXT[ev.data?.op] ?? ev.data?.op} ${ev.data?.path ?? ""}` };
    case "conflict":
      return { ...base, kind: "conflict", text: `Conflict in ${ev.data?.path}: both versions kept (${ev.data?.copy})` };
    case "error":
      return { ...base, kind: "error", text: ev.data?.message ?? "Error" };
  }
  return null;
}

export function activityFromHistory(e: {
  id: number; time: string; pair: string; kind: string; op: string; path: string; message: string;
}): Activity | null {
  const base = { key: `h${e.id}`, time: e.time, pair: e.pair };
  switch (e.kind) {
    case "transfer":
      return { ...base, kind: "transfer", text: `${OP_TEXT[e.op] ?? e.op} ${e.path}` };
    case "conflict":
      if (e.op === "resolved") return { ...base, kind: "conflict", text: `Conflict resolved, ${e.message}: ${e.path}` };
      return { ...base, kind: "conflict", text: `Conflict in ${e.path}: both versions kept (${e.message})` };
    case "error":
      return { ...base, kind: "error", text: e.message || "Error" };
  }
  return null; // "sync" summaries are not shown here
}

export function percent(p?: Progress): number | null {
  if (!p || p.total_bytes <= 0) return null;
  return Math.min(100, Math.round((p.bytes / p.total_bytes) * 100));
}

export function formatTime(iso: string | null | undefined): string {
  return iso ? new Date(iso).toLocaleString() : "unknown";
}

export function formatBytes(n: number): string {
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024;
    i++;
  }
  return `${i === 0 ? n : n.toFixed(1)} ${u[i]}`;
}

/** True when the delete guard stopped this pair (or one of its folders). */
export function guardStopped(p: Pair): boolean {
  const n = p.would_delete?.length ?? 0;
  return (p.state === "blocked" && p.outcome === "DeleteGuard") || (p.state === "attention" && n > 0);
}

export const DELETE_LIST_LIMIT = 20;

/** Folders the stopped files live in (folder mode names start with the folder), or [] for the whole pair. */
export function guardFolders(names: string[]): string[] {
  const set = new Set<string>();
  for (const n of names) {
    const i = n.indexOf("/");
    if (i > 0) set.add(n.slice(0, i));
  }
  return [...set];
}

/** The daemon lists at most 50 names, so a full list means "at least". */
export function deleteCountText(n: number): string {
  const files = `${n}${n >= 50 ? " or more" : ""} file${n === 1 ? "" : "s"}`;
  return files;
}
