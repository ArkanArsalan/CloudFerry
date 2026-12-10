import test from "node:test";
import assert from "node:assert/strict";
import { accountName, authFlow, browserSignIn, cloudLabel, cloudTrash, isKeyringError, otherProvider, shortCloud, signInState } from "./cloud.ts";

test("names: iCloud users keep reading iCloud, OneDrive is named", () => {
  assert.equal(cloudLabel(undefined), "iCloud Drive");
  assert.equal(cloudLabel({ provider: "onedrive" }), "OneDrive");
  assert.equal(shortCloud("iCloud Drive"), "iCloud");
  assert.equal(shortCloud("OneDrive"), "OneDrive");
  assert.equal(accountName("OneDrive"), "Microsoft");
  assert.equal(otherProvider({ provider: "icloud" }).id, "onedrive");
  assert.equal(otherProvider({ provider: "onedrive" }).id, "icloud");
  assert.equal(cloudTrash("OneDrive"), "the OneDrive recycle bin");
});

test("flow and sign-in state", () => {
  assert.equal(authFlow({ provider: "onedrive" } as any), "browser");
  assert.equal(authFlow({ auth_flow: "apple_id" } as any), "apple_id");
  assert.equal(signInState({ state: "auth-required", outcome: "AuthRequired" } as any), "expired");
  assert.equal(signInState({ state: "auth-required", outcome: "KeyMissing" } as any), "key-missing");
  assert.equal(signInState({ state: "auth-required", outcome: "" } as any), "signed-out");
  assert.equal(signInState({ state: "backoff", outcome: "KeyUnavailable" } as any), null);
});

const url = "http://127.0.0.1:53682/auth?state=a";
const waiting = { done: false, state: "browser", waiting: true, browser_url: url } as any;

test("browser sign-in: opens the page once and long-polls until done", async () => {
  const answers = [waiting, waiting, { done: true }];
  const bodies: unknown[] = [];
  const opened: string[] = [];
  const ok = await browserSignIn({
    loginStart: async (_p, r) => { bodies.push(r); return answers.shift(); },
    loginContinue: async (_p, r) => { bodies.push(r); return answers.shift(); },
  }, "p", () => true, (u) => opened.push(u));
  assert.equal(ok, true);
  assert.deepEqual(opened, [url]);
  assert.deepEqual(bodies, [{ apple_id: "", password: "" }, { state: "browser", answer: "" }, { state: "browser", answer: "" }]);
});

test("browser sign-in: leaving stops the polling", async () => {
  let current = true;
  let polls = 0;
  const ok = await browserSignIn({
    loginStart: async () => waiting,
    loginContinue: async () => { polls++; current = false; return waiting; },
  }, "p", () => current, () => {});
  assert.equal(ok, false);
  assert.equal(polls, 1);
});

test("browser sign-in: errors and a step that is not waiting are thrown", async () => {
  const run = (step: any) => browserSignIn({ loginStart: async () => step, loginContinue: async () => step }, "p", () => true, () => {});
  await assert.rejects(run({ done: false, error: "refused" }), /refused/);
  await assert.rejects(run({ done: false, state: "s1" }), /did not start/);
});

test("isKeyringError matches the locked keyring only, not a missing key", () => {
  // The daemon's messages (cmd/cloudferry/signin.go, unreadable.go, rclonecmd/classify.go).
  assert.ok(isKeyringError("keyring locked: your keyring is locked: unlock it (log in to the desktop session or unlock the Secret Service), then try again. Nothing was changed."));
  assert.ok(isKeyringError("CloudFerry's rclone config is encrypted and its key could not be read: unlock your keyring (log in to the desktop session or unlock the Secret Service), then it continues by itself."));
  assert.ok(isKeyringError("cannot open CloudFerry's encrypted rclone config (is the keyring unlocked?): exit status 1"));
  assert.ok(!isKeyringError("sign in required: CloudFerry's saved sign-in can no longer be opened because its key was removed from your keyring; sign in again. Nothing was changed."));
  assert.ok(!isKeyringError(""));
});
