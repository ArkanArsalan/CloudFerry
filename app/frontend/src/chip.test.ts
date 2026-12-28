import test from "node:test";
import assert from "node:assert/strict";
import { chipFor } from "./chip.ts";

const home: any = { name: "h", state: "idle", paused: false };
const on = { name: "Docs", state: "on", where: "both" };

test("healthy on folder shows no chip; waiting uses the clock, paused keeps the pause icon", () => {
  assert.equal(chipFor(on, home, false, "", "ok"), null);
  assert.equal(chipFor(on, { ...home, state: "pending" }, false, "", "pending")?.icon, "clock");
  assert.equal(chipFor(on, { ...home, paused: true }, false, "", "paused")?.icon, "pause");
});
test("offline is never green Synced and has icon and word", () => {
  const c = chipFor(on, { ...home, state: "offline" }, false, "", "offline")!;
  assert.equal(c.label, "Offline");
  assert.notEqual(c.tone, "ok");
  assert.ok(c.icon);
});
test("signed out says Sign in needed, even though the pair is paused", () => {
  const c = chipFor(on, { ...home, paused: true }, false, "", "signin")!;
  assert.deepEqual([c.tone, c.label], ["bad", "Sign in needed"]);
});
test("retrying and error kinds are not Synced", () => {
  assert.equal(chipFor(on, home, false, "", "retrying")!.label, "Waiting to retry");
  assert.equal(chipFor(on, home, false, "", "error")!.label, "Not syncing");
});
test("off folders stay Off while degraded", () => {
  assert.equal(chipFor({ ...on, state: "off" }, home, false, "", "offline")!.label, "Off");
});

test("a folder stopped for two items of one name needs you; the others stay quiet", () => {
  const home: any = { state: "attention", paused: false };
  const on = (over: object) => ({ name: "A", state: "on", outcome: "OK", ...over });
  assert.deepEqual(chipFor(on({ outcome: "DuplicateNames" }), home, false, "", "needs-you"), { tone: "bad", label: "Needs you", icon: "alert" });
  assert.deepEqual(chipFor(on({ outcome: "AccessCheckFailed" }), home, false, "", "needs-you"), { tone: "bad", label: "Needs you", icon: "alert" });
  assert.equal(chipFor(on({}), home, false, "", "needs-you"), null);
  assert.equal(chipFor(on({ state: "off", outcome: "DuplicateNames" }), home, false, "", "needs-you")!.label, "Off");
});
