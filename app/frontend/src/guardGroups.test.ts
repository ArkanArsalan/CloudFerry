import test from "node:test";
import assert from "node:assert/strict";
import { groupByParent } from "./guardGroups.ts";
import { bannerHasActions } from "./bannerActions.ts";

test("groupByParent groups by parent folder with a count summary", () => {
  const g = groupByParent(["Documents/Taxes 2025/a.pdf", "Documents/Taxes 2025/b.pdf", "Documents/c.txt", "root.txt"]);
  assert.deepEqual(g.map((x) => x.summary), ["Documents/Taxes 2025: 2 files", "Documents: 1 file", "Home folder: 1 file"]);
  assert.deepEqual(g[0].names, ["a.pdf", "b.pdf"]);
});
test("the banner has no actions while the delete guard card is showing", () => {
  assert.equal(bannerHasActions("needs-you", true), false);
  assert.equal(bannerHasActions("needs-you", false), true);
  assert.equal(bannerHasActions("ok", true), true);
});
