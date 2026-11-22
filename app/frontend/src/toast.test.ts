import test from "node:test";
import assert from "node:assert/strict";
import { toastTtl, TOAST_MS, capToasts } from "./toast.ts";

test("error toasts never auto-dismiss", () => {
  assert.equal(toastTtl("bad"), null);
});
test("ok and info toasts dismiss after TOAST_MS", () => {
  assert.equal(toastTtl("ok"), TOAST_MS);
  assert.equal(toastTtl("info"), 9000);
});

test("capToasts drops the oldest non-error toast first, an error only if all are errors", () => {
  const t = (id: number, tone: string) => ({ id, tone });
  const ids = (l: { id: number }[]) => l.map((x) => x.id);
  assert.deepEqual(ids(capToasts([t(1, "bad"), t(2, "ok"), t(3, "bad"), t(4, "info"), t(5, "ok")], 4)), [1, 3, 4, 5]);
  assert.deepEqual(ids(capToasts([t(1, "bad"), t(2, "bad"), t(3, "bad"), t(4, "bad"), t(5, "bad")], 4)), [2, 3, 4, 5]);
});
