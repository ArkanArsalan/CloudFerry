// The update button (FR-48): what the banner, the window and Settings show for each state of the
// app's updater. Pure, no runtime imports but the system's words.

import { words } from "./platform.ts";

export type UpdatePhase =
  | "idle" | "available" | "downloading" | "waiting" | "installing" | "restarting" | "failed" | "installed";

/** `State` of app/internal/update, as the bridge sends it. */
export interface UpdateState {
  phase: UpdatePhase;
  /** The running version, "" until the app has looked it up. */
  current: string;
  version: string;
  page_url: string;
  /** Only the download page can help. */
  manual: boolean;
  done: number;
  total: number;
  error: string;
  /** Failed, but a part of the new version is installed. */
  partial: boolean;
  checked_at: string | null;
}

/** Versions come as "v1.1.0" or "1.2.0"; they are shown without the "v". */
export const versionText = (v: string) => v.replace(/^v/, "");

export const availableText = (s: UpdateState) => `CloudFerry ${versionText(s.version)} is available.`;

const RUNNING: readonly UpdatePhase[] = ["downloading", "waiting", "installing", "restarting"];
export const running = (phase: UpdatePhase) => RUNNING.includes(phase);

export const canCancel = (s: UpdateState) => s.phase === "downloading" || s.phase === "waiting";

/** Of the download, or null while the total is unknown. */
export function percent(s: UpdateState): number | null {
  if (s.total <= 0) return null;
  return Math.max(0, Math.min(100, Math.floor((s.done / s.total) * 100)));
}

/** Whether this run of the update had to wait: the state after it does not say so. */
export function trackWaited(waited: boolean, phase: UpdatePhase): boolean {
  if (phase === "waiting") return true;
  return waited && (phase === "installing" || phase === "restarting");
}

export interface Step {
  id: "download" | "wait" | "install" | "restart";
  state: "done" | "now" | "todo";
  label: string;
  hint?: string;
}

const STEP_OF: Partial<Record<UpdatePhase, Step["id"]>> = { downloading: "download", waiting: "wait", installing: "install", restarting: "restart" };

/** The steps of a running update; the waiting step only when it was reached. */
export function updateSteps(s: UpdateState, waited: boolean): Step[] {
  if (!running(s.phase)) return [];
  const order: Step["id"][] = s.phase === "waiting" || (waited && s.phase !== "downloading")
    ? ["download", "wait", "install", "restart"]
    : ["download", "install", "restart"];
  const now = order.indexOf(STEP_OF[s.phase]!);
  const pct = percent(s);
  return order.map((id, i): Step => {
    const state = i < now ? "done" : i === now ? "now" : "todo";
    if (id === "download") {
      const label = state !== "now" ? "Downloaded and checked" : pct === null ? "Downloading…" : `Downloading… ${pct}\u00a0%`;
      return { id, state, label };
    }
    if (id === "wait") return { id, state, label: "Waiting for the current sync to finish" };
    if (id === "install") return { id, state, label: "Installing…", hint: state === "done" ? undefined : words().passwordHint || undefined };
    return { id, state, label: "Restarting" };
  });
}

/**
 * The banner of the main page: the offer, or, when the window of an update that runs or waits for a
 * restart is closed, the way back to it. Never during the first setup.
 */
export function bannerKind(s: UpdateState, at: { setup: boolean; windowOpen: boolean }): "available" | "updating" | "installed" | null {
  if (at.setup) return null;
  if (s.phase === "available" || s.phase === "failed") return "available";
  if (at.windowOpen) return null;
  if (s.phase === "installed") return "installed";
  return running(s.phase) ? "updating" : null;
}

/** The main button of the offer and of the failure. */
export function mainAction(s: UpdateState): { kind: "update" | "page"; label: string } {
  if (s.manual) return { kind: "page", label: "Open the download page" };
  return { kind: "update", label: s.phase === "failed" ? "Try again" : "Update" };
}

const NOT_RESTARTED = "The update is installed, but CloudFerry could not restart.";

export function windowTitle(s: UpdateState): string {
  if (running(s.phase)) return `Updating to CloudFerry ${versionText(s.version)}`;
  if (s.phase === "failed") return s.partial ? "The update is not complete." : "The update was not installed.";
  if (s.phase === "installed") return NOT_RESTARTED;
  return availableText(s);
}

export const installedHelp = () => words().logInToFinish;
export const installedBannerText = () => `The update is installed. ${installedHelp()}`;

/** Never said after a partial update: the old version is then not what runs next. */
export function stillRunningText(s: UpdateState): string | null {
  return s.partial ? null : `CloudFerry ${versionText(s.current)} is still running.`;
}

/** What screen readers hear. It changes once per step, never with the percentage. */
export function announceText(s: UpdateState): string {
  switch (s.phase) {
    case "downloading": return "Downloading…";
    case "waiting": return "Downloaded and checked. Waiting for the current sync to finish.";
    case "installing": return ["Installing…", words().passwordHint].filter(Boolean).join(" ");
    case "restarting": return "Restarting";
    case "failed": return `${windowTitle(s)} ${s.error}`;
    case "installed": return `${NOT_RESTARTED} ${installedHelp()}`;
    default: return "";
  }
}

/**
 * Whether a new state opens or closes the window by itself. It opens for an update that already runs
 * when the app learns of it, and for the bad end of one; it closes after Cancel.
 */
export function windowMove(prev: UpdateState | null, next: UpdateState): "open" | "close" | null {
  if (next.phase === "idle") return "close";
  if (!prev || (prev.phase === "idle" && !prev.current)) {
    return running(next.phase) || next.phase === "installed" ? "open" : null;
  }
  if (!running(prev.phase)) return null;
  if (next.phase === "failed" || next.phase === "installed") return "open";
  return next.phase === "available" ? "close" : null;
}

/** The view "update" (tray, URL): "later" until the app knows its own version. */
export function viewUpdate(s: UpdateState | null): "open" | "no" | "later" {
  if (!s || (s.phase === "idle" && !s.current)) return "later";
  return s.phase === "idle" ? "no" : "open";
}

/** The result of "Check for updates"; null means that the window says it (an update runs or is installed). */
export function checkResult(s: UpdateState): { kind: "newest" | "available"; text: string } | null {
  if (s.phase === "idle") return { kind: "newest", text: "You have the newest version." };
  if (s.phase === "available" || s.phase === "failed") return { kind: "available", text: availableText(s) };
  return null;
}

/** A rejected check. A copy built from source is not broken: its text is information. */
export function checkProblem(message: string): { kind: "info" | "error"; text: string } {
  return { kind: message.includes("built from source") ? "info" : "error", text: message };
}

/**
 * The toast of the first start after an update, when the view "updated" asked for it: once per
 * version. Not while an update runs: the version is then still the old one.
 */
export function updatedToast(wanted: boolean, s: UpdateState | null, shownFor: string | null): string | null {
  if (!wanted || !s?.current || running(s.phase) || s.phase === "failed" || shownFor === versionText(s.current)) return null;
  return `CloudFerry was updated to ${versionText(s.current)}.`;
}

/** A wish for the view "update", held until the state can answer it. */
export function takeView(wanted: boolean, s: UpdateState | null): { open: boolean; wanted: boolean } {
  if (!wanted) return { open: false, wanted: false };
  const answer = viewUpdate(s);
  return { open: answer === "open", wanted: answer === "later" };
}

/** An answer to a question is old when an event arrived after the question. */
export function eventOrder() {
  let events = 0;
  return {
    event() { events++; },
    ask() {
      const at = events;
      return () => at === events;
    },
  };
}

/** What a result of "Check for updates" was said about: it goes when this changes. */
export const resultKey = (s: UpdateState | null) => (s ? `${s.phase} ${versionText(s.version)} ${versionText(s.current)}` : "");
