// Plain helpers of the new screens: banner wording, activity items, dates (V1-6).
import { deleteCountText, guardFolders, guardStopped, relativeTime, ROOT_KEY } from "./model.ts";
import type { DaemonEvent, Pair, Progress } from "./model.ts";
import { cloudLabel, cloudTrash, shortCloud, signInState } from "./cloud.ts";

export type Tone = "ok" | "info" | "warn" | "bad";
export type BannerKind =
  | "ok" | "syncing" | "pending" | "paused" | "offline" | "retrying" | "keyring" | "signin" | "needs-you" | "error"
  | "setup" | "checked";

export interface Banner {
  kind: BannerKind;
  tone: Tone;
  title: string;
  detail?: string;
  /** The main action next to Sync now / Pause. */
  action?: "signin" | "review" | "checked" | "web";
  progress?: Progress;
  linking?: boolean;
  /** The user signed out (D-053): the button says "Sign in", not "Sign in again". */
  signedOut?: boolean;
  /** The pair the sign-in button is for. */
  pair?: string;
  /** No sign-in inside the app (`can_sign_in` false): what to do instead, with a Copy button. */
  help?: string;
}

function priority(p: Pair): number {
  if (p.state === "auth-required") return 100;
  if (guardStopped(p)) return 90;
  if (p.state === "error" || p.state === "blocked" || p.state === "attention" || p.state === "unlinked") return 85;
  if (p.state === "backoff") return 70;
  if (p.state === "offline") return 60;
  if (p.paused || p.state === "paused") return 50;
  if (p.state === "syncing") return 40;
  if (p.state === "pending") return 30;
  return 0;
}

/** The pair that decides the banner: the one that needs the user most. */
export function worstPair(pairs: Pair[]): Pair | undefined {
  return [...pairs].sort((a, b) => priority(b) - priority(a))[0];
}

function inMinutes(iso: string | null | undefined, now: number): string {
  if (!iso) return "a moment";
  const m = Math.ceil((Date.parse(iso) - now) / 60000);
  return m <= 1 ? "a minute" : `${m} minutes`;
}

/** The folders that are in a stage of D-049 (check queued, checking, checked, first sync queued/running). */
export interface SetupSummary {
  /** Folders with work going on, in the order they are shown. */
  active: { name: string; state: string }[];
  /** Folders whose check is done and that wait for the user's Start. */
  checked: string[];
}

const STAGE_WORD: Record<string, string> = { check_queued: "waiting", checking: "checking", queued: "waiting", linking: "syncing" };
const STAGE_ORDER = ["linking", "checking", "queued", "check_queued"];

export function setupSummary(items: { name: string; state: string }[]): SetupSummary | null {
  const active = items.filter((i) => i.state in STAGE_WORD)
    .sort((a, b) => STAGE_ORDER.indexOf(a.state) - STAGE_ORDER.indexOf(b.state));
  const checked = items.filter((i) => i.state === "checked").map((i) => i.name);
  return active.length + checked.length > 0 ? { active, checked } : null;
}

/** "Setting up 3 folders: Documents checking, Pictures syncing, Music waiting". */
export function setupTitle(active: { name: string; state: string }[]): string {
  const shown = active.slice(0, 3).map((i) => `${i.name} ${STAGE_WORD[i.state]}`).join(", ");
  const more = active.length > 3 ? ` and ${active.length - 3} more` : "";
  return `Setting up ${active.length} folder${active.length === 1 ? "" : "s"}: ${shown}${more}`;
}

export function checkedText(names: string[]): string {
  return names.length === 1 ? `${names[0]} is checked and waits for you` : `${names.length} folders are checked and wait for you`;
}

/** One line for the top of the main window: the pair's state, with the setup work of the folders on top of the calm states. */
export function bannerFor(
  pairs: Pair[], progress: Record<string, Progress>, linking: { name: string; waiting: number } | null, now: number,
  setup: SetupSummary | null = null,
): Banner {
  const b = pairBanner(pairs, progress, linking, now);
  if (!setup || !["ok", "pending", "syncing"].includes(b.kind)) return b; // trouble comes first
  const checked = setup.checked.length > 0;
  if (setup.active.length === 0) {
    return { kind: "checked", tone: "info", title: `${checkedText(setup.checked)}.`, detail: "Nothing starts until you press Start.", action: "checked" };
  }
  return {
    kind: b.kind === "syncing" ? "syncing" : "setup", tone: "info", title: `${setupTitle(setup.active)}.`, linking: b.linking, progress: b.progress,
    detail: checked ? `${checkedText(setup.checked)}.` : undefined, action: checked ? "checked" : undefined,
  };
}

/* ---- two items with one name (spec #10): the daemon's texts, rclonecmd/classify.go ---- */
const DUPLICATE = /\btwo items (named|with the same name|in one folder have the same name)/i;
const DUPLICATE_END = "it stays stopped.";
const STARTS_DUPLICATE = /^two items /;
// One whole part of a pair's reason that is a same-name stop. The folder's name in it cannot run into the next part.
const DUPLICATE_PART = /^(?:(?:folder (?:(?! needs you: |; folder |; the files in the top folder).)*?|the files in the top folder) needs you: )?two items (?:named|with the same name|in one folder have the same name).*?it stays stopped\.?(?:; |$)/is;

export function duplicateStopped(p: Pair): boolean {
  if (p.state !== "attention" && p.state !== "blocked") return false;
  return p.outcome === "DuplicateNames" || DUPLICATE.test(p.reason);
}

/** True when nothing else than same-name stops keeps the pair from syncing. */
function onlyDuplicates(p: Pair): boolean {
  if (p.outcome === "DuplicateNames") return true; // the lowest outcome: any other stop would have taken it over
  let rest = p.reason;
  for (let part = DUPLICATE_PART.exec(rest); part; part = DUPLICATE_PART.exec(rest)) rest = rest.slice(part[0].length);
  return rest === "";
}

/** False when the message says the two items are on this computer and names none in the cloud. */
export function duplicateInCloud(reason: string): boolean {
  return /two items named .* are in the same /i.test(reason) || !/same folder on this computer/.test(reason);
}

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/**
 * The daemon's message for one stopped folder. It gives a folder only the outcome; the words are in the
 * pair's reason, after "folder <name> needs you: ".
 */
export function folderStopMessage(reason: string, folder: string): string {
  const mark = `${folder === ROOT_KEY ? "the files in the top folder" : `folder ${folder}`} needs you: `;
  // At the start or after "; " only: "folder B" must not match inside "folder Old folder B".
  const after = reason.indexOf(`; ${mark}`);
  const at = reason.startsWith(mark) ? 0 : after < 0 ? -1 : after + 2;
  if (at >= 0) {
    const rest = reason.slice(at + mark.length);
    const end = rest.indexOf(DUPLICATE_END);
    if (end >= 0 && STARTS_DUPLICATE.test(rest)) return sentence(rest.slice(0, end + DUPLICATE_END.length));
  } else if (STARTS_DUPLICATE.test(reason)) {
    return sentence(reason); // one reason for the whole pair
  }
  return "Two items in this folder have the same name. Rename one, then sync this folder again. Until then it stays stopped.";
}

/** The banner of the worst pair. `linking` names a folder that is being set up. */
function pairBanner(
  pairs: Pair[], progress: Record<string, Progress>, linking: { name: string; waiting: number } | null, now: number,
): Banner {
  const p = worstPair(pairs);
  if (!p) return { kind: "ok", tone: "ok", title: "Nothing is set up yet." };
  const prog = progress[p.name];
  const cloud = shortCloud(cloudLabel(p));
  const why = signInState(p);
  if (why) {
    const how = p.can_sign_in ? { action: "signin" as const, pair: p.name } : { help: p.auth_help, pair: p.name };
    if (why === "signed-out") {
      return { kind: "signin", tone: "info", title: `Signed out of ${cloud}. Your files are still here.`, detail: `Nothing syncs until you sign in. Your folders stay on this computer and in ${cloud}.`, signedOut: true, ...how };
    }
    const title = why === "key-missing" ? `Your saved ${cloud} sign-in could not be opened.` : `Your ${cloud} sign-in expired.`;
    return { kind: "signin", tone: "bad", title, detail: p.can_sign_in ? "Sign in again to continue. Nothing was lost." : "Nothing was lost.", ...how };
  }
  if (guardStopped(p)) {
    const names = p.would_delete ?? [];
    const folders = guardFolders(names);
    const count = deleteCountText(names.length);
    const title = folders.length === 1 ? `${folders[0]} needs you: ${count} would be deleted.`
      : folders.length > 1 ? `${folders.length} folders need you: ${count} would be deleted.`
      : `Your files need you: ${count} would be deleted.`;
    return { kind: "needs-you", tone: "bad", title, detail: "CloudFerry stopped this sync. Nothing has been deleted.", action: "review" };
  }
  if (duplicateStopped(p)) {
    const what = onlyDuplicates(p) ? "two items have the same name" : "";
    const title = p.state === "attention"
      ? (what ? `A folder needs you: ${what}.` : "A folder needs you.")
      : `Syncing stopped: ${what || "a folder needs you"}.`;
    const web = !!p.web_url && duplicateInCloud(p.reason);
    return { kind: "needs-you", tone: "bad", title, detail: sentence(p.reason), action: web ? "web" : undefined, pair: p.name };
  }
  if (p.state === "attention" || p.state === "blocked" || p.state === "unlinked") {
    return { kind: "error", tone: "bad", title: p.reason || "A folder needs you.", detail: "Nothing was lost." };
  }
  if (p.state === "error") {
    return { kind: "error", tone: "bad", title: "Something went wrong.", detail: p.reason || "Nothing was lost." };
  }
  if (p.state === "backoff" && p.outcome === "KeyUnavailable") {
    return { kind: "keyring", tone: "warn", title: `Unlock your keyring so CloudFerry can reach ${cloud}.`, detail: "Nothing is lost. Unlock it, then try again. CloudFerry also tries by itself." };
  }
  if (p.state === "backoff") {
    return { kind: "retrying", tone: "warn", title: `Something went wrong. Trying again in ${inMinutes(p.next_retry, now)}.`, detail: p.reason || undefined };
  }
  if (p.state === "offline") {
    return { kind: "offline", tone: "warn", title: "Offline. CloudFerry will sync when you are back online." };
  }
  if (p.paused || p.state === "paused") {
    return { kind: "paused", tone: "warn", title: "Paused. Changes are remembered and sync when you resume." };
  }
  if (p.state === "syncing") {
    if (linking) {
      return {
        kind: "syncing", tone: "info", title: `Setting up ${linking.name}…`, linking: true, progress: prog,
        detail: linking.waiting > 0 ? `${linking.waiting} more waiting for their turn` : undefined,
      };
    }
    const n = prog?.transfers ?? 0;
    return { kind: "syncing", tone: "info", title: n > 0 ? `Syncing ${n} file${n === 1 ? "" : "s"}…` : "Syncing…", progress: prog };
  }
  if (p.state === "pending") {
    return { kind: "pending", tone: "warn", title: `${p.pending} change${p.pending === 1 ? "" : "s"} waiting to sync.` };
  }
  return { kind: "ok", tone: "ok", title: "Everything is up to date.", detail: `Last sync ${relativeTime(p.last_sync, now)}.` };
}

export type ActKind = "upload" | "download" | "trash" | "cloud-trash" | "conflict" | "error";

export interface Act {
  key: string;
  time: string;
  kind: ActKind;
  path: string;
  text: string;
}

/** The words of a transfer; `cloud` is the short name of the pair's cloud. */
function transfer(op: string, cloud: string): { kind: ActKind; text: string } | undefined {
  const t: Record<string, { kind: ActKind; text: string }> = {
    upload: { kind: "upload", text: `Uploaded to ${cloud}` },
    download: { kind: "download", text: "Downloaded to this computer" },
    "delete-local": { kind: "trash", text: "Moved to the CloudFerry trash" },
    "delete-remote": { kind: "cloud-trash", text: `Moved to ${cloudTrash(cloud)}` },
    "replaced-local": { kind: "conflict", text: "Replaced by the newer version from this computer (the older cloud version is in the trash)" },
    "replaced-cloud": { kind: "conflict", text: "Replaced by the newer cloud version (the older version on this computer is in the trash)" },
  };
  return t[op];
}

export function actFromHistory(e: { id: number; time: string; kind: string; op: string; path: string; message: string }, cloud = "iCloud"): Act | null {
  const base = { key: `h${e.id}`, time: e.time, path: e.path };
  if (e.kind === "transfer") {
    const t = transfer(e.op, cloud);
    return t ? { ...base, ...t } : { ...base, kind: "upload", text: e.op };
  }
  if (e.kind === "conflict" && e.op.startsWith("replaced-")) {
    const t = transfer(e.op, cloud);
    return t ? { ...base, ...t } : { ...base, kind: "conflict", text: e.message };
  }
  if (e.kind === "conflict") {
    return { ...base, kind: "conflict", text: e.op === "resolved" ? `Conflict resolved: ${e.message}` : `Both versions kept (${e.message})` };
  }
  if (e.kind === "error") return { ...base, kind: "error", text: e.message || "Something went wrong" };
  return null; // "sync" summaries are not shown
}

export function actFromEvent(ev: DaemonEvent, cloud = "iCloud"): Act | null {
  const base = { key: `e${ev.seq}`, time: ev.time };
  const d = ev.data ?? {};
  if (ev.kind === "transfer") {
    const t = transfer(d.op, cloud);
    return t ? { ...base, ...t, path: d.path ?? "" } : null;
  }
  if (ev.kind === "conflict") return { ...base, kind: "conflict", path: d.path ?? "", text: `Both versions kept (${d.copy})` };
  if (ev.kind === "error") return { ...base, kind: "error", path: "", text: d.message ?? "Something went wrong" };
  return null;
}

export const FILTERS = [
  { id: "all", label: "All" },
  { id: "upload", label: "Uploads" },
  { id: "download", label: "Downloads" },
  { id: "delete", label: "Deletes" },
  { id: "conflict", label: "Conflicts" },
  { id: "error", label: "Errors" },
] as const;
export type FilterId = (typeof FILTERS)[number]["id"];

/** The daemon filters history by kind only, so uploads/downloads/deletes ask for "transfer" and narrow here. */
export function filterKind(f: FilterId): string {
  return f === "all" ? "" : f === "conflict" || f === "error" ? f : "transfer";
}

export function filterMatches(f: FilterId, a: Act): boolean {
  switch (f) {
    case "all": return true;
    case "upload": return a.kind === "upload";
    case "download": return a.kind === "download";
    case "delete": return a.kind === "trash" || a.kind === "cloud-trash";
    case "conflict": return a.kind === "conflict";
    case "error": return a.kind === "error";
  }
}

const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString();

/** "today 14:02", "yesterday 09:30" or "12 Nov 09:30". */
export function whenText(iso: string | null | undefined, now: number): string {
  if (!iso) return "unknown";
  const d = new Date(iso);
  const t = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (sameDay(d, new Date(now))) return `today ${t}`;
  if (sameDay(d, new Date(now - 86400000))) return `yesterday ${t}`;
  return `${d.toLocaleDateString([], { day: "numeric", month: "short" })} ${t}`;
}

/** Heading of a trash group: Today, Yesterday or a date. */
export function dayLabel(iso: string, now: number): string {
  const d = new Date(iso);
  if (sameDay(d, new Date(now))) return "Today";
  if (sameDay(d, new Date(now - 86400000))) return "Yesterday";
  return d.toLocaleDateString([], { weekday: "long", day: "numeric", month: "long" });
}

/** "30d" -> 30; "forever" -> null. */
export function retentionDays(r: string | undefined): number | null {
  const m = /^(\d+)d$/.exec(r ?? "");
  return m ? Number(m[1]) : null;
}
