import test, { afterEach } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { loadPlatform, namesFile, setOS, words } from "./platform.ts";
import { bannerFor } from "./view.ts";
import { announceText, installedBannerText, installedHelp, updateSteps } from "./updateModel.ts";
import { localText } from "./explorerModel.ts";

afterEach(() => setOS("linux"));

const update = (phase: string): any => ({ phase, current: "v1.1.0", version: "v1.2.0" });

test("the start at login switch", () => {
  assert.equal(words("linux").startAtLogin, "Start CloudFerry when I log in");
  assert.equal(words("windows").startAtLogin, "Start CloudFerry when I sign in");
});

test("the background service is not running", () => {
  const whole = (d: { text: string; command: string; rest: string }) => d.text + d.command + d.rest;
  assert.equal(whole(words("linux").serviceDown),
    "CloudFerry's background service is not running. It normally starts by itself when you log in. Try logging out and in again, or run systemctl --user start cloudferry. Your files are safe; this window updates by itself as soon as it starts.");
  assert.equal(words("linux").serviceDown.command, "systemctl --user start cloudferry");
  assert.equal(words("windows").serviceDown.command, "");
  assert.equal(whole(words("windows").serviceDown),
    "CloudFerry's background service is not running. CloudFerry starts it by itself. Quit CloudFerry from its tray icon and open it again; if that does not help, sign out of Windows and in again. If CloudFerry said that its last update was interrupted, run the CloudFerry setup again. Your files are safe; this window updates by itself as soon as it starts.");
});

test("how to change a setting of the file", () => {
  assert.equal(words("linux").changeSetting,
    "These come from the settings file. To change one, open the file under Advanced and restart CloudFerry.");
  assert.equal(words("windows").changeSetting,
    "These come from the settings file. To change one, open the file under Advanced, then restart CloudFerry (sign out of Windows and in again).");
});

test("the keyring row in Settings", () => {
  assert.deepEqual([words("linux").keyringRow, words("linux").notEncrypted], ["Keyring", "Not encrypted (no keyring found)"]);
  assert.deepEqual([words("windows").keyringRow, words("windows").notEncrypted],
    ["Windows Credential Manager", "Not encrypted (Windows Credential Manager cannot be used)"]);
});

test("the locked key banner", () => {
  const banner = () => bannerFor([{ name: "p", provider: "icloud", provider_label: "iCloud Drive", state: "backoff", outcome: "KeyUnavailable", reason: "", paused: false } as any], {}, null, 0);
  const linux = banner();
  assert.equal(linux.title, "Unlock your keyring so CloudFerry can reach iCloud.");
  assert.equal(linux.detail, "Nothing is lost. Unlock it, then try again. CloudFerry also tries by itself.");
  setOS("windows");
  const windows = banner();
  assert.equal(windows.kind, "keyring");
  assert.equal(windows.title, "Windows Credential Manager cannot be used, so CloudFerry cannot reach iCloud.");
  assert.equal(windows.detail, "Nothing is lost. Sign in to Windows on this PC, then try again. CloudFerry also tries by itself.");
});

test("an installed update that could not restart", () => {
  const texts = () => [installedHelp(), installedBannerText(), announceText(update("installed"))];
  assert.deepEqual(texts(), ["Log out and in again to finish.", "The update is installed. Log out and in again to finish.",
    "The update is installed, but CloudFerry could not restart. Log out and in again to finish."]);
  setOS("windows");
  assert.deepEqual(texts(), ["Sign out of Windows and in again to finish.", "The update is installed. Sign out of Windows and in again to finish.",
    "The update is installed, but CloudFerry could not restart. Sign out of Windows and in again to finish."]);
});

test("Windows never asks for a password while it installs", () => {
  const hint = () => updateSteps(update("installing"), false)[1].hint;
  assert.equal(hint(), "(your computer may ask for your password)");
  assert.equal(announceText(update("installing")), "Installing… (your computer may ask for your password)");
  setOS("windows");
  assert.equal(hint(), undefined);
  assert.equal(announceText(update("installing")), "Installing…");
});

test("the file manager", () => {
  assert.equal(words("linux").showInFiles, "Show in Files");
  assert.equal(words("windows").showInFiles, "Show in File Explorer");
});

test("a folder of the home folder: Windows shows the name only, the app does not know the home path there", () => {
  assert.equal(words("linux").homeFolder("Documents"), "~/Documents");
  assert.equal(words("windows").homeFolder("Documents"), "Documents");
});

test("a Linux home folder row shows a note only while it is off; Windows also while it is on", () => {
  const states = ["off", "check_queued", "checking", "checked", "queued", "linking", "on"];
  assert.deepEqual(states.filter((s) => words("linux").showsHomeNote(s)), ["off"]);
  assert.deepEqual(states.filter((s) => words("windows").showsHomeNote(s)), ["off", "on"]);
});

test("the path of a synced file in Properties", () => {
  const entry: any = { name: "a.txt", sync: "" };
  assert.equal(localText(entry, "/home/sam/Documents"), "/home/sam/Documents/a.txt");
  setOS("windows");
  assert.equal(localText(entry, "C:\\Users\\Name\\Documents"), "C:\\Users\\Name\\Documents\\a.txt");
  assert.equal(localText(entry, ""), "Not synced");
});

test("the system comes from the bridge; without an answer the Linux words stay", async () => {
  await loadPlatform(async () => "windows");
  assert.equal(words().keyringRow, "Windows Credential Manager");
  await loadPlatform(async () => { throw new Error("no bridge"); });
  assert.equal(words().keyringRow, "Keyring");
  setOS("windows");
  await loadPlatform(() => { throw new Error("no bindings"); });
  assert.equal(words().keyringRow, "Keyring");
  await loadPlatform(async () => "freebsd");
  assert.equal(words().keyringRow, "Keyring");
});

test("a bridge that never answers does not keep the window blank", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let ready = false;
  const loading = loadPlatform(() => new Promise<string>(() => {})).then(() => { ready = true; });
  const turn = () => new Promise((r) => setImmediate(r));
  t.mock.timers.tick(1999);
  await turn();
  assert.equal(ready, false);
  t.mock.timers.tick(1);
  await loading;
  assert.equal(words().keyringRow, "Keyring");
});

test("an answer after the time limit does not change the words on screen", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let answer = (_: string) => {};
  const loading = loadPlatform(() => new Promise<string>((r) => { answer = r; }));
  await new Promise((r) => setImmediate(r));
  t.mock.timers.tick(2000);
  await loading;
  answer("windows");
  await new Promise((r) => setImmediate(r));
  assert.equal(words().keyringRow, "Keyring");
});

test("an answer in time clears the timer", async (t) => {
  const cleared = t.mock.method(globalThis, "clearTimeout");
  await loadPlatform(async () => "windows");
  await loadPlatform(async () => { throw new Error("no bridge"); });
  assert.equal(cleared.mock.callCount(), 2);
});

// The file manager hands over a path; the conflict has the config's folder and a path relative to it.
test("the handed-over path names a conflict file on Windows", () => {
  const names = (handed: string, local: string, rel: string) => namesFile(handed, local, rel, "windows");
  const file = "C:\\Users\\anna\\Cloud\\sub\\file.txt";
  assert.ok(names(file, "C:\\Users\\anna\\Cloud", "sub/file.txt"));
  assert.ok(names(file, "c:\\users\\ANNA\\cloud", "Sub/File.TXT"), "other capitals");
  assert.ok(names(file, "C:/Users/anna/Cloud", "sub/file.txt"), "/ in local");
  assert.ok(names(file, "C:\\Users\\anna\\Cloud\\", "sub/file.txt"), "\\ at the end");
  assert.ok(names(file, "C:/Users/anna/Cloud/", "sub/file.txt"), "/ at the end");
  assert.ok(names("C:\\Users\\anna\\Cloud\\sub\\file (conflict).txt", "C:\\Users\\anna\\Cloud", "sub/file (conflict).txt"), "conflict copy");
  assert.ok(names("C:\\Users\\anna\\Documents\\a.txt", "C:\\Users\\anna", "Documents/a.txt"), "home mode");
  assert.ok(names("D:\\sub\\file.txt", "D:\\", "sub/file.txt"), "drive root");
  assert.ok(names("D:\\file.txt", "d:/", "file.txt"), "drive root, file on top");
  assert.ok(!names("C:\\Users\\anna\\Cloud\\other\\file.txt", "C:\\Users\\anna\\Cloud", "sub/file.txt"), "same name, other folder");
  assert.ok(!names("C:\\Users\\anna\\Cloud2\\sub\\file.txt", "C:\\Users\\anna\\Cloud", "sub/file.txt"), "folder name starts the same");
  assert.ok(!names("E:\\sub\\file.txt", "D:\\", "sub/file.txt"), "other drive");
});

test("the handed-over path names a conflict file on Linux only exactly", () => {
  const names = (handed: string, local: string, rel: string) => namesFile(handed, local, rel, "linux");
  assert.ok(names("/home/anna/Cloud/sub/file.txt", "/home/anna/Cloud", "sub/file.txt"));
  assert.ok(names("/home/anna/Cloud/sub/file.txt", "/home/anna/Cloud/", "sub/file.txt"), "/ at the end");
  assert.ok(names("/home/anna/Cloud/a\\b.txt", "/home/anna/Cloud", "a\\b.txt"), "\\ in a name");
  assert.ok(!names("/home/anna/Cloud/a\\b.txt", "/home/anna/Cloud", "a/b.txt"), "\\ is not a separator");
  assert.ok(!names("/home/anna/Cloud/File.txt", "/home/anna/Cloud", "file.txt"), "capitals of a name");
  assert.ok(!names("/home/anna/cloud/file.txt", "/home/anna/Cloud", "file.txt"), "capitals of a folder");
});

test("without a system given, the running one decides", () => {
  assert.ok(!namesFile("C:\\Cloud\\a.txt", "C:\\Cloud", "a.txt"));
  setOS("windows");
  assert.ok(namesFile("C:\\Cloud\\a.txt", "C:\\Cloud", "a.txt"));
});

// The screens take the texts from platform.ts: a Linux text built into a screen would show on Windows.
const LINUX_ONLY = [
  /when I log in/, /when you log in/, /logging out/, /systemctl --user/, /Log out and in again/,
  /["'>`]Keyring["'<`]/, /no keyring found/, /Unlock your keyring so/, /Unlock it, then try again\. CloudFerry also/,
  /your computer may ask for your password/, /Show in Files/, /~\/(\$?\{|<)/, /and restart CloudFerry\./,
];

test("no screen has a Linux-only text built in", () => {
  const dir = new URL(".", import.meta.url);
  const screens = readdirSync(dir).filter((f) => /\.tsx?$/.test(f) && !/^(platform|mock)|\.test\./.test(f));
  assert.ok(screens.includes("App.tsx") && screens.includes("view.ts"));
  const found = screens.flatMap((f) => {
    const source = readFileSync(new URL(f, dir), "utf8");
    return LINUX_ONLY.filter((text) => text.test(source)).map((text) => `${f}: ${text.source}`);
  });
  assert.deepEqual(found, []);
});

test("every guarded text is one of the Linux texts", () => {
  const l = words("linux");
  const texts = [l.startAtLogin, l.serviceDown.text, l.serviceDown.command, l.logInToFinish, `"${l.keyringRow}"`, l.notEncrypted,
    l.keyLockedTitle("iCloud"), l.keyLockedDetail, l.passwordHint, l.showInFiles, "~/{name}", l.changeSetting];
  for (const guard of LINUX_ONLY) assert.ok(texts.some((t) => guard.test(t)), guard.source);
});
