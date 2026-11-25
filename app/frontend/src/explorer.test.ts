import test from "node:test";
import assert from "node:assert/strict";
import { crumbs, hasTime, joinPath, sizeText, splitPath, syncBadge } from "./explorer.ts";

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
