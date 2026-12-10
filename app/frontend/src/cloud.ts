// Plain helpers about the two clouds (specs #6, #7): names, wording, sign-in state and the browser sign-in loop.
// Type-only imports: node --test runs this file directly.
import type { LoginStep, Pair } from "./model.ts";

export const ICLOUD = "iCloud Drive";

export interface Provider { id: "icloud" | "onedrive"; label: string; how: string }

export const PROVIDERS: Provider[] = [
  { id: "icloud", label: ICLOUD, how: "Sign in with your Apple ID and a code from your Apple device." },
  { id: "onedrive", label: "OneDrive", how: "Sign in with Microsoft in your web browser. Personal, work or school account." },
];

type Named = Partial<Pick<Pair, "provider" | "provider_label">> | undefined;

/** The full name: "iCloud Drive" or "OneDrive". */
export function cloudLabel(p: Named): string {
  return p?.provider_label || PROVIDERS.find((x) => x.id === p?.provider)?.label || ICLOUD;
}

/** The name inside a sentence: iCloud users keep reading "iCloud". */
export function shortCloud(label: string): string {
  return label === ICLOUD ? "iCloud" : label;
}

/** Whose account the user signs in with. */
export function accountName(label: string): string {
  return label === "OneDrive" ? "Microsoft" : "Apple";
}

export function otherProvider(p: Named): Provider {
  return PROVIDERS.find((x) => x.label !== cloudLabel(p))!;
}

/** Where deleted cloud files can be brought back from. `name` is the short name. */
export function cloudTrash(name: string): string {
  return name === "iCloud" ? "Recently Deleted in iCloud" : `the ${name} recycle bin`;
}

export function authFlow(p: Partial<Pick<Pair, "provider" | "auth_flow">> | undefined): "apple_id" | "browser" {
  return p?.auth_flow === "browser" || (!p?.auth_flow && p?.provider === "onedrive") ? "browser" : "apple_id";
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

/** The error of a locked keyring (`keyring_locked`): only its message reaches the app. */
export function isKeyringError(message: string): boolean {
  return /keyring (is )?locked|unlock your keyring|is the keyring unlocked/i.test(message);
}

export interface BrowserCalls {
  loginStart(pair: string, r: { apple_id: string; password: string }): Promise<LoginStep>;
  loginContinue(pair: string, r: { state: string; answer: string }): Promise<LoginStep>;
}

/**
 * The browser sign-in: start it, report the page to open, then long-poll until it is done.
 * Returns false when `current()` says the user left; errors of the daemon are thrown.
 */
export async function browserSignIn(calls: BrowserCalls, pair: string, current: () => boolean, onURL: (url: string) => void): Promise<boolean> {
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
}
