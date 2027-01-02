// The system the app runs on, and every text that differs between Linux and Windows (spec #13).
// No runtime imports: the pure helpers and their tests use this file.

export type System = "linux" | "windows";

let current: System = "linux";

export function setOS(name: string): void {
  current = name === "windows" ? "windows" : "linux";
}

/**
 * Asked once, before the first screen shows, so no text changes in front of the user. Without an
 * answer in `ms` the Linux words stay, and a later answer is ignored: the window is never blank.
 */
export function loadPlatform(ask: () => Promise<string>, ms = 2000): Promise<void> {
  return new Promise((done) => {
    let answered = false;
    const finish = (name: string) => {
      if (answered) return;
      answered = true;
      clearTimeout(timer);
      setOS(name);
      done();
    };
    const timer = setTimeout(() => finish("linux"), ms);
    new Promise<string>((r) => r(ask())).then(finish, () => finish("linux"));
  });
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
        text: "CloudFerry's background service is not running. CloudFerry starts it by itself. Quit CloudFerry from its tray icon and open it again; if that does not help, sign out of Windows and in again. If CloudFerry said that its last update was interrupted, run the CloudFerry setup again.",
        command: "",
        rest: " Your files are safe; this window updates by itself as soon as it starts.",
      }),
    /** Under the settings that only the settings file changes. */
    changeSetting: pick(
      "These come from the settings file. To change one, open the file under Advanced and restart CloudFerry.",
      "These come from the settings file. To change one, open the file under Advanced, then restart CloudFerry (sign out of Windows and in again)."),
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
    /**
     * A folder of the home folder, in the list of a pair without home mode. There the app does not
     * know the home path (the pair's local folder is another one), so Windows shows the name only.
     */
    homeFolder: (name: string) => pick(
      `~/${name}`,
      name),
    /** Whether that list shows a folder's note; the daemon's Windows notes are also about folders that are on. */
    showsHomeNote: (state: string) => state === "off" || pick(false, state === "on"),
  };
}

/**
 * Whether `handed`, the path the file manager passed on, is the file `relative` (with `/`) of the
 * folder `local`. `local` is the text of the config: on Windows it may use either slash and other
 * capitals. On Linux `\` is a normal character of a name, and capitals tell names apart.
 */
export function namesFile(handed: string, local: string, relative: string, system: System = current): boolean {
  const plain = (p: string) => (system === "windows" ? p.replace(/\\/g, "/").toLowerCase() : p);
  return plain(handed) === plain(`${plain(local).replace(/\/+$/, "")}/${relative}`);
}
