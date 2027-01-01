import test from "node:test";
import assert from "node:assert/strict";
import {
  actionsFor, baseName, canDropInto, clashes, crumbs, hasTime, jobPercent, jobTitle, joinPath, leavesComputer, nameError, NO_SELECTION,
  isGoogleDoc, localText, lockReason, parentPath, pasteBlocker, pendingEdits, select, sizeText, splitPath, syncBadge, syncText, takeBlocker, uploadedText,
} from "./explorerModel.ts";

test("splitPath ignores empty parts", () => {
  assert.deepEqual(splitPath(""), []);
  assert.deepEqual(splitPath("A/B"), ["A", "B"]);
  assert.deepEqual(splitPath("/A//B/"), ["A", "B"]);
});
test("joinPath works from the root and from a folder", () => {
  assert.equal(joinPath("", "A"), "A");
  assert.equal(joinPath("A/B", "C d"), "A/B/C d");
});
test("crumbs start at the drive root and every crumb has its full path", () => {
  assert.deepEqual(crumbs(""), [{ label: "iCloud Drive", path: "" }]);
  assert.deepEqual(crumbs("Fedora Link/Documents"), [
    { label: "iCloud Drive", path: "" },
    { label: "Fedora Link", path: "Fedora Link" },
    { label: "Documents", path: "Fedora Link/Documents" },
  ]);
});
test("sizeText is empty for folders and unknown sizes", () => {
  const f = (n: number) => `${n} B`;
  assert.equal(sizeText(true, 100, f), "");
  assert.equal(sizeText(false, -1, f), "");
  assert.equal(sizeText(false, 0, f), "0 B");
  assert.equal(sizeText(false, 12, f), "12 B");
});
test("syncBadge maps the daemon values", () => {
  assert.equal(syncBadge("cloud_folder"), "Synced by CloudFerry");
  assert.equal(syncBadge("on"), "On");
  assert.equal(syncBadge("off"), "Off");
  assert.equal(syncBadge(""), "");
});
test("hasTime rejects empty, bad and Go zero times", () => {
  assert.equal(hasTime(""), false);
  assert.equal(hasTime("nope"), false);
  assert.equal(hasTime("0001-01-01T00:00:00Z"), false);
  assert.equal(hasTime("2026-11-25T10:00:00Z"), true);
});

const f = (name: string, over: object = {}) => ({ name, is_dir: false, sync: "", ...over });
const ctx = { bin: "iCloud trash", localDir: "" };

test("select: plain, Ctrl toggle and Shift range", () => {
  const order = ["a", "b", "c", "d"];
  let s = select(NO_SELECTION, order, "b");
  assert.deepEqual(s.names, ["b"]);
  s = select(s, order, "d", { shift: true });
  assert.deepEqual(s.names, ["b", "c", "d"]);
  assert.deepEqual(select(s, order, "a", { shift: true }).names, ["a", "b"]);
  s = select(s, order, "c", { ctrl: true });
  assert.deepEqual(s.names, ["b", "d"]);
  assert.deepEqual(select(s, order, "a", { ctrl: true }).names, ["b", "d", "a"]);
});
test("a locked item blocks rename, move and delete for the whole selection and says why", () => {
  const r = actionsFor([f("x"), f("Documents", { is_dir: true, locked: "synced_folder" })], ctx);
  assert.deepEqual(r.actions, ["download", "clip", "copy", "properties"]);
  assert.match(r.note, /Documents is switched on/);
});
test("delete is not offered without a bin; show needs a local folder", () => {
  assert.ok(!actionsFor([f("x")], { bin: "", localDir: "" }).actions.includes("delete"));
  assert.ok(actionsFor([f("x")], ctx).actions.includes("delete"));
  assert.ok(!actionsFor([f("x")], ctx).actions.includes("show"));
  assert.ok(actionsFor([f("x")], { ...ctx, localDir: "/h" }).actions.includes("show"));
  assert.ok(!actionsFor([f("x", { sync: "off" })], { ...ctx, localDir: "/h" }).actions.includes("show"));
});
test("names clash ignoring case", () => {
  assert.deepEqual(clashes(["A.txt", "b"], [f("a.TXT")]), ["A.txt"]);
  assert.match(nameError("Notes", [f("notes")]), /already here/);
  assert.equal(nameError("Notes", [f("notes")], "notes"), "");
  for (const bad of ["", " ", "..", "a/b", ".cloudferry-x"]) assert.notEqual(nameError(bad, []), "");
});
test("a folder cannot receive itself, and a move needs another parent", () => {
  assert.equal(canDropInto("A/B", ["A"], true), false);
  assert.equal(canDropInto("A", ["A"], false), false);
  assert.equal(canDropInto("A", ["A/x"], true), false);
  assert.equal(canDropInto("A", ["A/x"], false), true);
  assert.equal(canDropInto("AB", ["A"], true), true);
});
test("moving out of the synced folder takes files off the computer", () => {
  assert.equal(leavesComputer([f("x")], "/h/Docs", ""), true);
  assert.equal(leavesComputer([f("x")], "/h/Docs", "/h/Music"), false);
  assert.equal(leavesComputer([f("x")], "", ""), false);
  assert.equal(leavesComputer([f("x", { sync: "off" })], "/h", ""), false);
});
test("job words, percent and paths", () => {
  assert.equal(jobPercent({ bytes_done: 5, bytes_total: 0 }), null);
  assert.equal(jobPercent({ bytes_done: 5, bytes_total: 10 }), 50);
  assert.equal(jobTitle({ kind: "upload", state: "cancelled" }), "Cancelled");
  assert.equal(jobTitle({ kind: "open", state: "failed" }), "Could not open");
  assert.equal(baseName("/home/a/b.txt"), "b.txt");
  assert.equal(parentPath("A/B/c"), "A/B");
  assert.equal(parentPath("A"), "");
});

test("cut is refused for locked items, paste is offered on a folder only", () => {
  assert.ok(actionsFor([f("x")], ctx).actions.includes("cut"));
  assert.ok(!actionsFor([f("x"), f("m", { locked: "marker" })], ctx).actions.includes("cut"));
  assert.ok(actionsFor([f("d", { is_dir: true })], { ...ctx, canPaste: true }).actions.includes("paste"));
  assert.ok(!actionsFor([f("x")], { ...ctx, canPaste: true }).actions.includes("paste"));
});
test("paste: not into itself, a cut needs another folder, one account", () => {
  const clip = (cut: boolean) => ({ pair: "a", cut, dir: "A", localDir: "", items: [f("B", { is_dir: true })] });
  assert.equal(pasteBlocker(clip(false), "a", "A"), "");
  assert.match(pasteBlocker(clip(true), "a", "A"), /Already in this folder/);
  assert.match(pasteBlocker(clip(false), "a", "A/B/C"), /into itself/);
  assert.match(pasteBlocker(clip(true), "b", "Z"), /one account/);
  assert.equal(pasteBlocker(clip(true), "a", "Z"), "");
});
test("only changed edits are listed, conflicts first", () => {
  const e = (id: string, state: "unchanged" | "modified" | "conflict") => ({ id, path: id, local: "", state });
  assert.deepEqual(pendingEdits([e("a", "modified"), e("b", "unchanged"), e("c", "conflict")]).map((x) => x.id), ["c", "a"]);
});

test("uploadedText follows where the upload went", () => {
  const e = (state: "modified" | "conflict") => ({ id: "1", path: "d/a.txt", local: "", state });
  assert.match(uploadedText(e("conflict"), "d/a (conflicted copy 2026-12-10).txt"), /"a \(conflicted copy 2026-12-10\)\.txt"/);
  assert.match(uploadedText(e("modified"), "d/a (conflicted copy 2026-12-10).txt"), /conflicted copy/);
  assert.equal(uploadedText(e("conflict"), "d/a.txt"), 'Uploaded "a.txt" under its original name.');
  assert.equal(uploadedText(e("modified"), "d/a.txt"), "");
  assert.equal(uploadedText(e("conflict"), undefined), "");
});

const doc = f("Plan", { locked: "google_doc", size: -1 });
const why = "Google Docs, Sheets and Slides stay in Google Drive; open them there.";

test("a Google document only opens in Google Drive or shows its properties", () => {
  assert.equal(isGoogleDoc(doc), true);
  assert.equal(isGoogleDoc(f("x")), false);
  assert.equal(lockReason(doc), why);
  const all = { bin: "Google Drive bin", localDir: "/h", canPaste: true };
  assert.deepEqual(actionsFor([doc], all), { actions: ["web", "properties"], note: why });
  // A mixed selection too, and the document's reason wins over another lock.
  const mixed = [f("Documents", { is_dir: true, locked: "synced_folder" }), f("x"), doc];
  assert.deepEqual(actionsFor(mixed, all), { actions: ["web", "properties"], note: why });
  assert.ok(!actionsFor([f("x")], all).actions.includes("web"));
});

test("a Google document can be neither cut nor copied", () => {
  assert.equal(takeBlocker(true, [f("x"), doc]), why);
  assert.equal(takeBlocker(false, [doc]), why);
  assert.equal(takeBlocker(false, [f("m", { locked: "marker" })]), "");
  assert.match(takeBlocker(true, [f("m", { locked: "marker" })]), /keep your files safe/);
  assert.equal(takeBlocker(true, [f("x")]), "");
});

test("a Google document in a synced folder is not on this computer", () => {
  assert.equal(localText(doc, "/h/Docs"), "Not synced: it stays in Google Drive");
  assert.equal(syncText(doc, "/h/Docs"), "Not synced");
  assert.equal(localText(f("x"), "/h/Docs"), "/h/Docs/x");
  assert.equal(localText(f("x", { sync: "off" }), "/h"), "Not synced");
  assert.equal(syncText(f("x"), "/h"), "Synced with this folder");
  assert.equal(syncText(f("x"), ""), "Not synced");
  assert.equal(syncText(f("d", { sync: "on" }), "/h"), "On");
});
