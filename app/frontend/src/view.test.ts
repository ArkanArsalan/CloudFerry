import test from "node:test";
import assert from "node:assert/strict";
import { actFromHistory, bannerFor, duplicateInCloud, duplicateStopped, folderStopMessage } from "./view.ts";

const pair = (over: object = {}): any => ({
  name: "p", provider: "icloud", provider_label: "iCloud Drive", state: "auth-required", outcome: "AuthRequired",
  reason: "", auth_help: "Run: rclone config reconnect x:", can_sign_in: true, signed_out: false, paused: false, ...over,
});
const banner = (over: object = {}) => bannerFor([pair(over)], {}, null, 0);

test("sign-in banners follow the outcome and name the cloud", () => {
  assert.equal(banner().title, "Your iCloud sign-in expired.");
  assert.equal(banner({ outcome: "KeyMissing" }).title, "Your saved iCloud sign-in could not be opened.");
  assert.match(banner({ outcome: "" }).title, /^Signed out of iCloud/);
  assert.match(banner({ signed_out: true }).title, /^Signed out of iCloud/);
  assert.equal(banner({ provider: "onedrive", provider_label: "OneDrive" }).title, "Your OneDrive sign-in expired.");
  for (const outcome of ["AuthRequired", "KeyMissing", ""]) {
    const b = banner({ outcome });
    assert.deepEqual([b.action, b.pair, b.help], ["signin", "p", undefined]);
  }
});

test("without an in-app sign-in there is help instead of a button", () => {
  const b = banner({ can_sign_in: false });
  assert.equal(b.action, undefined);
  assert.equal(b.help, "Run: rclone config reconnect x:");
});

test("a locked keyring is not a sign-in", () => {
  const b = banner({ state: "backoff", outcome: "KeyUnavailable" });
  assert.equal(b.kind, "keyring");
  assert.equal(b.action, undefined);
});

test("activity names the pair's cloud", () => {
  const e = (op: string) => ({ id: 1, time: "", kind: "transfer", op, path: "a", message: "" });
  assert.equal(actFromHistory(e("upload"))!.text, "Uploaded to iCloud");
  assert.equal(actFromHistory(e("delete-remote"))!.text, "Moved to Recently Deleted in iCloud");
  assert.equal(actFromHistory(e("upload"), "OneDrive")!.text, "Uploaded to OneDrive");
  assert.equal(actFromHistory(e("delete-remote"), "OneDrive")!.text, "Moved to the OneDrive recycle bin");
});

// The daemon's texts: rclonecmd/classify.go DuplicateNamesMessage, units.go merger, cmd/cloudferry/app.go.
const END = "then sync or check this folder again. Until then it stays stopped.";
const cloudDup = (file: string) => `two items named "${file}" are in the same Google Drive folder. Rename one there, ${END}`;
const localDup = `two items with the same name, "a", are in the same folder on this computer (the names may differ only in how accents are stored). Rename one, ${END}`;
const generic = "two items in one folder have the same name. Rename one, then sync or check this folder again. Until then it stays stopped";
const stop = (over: object = {}) => banner({
  provider: "gdrive", provider_label: "Google Drive", web_url: "https://drive.google.com/", state: "attention", outcome: "PartlyBlocked",
  reason: `folder Documents needs you: ${cloudDup("x")}`, ...over,
});

test("a same-name stop shows the daemon's message and never says nothing was lost or deleted", () => {
  const cases = [
    stop(),
    stop({ state: "blocked", outcome: "DuplicateNames", reason: cloudDup("x") }),
    stop({ state: "blocked", outcome: "DuplicateNames", reason: generic }),
    stop({ reason: `folder A needs you: ${localDup}` }),
  ];
  for (const b of cases) {
    assert.deepEqual([b.kind, b.tone, b.pair], ["needs-you", "bad", "p"]);
    assert.match(b.title, /two items have the same name/i);
    assert.doesNotMatch(`${b.title} ${b.detail}`, /nothing (was|has been) (lost|deleted)/i);
  }
  assert.equal(cases[0].detail, `Folder Documents needs you: ${cloudDup("x")}`);
  assert.deepEqual(cases.map((b) => b.action), ["web", "web", "web", undefined]);
});

test("the cloud is offered only when the two items can be there", () => {
  assert.equal(duplicateInCloud(cloudDup("x")), true);
  assert.equal(duplicateInCloud(localDup), false);
  assert.equal(duplicateInCloud(`folder A needs you: ${localDup}; folder B needs you: ${cloudDup('q"q')}`), true);
  assert.equal(duplicateStopped({ state: "attention", outcome: "PartlyBlocked", reason: "folder A needs you: the marker is missing" } as any), false);
  assert.equal(duplicateStopped({ state: "syncing", outcome: "DuplicateNames", reason: "" } as any), false);
});

test("a folder row gets its own part of the pair's reason", () => {
  const reason = `folder A; B needs you: ${cloudDup("x; y")}; folder C needs you: ${localDup}; the files in the top folder needs you: ${cloudDup("z")}`;
  assert.equal(folderStopMessage(reason, "A; B"), `Two items named "x; y" are in the same Google Drive folder. Rename one there, ${END}`);
  assert.equal(folderStopMessage(reason, "C"), `T${localDup.slice(1)}`);
  assert.match(folderStopMessage(reason, "/"), /^Two items named "z"/);
  assert.equal(folderStopMessage(generic, "A"), `T${generic.slice(1)}`);
  assert.match(folderStopMessage("", "A"), /^Two items in this folder have the same name\./);
  assert.match(folderStopMessage("folder A needs you: too many deletions; " + `folder B needs you: ${cloudDup("x")}`, "Z"), /^Two items in this folder/);
});

test("Google Drive activity names its bin", () => {
  assert.equal(actFromHistory({ id: 1, time: "", kind: "transfer", op: "delete-remote", path: "a", message: "" }, "Google Drive")!.text, "Moved to the Google Drive bin");
});

test("the same-name title is only used when every part of the reason is a same-name stop", () => {
  const all = [
    `folder A; B needs you: ${cloudDup("x; y")}; the files in the top folder needs you: ${localDup}`,
    `folder A needs you: ${generic}; folder B needs you: ${cloudDup("z")}`,
  ];
  for (const reason of all) assert.match(stop({ reason }).title, /two items have the same name/i, reason);
  const mixed = [
    `folder A needs you: the safety marker file is missing; folder B needs you: ${cloudDup("x")}`,
    `folder B needs you: ${cloudDup("x")}; folder A needs you: the safety marker file is missing`,
    `folder A: could not reach Google Drive; folder B needs you: ${cloudDup("x")}`,
    `${cloudDup("x")}; folder A needs you: too many deletions`,
  ];
  for (const reason of mixed) {
    const b = stop({ reason });
    assert.deepEqual([b.kind, b.tone, b.title], ["needs-you", "bad", "A folder needs you."], reason);
    assert.equal(b.detail, reason.charAt(0).toUpperCase() + reason.slice(1));
    assert.doesNotMatch(`${b.title} ${b.detail}`, /nothing (was|has been) (lost|deleted)/i);
  }
  assert.equal(stop({ state: "blocked", reason: mixed[0] }).title, "Syncing stopped: a folder needs you.");
});

test("a folder row matches its folder only at the start of the reason or after a part", () => {
  const reason = `folder Old folder B needs you: ${cloudDup("x")}; folder B needs you: ${cloudDup("y")}`;
  assert.match(folderStopMessage(reason, "B"), /^Two items named "y"/);
  assert.match(folderStopMessage(`folder Old folder B needs you: ${cloudDup("x")}`, "B"), /^Two items in this folder/);
  assert.match(folderStopMessage(reason, "Old folder B"), /^Two items named "x"/);
});
