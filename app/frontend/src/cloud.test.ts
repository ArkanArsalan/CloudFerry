import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  accountName, afterKeyChange, authFlow, browserSignIn, cloudLabel, cloudTrash, googleKeyProblem, isKeyringError, keyToSend, needsGoogleKey,
  otherProviders, ownKeyForm, PROVIDERS, shortCloud, signInAttempt, signInState, signOutNote, syncNote,
} from "./cloud.ts";

test("names: iCloud users keep reading iCloud, OneDrive is named", () => {
  assert.equal(cloudLabel(undefined), "iCloud Drive");
  assert.equal(cloudLabel({ provider: "onedrive" }), "OneDrive");
  assert.equal(shortCloud("iCloud Drive"), "iCloud");
  assert.equal(shortCloud("OneDrive"), "OneDrive");
  assert.equal(accountName("OneDrive"), "Microsoft");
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

test("browser sign-in: a late answer of a sign-in the user left changes nothing", async () => {
  const late = [
    () => ({ done: true }),
    () => ({ done: false, error: "Google did not accept your Google key." }),
    () => { throw new Error("The sign-in was cancelled. Nothing was changed."); },
  ];
  for (const answer of late) {
    let current = true;
    const ok = await browserSignIn({
      loginStart: async () => waiting,
      loginContinue: async () => { current = false; return answer() as any; },
    }, "p", () => current, () => {});
    assert.equal(ok, false);
  }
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
  // The Windows words (cmd/cloudferry/words_windows.go, rclonecmd/words_windows.go).
  assert.ok(isKeyringError(windowsLocked));
  assert.ok(isKeyringError("CloudFerry's rclone config is encrypted and its key could not be read from Windows Credential Manager: sign in to Windows on this PC, then it continues by itself. Nothing was changed or deleted"));
  assert.ok(isKeyringError("cannot open CloudFerry's encrypted rclone config (is its key in Windows Credential Manager?): exit status 1"));
  assert.ok(!isKeyringError("sign in required: CloudFerry's saved sign-in can no longer be opened because its key was removed from Windows Credential Manager; sign in again. Nothing was changed."));
});

const windowsLocked = "Windows Credential Manager cannot be used: sign in to Windows on this PC, then try again. Nothing was changed.";

const ids = (p: any) => otherProviders(p).map((x) => x.id);

test("three clouds: Google Drive is named, signs in with Google in the browser and has a bin", () => {
  assert.deepEqual(PROVIDERS.map((x) => x.id), ["icloud", "onedrive", "gdrive"]);
  assert.equal(cloudLabel({ provider: "gdrive" }), "Google Drive");
  assert.equal(shortCloud("Google Drive"), "Google Drive");
  assert.equal(accountName("Google Drive"), "Google");
  assert.equal(authFlow({ provider: "gdrive" } as any), "browser");
  assert.equal(cloudTrash("Google Drive"), "the Google Drive bin");
});

test("a switch offers the two other clouds", () => {
  assert.deepEqual(ids({ provider: "icloud" }), ["onedrive", "gdrive"]);
  assert.deepEqual(ids({ provider: "onedrive" }), ["icloud", "gdrive"]);
  assert.deepEqual(ids({ provider: "gdrive" }), ["icloud", "onedrive"]);
});

const google = (over: object = {}): any => ({ provider: "gdrive", home_mode: true, can_sign_in: true, ...over });

test("the own-key form is for Google Drive only and only says that a key is in use", () => {
  assert.equal(ownKeyForm(undefined), "hidden");
  for (const provider of ["icloud", "onedrive"]) assert.equal(ownKeyForm(google({ provider, own_key: true })), "hidden");
  assert.equal(ownKeyForm(google({ home_mode: false })), "hidden");
  assert.equal(ownKeyForm(google({ can_sign_in: false })), "hidden");
  assert.equal(ownKeyForm(google()), "empty");
  assert.equal(ownKeyForm(google({ own_key: true })), "in-use");
});

test("only a complete key is sent; the last one is sent again only for a locked keyring", () => {
  const sent = { id: "i", secret: "s" };
  assert.deepEqual(keyToSend({ id: " i ", secret: "s" }, null, ""), { id: " i ", secret: "s" });
  assert.equal(keyToSend({ id: "i", secret: "" }, null, ""), null);
  assert.equal(keyToSend({ id: "  ", secret: "s" }, null, ""), null);
  assert.equal(keyToSend({ id: "", secret: "" }, sent, "the client ID must not start with a quote mark"), null);
  assert.deepEqual(keyToSend({ id: "", secret: "" }, sent, "your keyring is locked"), sent);
  assert.deepEqual(keyToSend({ id: "", secret: "" }, sent, windowsLocked), sent);
  assert.equal(keyToSend({ id: "n", secret: "" }, sent, "your keyring is locked"), null);
});

test("after a key change the user signs in again, unless nothing changed", () => {
  assert.deepEqual(afterKeyChange({ signed_out: true }, false), { signIn: true, message: "" });
  assert.equal(afterKeyChange({}, false).signIn, false);
  assert.equal(afterKeyChange({}, false).message, "That key is already in use. Nothing changed.");
  assert.equal(afterKeyChange({}, true).message, "No Google key was saved. Nothing changed.");
});

test("removing the key opens no sign-in: a new key is needed first", () => {
  assert.deepEqual(afterKeyChange({ signed_out: true }, true), { signIn: false, message: "Google Drive has no saved key now. You need one to sign in." });
});

test("a sign-out that says more than usual is shown, for Google Drive", () => {
  const out = (reason: string, over: object = {}) => signOutNote(google({ signed_out: true, reason, ...over }));
  assert.equal(out("Signed out of Google Drive. Your files are still here."), "");
  assert.match(out("Your saved sign-in could not be opened, so it was put aside. You are signed out."), /put aside/);
  assert.equal(out("put aside", { provider: "icloud" }), "");
  assert.equal(out("A folder needs you.", { signed_out: false }), "");
});

test("only Google Drive has files that stay in the cloud", () => {
  assert.equal(syncNote("Google Drive"), "Google Docs, Sheets and Slides stay in Google Drive and are not synced.");
  assert.equal(syncNote("iCloud Drive"), "");
  assert.equal(syncNote("OneDrive"), "");
});

test("the key step comes first for a Google Drive pair without a key and for no other pair", () => {
  assert.equal(needsGoogleKey(google()), true);
  assert.equal(needsGoogleKey(google({ home_mode: false })), true);
  assert.equal(needsGoogleKey(google({ own_key: true })), false);
  for (const provider of ["icloud", "onedrive"]) assert.equal(needsGoogleKey(google({ provider })), false);
  assert.equal(needsGoogleKey(undefined), false);
});

test("the daemon's two answers about the key are recognized by their words", () => {
  // cmd/cloudferry/loginerr.go: googleKeyRequired, browserMsgs and notPutBack.
  const refused = "Google did not accept your Google key. Check the client ID and secret, then try again.";
  assert.equal(googleKeyProblem("Google Drive needs your own Google key. Add it first, then sign in."), "required");
  assert.equal(googleKeyProblem(`${refused} Nothing was changed.`), "refused");
  assert.equal(googleKeyProblem(`${refused} Your previous sign-in could not be restored. Syncing stays stopped. Sign in again.`), "refused");
  for (const other of [
    "", "Your keyring is locked. Unlock it, then try again. Nothing was changed.",
    "The sign-in was not approved in the browser. Nothing was changed.",
    "The sign-in would not have used your own Google key, so CloudFerry stopped it. Nothing was changed.",
  ]) assert.equal(googleKeyProblem(other), null, other);
});

test("no screen calls the key optional or faster, or mentions a shared key", () => {
  for (const file of ["cloud.ts", "OwnKey.tsx", "SignIn.tsx", "Onboarding.tsx", "Settings.tsx"]) {
    assert.doesNotMatch(readFileSync(new URL(file, import.meta.url), "utf8"), /optional\.|shared key|slow down|faster/i, file);
  }
});

test("a started sign-in that is left is cancelled, a finished or never started one is not", () => {
  let cancelled = 0;
  const attempt = () => signInAttempt("a", async () => { cancelled++; });
  attempt().leave();
  assert.equal(cancelled, 0);

  const code = attempt();
  code.sent();
  code.answered(false); // the code step
  code.leave();
  assert.equal(cancelled, 1);

  const done = attempt();
  done.sent();
  done.answered(true);
  done.leave();
  assert.equal(cancelled, 1);
});

test("leaving while the daemon still answers cancels again when the answer comes", () => {
  let cancelled = 0;
  const a = signInAttempt("b", async () => { cancelled++; });
  a.sent();
  a.leave();
  a.answered(false);
  assert.equal(cancelled, 2);
  // React mounts effects twice in development: coming back clears "left".
  const b = signInAttempt("b", async () => { cancelled++; });
  b.leave();
  b.enter();
  b.sent();
  b.answered(false);
  assert.equal(cancelled, 2);
});

test("a late answer of a left attempt does not cancel a newer one of the same pair", () => {
  const cancelled: string[] = [];
  const attempt = (pair: string, name: string) => signInAttempt(pair, async () => { cancelled.push(name); });
  const old = attempt("c", "old");
  old.sent();
  old.leave(); // the dialog is closed during "Signing in…"
  const again = attempt("c", "new");
  again.sent(); // opened again and submitted
  old.answered(false);
  assert.deepEqual(cancelled, ["old"]);
  // An attempt of another pair does not count.
  const first = attempt("d", "first");
  first.sent();
  first.leave();
  attempt("e", "other").sent();
  first.answered(false);
  assert.deepEqual(cancelled, ["old", "first", "first"]);
});

test("an error of the cancel is ignored", async () => {
  const a = signInAttempt("f", async () => { throw new Error("daemon gone"); });
  a.sent();
  a.leave();
  await new Promise((r) => setTimeout(r, 0)); // an unhandled rejection would fail the run
});
