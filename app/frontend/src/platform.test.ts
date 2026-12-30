import test, { afterEach } from "node:test";
import assert from "node:assert/strict";
import { loadPlatform, setOS, words } from "./platform.ts";
import { bannerFor } from "./view.ts";
import { announceText, installedBannerText, installedHelp, updateSteps } from "./update.ts";
import { localText } from "./explorer.ts";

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
    "CloudFerry's background service is not running. CloudFerry starts it by itself. Quit CloudFerry from its tray icon and open it again; if that does not help, sign out of Windows and in again. Your files are safe; this window updates by itself as soon as it starts.");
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

test("a folder of the home folder", () => {
  assert.equal(words("linux").homePath("/home/sam", "Documents"), "~/Documents");
  assert.equal(words("linux").homePath(undefined, "Documents"), "~/Documents");
  assert.equal(words("windows").homePath("C:\\Users\\Name", "Documents"), "C:\\Users\\Name\\Documents");
  assert.equal(words("windows").homePath("C:\\Users\\Name\\", "Documents"), "C:\\Users\\Name\\Documents");
  assert.equal(words("windows").homePath(undefined, "Documents"), "Documents");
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
  await loadPlatform(async () => "freebsd");
  assert.equal(words().keyringRow, "Keyring");
});
