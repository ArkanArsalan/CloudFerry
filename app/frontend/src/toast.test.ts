import test from "node:test";
import assert from "node:assert/strict";
import { toastTtl, TOAST_MS } from "./toast.ts";

test("error toasts never auto-dismiss", () => {
  assert.equal(toastTtl("bad"), null);
});
test("ok and info toasts dismiss after TOAST_MS", () => {
  assert.equal(toastTtl("ok"), TOAST_MS);
  assert.equal(toastTtl("info"), 9000);
});
