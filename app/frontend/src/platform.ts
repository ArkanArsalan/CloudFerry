// The system the app runs on, and every text that differs between Linux and Windows (spec #13).
// No runtime imports: the pure helpers and their tests use this file.

export type System = "linux" | "windows";

let current: System = "linux";

export function setOS(name: string): void {
  current = name === "windows" ? "windows" : "linux";
}

/** Asked once, before the first screen shows, so no text changes in front of the user. */
export async function loadPlatform(ask: () => Promise<string>): Promise<void> {
  try {
    setOS(await ask());
  } catch {
    setOS("linux");
  }
}

/** Every text that differs: the Linux one first, the Windows one second. */
export function words(system: System = current) {
  const pick = <T>(linux: T, windows: T): T => (system === "windows" ? windows : linux);
  /** A path on this computer, written the way the system writes it. */
  const path = (p: string) => pick(p, p.replace(/\//g, "\\"));
  return {
    startAtLogin: pick(
      "Start CloudFerry when I log in",
      "Start CloudFerry when I sign in"),
    /** `command` is what to type in a terminal, "" when there is nothing to type. */
    serviceDown: pick(
      {
        text: "CloudFerry's background service is not running. It normally starts by itself when you log in. Try logging out and in again, or run ",
        command: "systemctl --user start cloudferry",
        rest: ". Your files are safe; this window updates by itself as soon as it starts.",
      },
      {
        text: "CloudFerry's background service is not running. CloudFerry starts it by itself. Quit CloudFerry from its tray icon and open it again; if that does not help, sign out of Windows and in again.",
        command: "",
        rest: " Your files are safe; this window updates by itself as soon as it starts.",
      }),
    keyringRow: pick(
      "Keyring",
      "Windows Credential Manager"),
    notEncrypted: pick(
      "Not encrypted (no keyring found)",
      "Not encrypted (Windows Credential Manager cannot be used)"),
    keyLockedTitle: (cloud: string) => pick(
      `Unlock your keyring so CloudFerry can reach ${cloud}.`,
      `Windows Credential Manager cannot be used, so CloudFerry cannot reach ${cloud}.`),
    keyLockedDetail: pick(
      "Nothing is lost. Unlock it, then try again. CloudFerry also tries by itself.",
      "Nothing is lost. Sign in to Windows on this PC, then try again. CloudFerry also tries by itself."),
    logInToFinish: pick(
      "Log out and in again to finish.",
      "Sign out of Windows and in again to finish."),
    /** While an update installs. Windows installs for the user only, so it never asks. */
    passwordHint: pick(
      "(your computer may ask for your password)",
      ""),
    showInFiles: pick(
      "Show in Files",
      "Show in File Explorer"),
    path,
    /** A folder of the home folder; `home` is the pair's local folder. */
    homePath: (home: string | undefined, name: string) => pick(
      `~/${name}`,
      home ? path(`${home.replace(/[\\/]+$/, "")}/${name}`) : name),
  };
}
