import test from "node:test";
import assert from "node:assert/strict";
import { actFromHistory, bannerFor } from "./view.ts";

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
