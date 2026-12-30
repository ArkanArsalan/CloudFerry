// Plain helpers about the clouds (specs #6, #7, #10): names, wording, sign-in state and the browser sign-in loop.
// Type-only imports: node --test runs this file directly.
import type { LoginStep, Pair } from "./model.ts";

export const ICLOUD = "iCloud Drive";

export interface Provider { id: "icloud" | "onedrive" | "gdrive"; label: string; how: string }

export const PROVIDERS: Provider[] = [
  { id: "icloud", label: ICLOUD, how: "Sign in with your Apple ID and a code from your Apple device." },
  { id: "onedrive", label: "OneDrive", how: "Sign in with Microsoft in your web browser. Personal, work or school account." },
  { id: "gdrive", label: "Google Drive", how: "Sign in with Google in your web browser. Your own My Drive." },
];

type Named = Partial<Pick<Pair, "provider" | "provider_label">> | undefined;

/** The full name: "iCloud Drive", "OneDrive" or "Google Drive". */
export function cloudLabel(p: Named): string {
  return p?.provider_label || PROVIDERS.find((x) => x.id === p?.provider)?.label || ICLOUD;
}

/** The name inside a sentence: iCloud users keep reading "iCloud". */
export function shortCloud(label: string): string {
  return label === ICLOUD ? "iCloud" : label;
}

/** Whose account the user signs in with. */
export function accountName(label: string): string {
  if (label === "OneDrive") return "Microsoft";
  return label === "Google Drive" ? "Google" : "Apple";
}

/** The clouds a pair can switch to. */
export function otherProviders(p: Named): Provider[] {
  return PROVIDERS.filter((x) => x.label !== cloudLabel(p));
}

/** Where deleted cloud files can be brought back from. `name` is the short name. */
export function cloudTrash(name: string): string {
  if (name === "iCloud") return "Recently Deleted in iCloud";
  return name === "Google Drive" ? "the Google Drive bin" : `the ${name} recycle bin`;
}

export function authFlow(p: Partial<Pick<Pair, "provider" | "auth_flow">> | undefined): "apple_id" | "browser" {
  const byName = p?.provider === "onedrive" || p?.provider === "gdrive";
  return p?.auth_flow === "browser" || (!p?.auth_flow && byName) ? "browser" : "apple_id";
}

export type SignInState = "signed-out" | "key-missing" | "expired";

/** Why the pair needs a sign-in, or null. A locked keyring is not one of these (it unlocks, then retries). */
export function signInState(p: Pair | undefined): SignInState | null {
  if (!p) return null;
  if (p.signed_out) return "signed-out";
  if (p.state !== "auth-required") return null;
  if (p.outcome === "KeyMissing") return "key-missing";
  return p.outcome === "" ? "signed-out" : "expired";
}

/**
 * The error of a locked keyring (`keyring_locked`, on Windows an unusable Credential Manager): only its
 * message reaches the app. A removed key is not one of these, so the store's name alone does not match.
 */
export function isKeyringError(message: string): boolean {
  return /keyring (is )?locked|unlock your keyring|is the keyring unlocked|Credential Manager cannot be used|could not be read from Windows Credential Manager|is its key in Windows Credential Manager/i.test(message);
}

export interface BrowserCalls {
  loginStart(pair: string, r: { apple_id: string; password: string }): Promise<LoginStep>;
  loginContinue(pair: string, r: { state: string; answer: string }): Promise<LoginStep>;
}

/**
 * The browser sign-in: start it, report the page to open, then long-poll until it is done.
 * Returns false when `current()` says the user left, whatever a late answer says; else errors of the daemon are thrown.
 */
export async function browserSignIn(calls: BrowserCalls, pair: string, current: () => boolean, onURL: (url: string) => void): Promise<boolean> {
  try {
    let step = await calls.loginStart(pair, { apple_id: "", password: "" });
    let shown = "";
    while (current()) {
      if (step.done) return true;
      if (step.error) throw new Error(step.error);
      if (!step.waiting) throw new Error("The sign-in did not start. Nothing was changed.");
      if (step.browser_url && step.browser_url !== shown) {
        shown = step.browser_url;
        onURL(shown);
      }
      step = await calls.loginContinue(pair, { state: "browser", answer: "" });
    }
    return false;
  } catch (e) {
    if (!current()) return false;
    throw e;
  }
}

/** The last attempt per pair that sent something to the daemon. */
const newestAttempt = new Map<string, object>();

/**
 * Follows a sign-in that goes in steps, to cancel it when its screen is left before it is done: the
 * app's update waits while a sign-in is open.
 */
export function signInAttempt(pair: string, cancel: () => Promise<unknown>) {
  const me = {};
  let open = false; // started and not finished
  let left = false;
  const stop = () => { if (open) cancel().catch(() => {}); };
  return {
    /** The screen is shown (again). */
    enter() { left = false; },
    leave() { left = true; stop(); },
    /** A step goes to the daemon. */
    sent() { open = true; newestAttempt.set(pair, me); },
    /** Its answer. The screen may be gone by then, and a newer attempt may run: that one is not ours to cancel. */
    answered(done: boolean) {
      if (done) open = false;
      else if (left && newestAttempt.get(pair) === me) stop();
    },
  };
}

/** What the user has to know before "everything in a folder is synced" is true. */
export function syncNote(label: string): string {
  return label === "Google Drive" ? "Google Docs, Sheets and Slides stay in Google Drive and are not synced." : "";
}

/* ---- the user's own Google key (spec #10) ---- */

/** Google Drive signs in only with the user's own key (D-077): true when the pair has none yet. */
export function needsGoogleKey(p: Partial<Pick<Pair, "provider" | "own_key">> | undefined): boolean {
  return p?.provider === "gdrive" && !p.own_key;
}

/**
 * The daemon's answers `google_key_required` and `google_key_refused`: only their messages reach the app.
 * "required" can also come for a pair with `own_key` (the saved config was lost).
 */
export function googleKeyProblem(message: string): "required" | "refused" | null {
  if (/needs your own Google key/i.test(message)) return "required";
  return /Google did not accept your Google key/i.test(message) ? "refused" : null;
}

/** rclone's guide for making a key. The daemon opens it; shown as text only when that fails. */
export const OWN_KEY_HELP = "https://rclone.org/drive/#making-your-own-client-id";

/** The form exists for a Google Drive pair only. A saved key is never read back: only that there is one. */
export function ownKeyForm(p: Partial<Pick<Pair, "provider" | "home_mode" | "can_sign_in" | "own_key">> | undefined): "hidden" | "empty" | "in-use" {
  if (p?.provider !== "gdrive" || !p.home_mode || !p.can_sign_in) return "hidden";
  return p.own_key ? "in-use" : "empty";
}

export interface OwnKeyValues { id: string; secret: string }

/**
 * What "Save" would send, or null while it cannot send. The fields are emptied once sent, so after a
 * locked keyring "Try again" sends `held` again, unless the user started to type a new key.
 */
export function keyToSend(typed: OwnKeyValues, held: OwnKeyValues | null, error: string): OwnKeyValues | null {
  if (typed.id.trim() && typed.secret.trim()) return typed;
  return !typed.id && !typed.secret && isKeyringError(error) ? held : null;
}

/** After the daemon answered Settings: sign in (a saved key only), or say what happened. */
export function afterKeyChange(p: Partial<Pick<Pair, "signed_out">>, removed: boolean): { signIn: boolean; message: string } {
  if (removed) return { signIn: false, message: p.signed_out ? "Google Drive has no saved key now. You need one to sign in." : "No Google key was saved. Nothing changed." };
  return p.signed_out ? { signIn: true, message: "" } : { signIn: false, message: "That key is already in use. Nothing changed." };
}

/** The daemon's reason for a sign-out when it is more than "Signed out", e.g. the old sign-in was put aside. */
export function signOutNote(p: Partial<Pick<Pair, "provider" | "signed_out" | "reason">> | undefined): string {
  if (p?.provider !== "gdrive" || !p.signed_out || !p.reason || p.reason.startsWith("Signed out")) return "";
  return p.reason;
}
