import test from "node:test";
import assert from "node:assert/strict";
import {
  announceText, availableText, bannerKind, canCancel, checkProblem, checkResult, eventOrder, mainAction, percent, resultKey,
  running, stillRunningText, takeView, trackWaited, updatedToast, updateSteps, versionText, viewUpdate, windowMove, windowTitle,
} from "./updateModel.ts";

const state = (phase: string, over: object = {}): any => ({
  phase, current: "v1.1.0", version: "1.2.0", page_url: "", manual: false, done: 0, total: 0, error: "", partial: false,
  checked_at: null, ...over,
});
const rows = (s: any, waited = false) => updateSteps(s, waited).map((x) => [x.label, x.state]);

test("a leading v is never shown", () => {
  assert.equal(versionText("v1.1.0"), "1.1.0");
  assert.equal(versionText("1.2.0-rc1"), "1.2.0-rc1");
  assert.equal(versionText(""), "");
  assert.equal(availableText(state("available", { version: "v1.2.0" })), "CloudFerry 1.2.0 is available.");
});

test("percent is known only with a total, and stays within 0 to 100", () => {
  assert.equal(percent(state("downloading")), null);
  assert.equal(percent(state("downloading", { done: 459, total: 1000 })), 45);
  assert.equal(percent(state("downloading", { done: 1200, total: 1000 })), 100);
});

test("only a download or a wait can be cancelled", () => {
  const all = ["idle", "available", "downloading", "waiting", "installing", "restarting", "failed", "installed"];
  assert.deepEqual(all.filter((p) => canCancel(state(p))), ["downloading", "waiting"]);
  assert.deepEqual(all.filter((p) => running(p as any)), ["downloading", "waiting", "installing", "restarting"]);
});

test("downloading shows three steps, with the percentage when it is known", () => {
  assert.deepEqual(rows(state("downloading", { done: 45, total: 100 })), [
    ["Downloading… 45\u00a0%", "now"], ["Installing…", "todo"], ["Restarting", "todo"],
  ]);
  assert.equal(rows(state("downloading"))[0][0], "Downloading…");
  assert.equal(updateSteps(state("downloading"), false)[1].hint, "(your computer may ask for your password)");
});

test("the waiting step is there only when it was reached", () => {
  assert.deepEqual(rows(state("waiting"), true), [
    ["Downloaded and checked", "done"], ["Waiting for the current sync to finish", "now"], ["Installing…", "todo"], ["Restarting", "todo"],
  ]);
  assert.deepEqual(rows(state("installing"), true), [
    ["Downloaded and checked", "done"], ["Waiting for the current sync to finish", "done"], ["Installing…", "now"], ["Restarting", "todo"],
  ]);
  assert.deepEqual(rows(state("installing")), [["Downloaded and checked", "done"], ["Installing…", "now"], ["Restarting", "todo"]]);
  assert.deepEqual(rows(state("restarting")), [["Downloaded and checked", "done"], ["Installing…", "done"], ["Restarting", "now"]]);
  assert.equal(updateSteps(state("restarting"), false)[1].hint, undefined);
  for (const phase of ["idle", "available", "failed", "installed"]) assert.deepEqual(updateSteps(state(phase), true), []);
});

test("having waited is remembered until the next download", () => {
  assert.equal(trackWaited(false, "waiting"), true);
  assert.equal(trackWaited(true, "installing"), true);
  assert.equal(trackWaited(true, "restarting"), true);
  assert.equal(trackWaited(false, "installing"), false);
  for (const phase of ["idle", "available", "downloading", "failed"] as const) assert.equal(trackWaited(true, phase), false);
});

test("the banner offers in available and failed, and is hidden during setup", () => {
  const open = { setup: false, windowOpen: false };
  assert.equal(bannerKind(state("available"), open), "available");
  assert.equal(bannerKind(state("failed"), open), "available");
  assert.equal(bannerKind(state("idle"), open), null);
  for (const phase of ["available", "failed", "downloading", "installed"]) assert.equal(bannerKind(state(phase), { setup: true, windowOpen: false }), null);
});

test("an update that runs with its window closed is named in the banner", () => {
  for (const phase of ["downloading", "waiting", "installing", "restarting"]) {
    assert.equal(bannerKind(state(phase), { setup: false, windowOpen: false }), "updating");
    assert.equal(bannerKind(state(phase), { setup: false, windowOpen: true }), null);
  }
});

test("an installed update that waits for a restart stays in the banner once its window is closed", () => {
  assert.equal(bannerKind(state("installed"), { setup: false, windowOpen: false }), "installed");
  assert.equal(bannerKind(state("installed"), { setup: false, windowOpen: true }), null);
});

test("a manual update only offers the download page", () => {
  assert.deepEqual(mainAction(state("available")), { kind: "update", label: "Update" });
  assert.deepEqual(mainAction(state("failed")), { kind: "update", label: "Try again" });
  assert.deepEqual(mainAction(state("available", { manual: true })), { kind: "page", label: "Open the download page" });
  assert.deepEqual(mainAction(state("failed", { manual: true })), { kind: "page", label: "Open the download page" });
});

test("window headings, and a partial update is never called not installed", () => {
  assert.equal(windowTitle(state("available")), "CloudFerry 1.2.0 is available.");
  for (const phase of ["downloading", "waiting", "installing", "restarting"]) assert.equal(windowTitle(state(phase)), "Updating to CloudFerry 1.2.0");
  assert.equal(windowTitle(state("failed")), "The update was not installed.");
  assert.equal(stillRunningText(state("failed")), "CloudFerry 1.1.0 is still running.");
  assert.equal(windowTitle(state("failed", { partial: true })), "The update is not complete.");
  assert.equal(stillRunningText(state("failed", { partial: true })), null);
  assert.equal(windowTitle(state("installed")), "The update is installed, but CloudFerry could not restart.");
});

test("announcements change per step, not per percent", () => {
  const said = announceText(state("downloading", { done: 1, total: 100 }));
  assert.equal(said, "Downloading…");
  assert.equal(announceText(state("downloading", { done: 99, total: 100 })), said);
  assert.equal(announceText(state("waiting")), "Downloaded and checked. Waiting for the current sync to finish.");
  assert.equal(announceText(state("installing")), "Installing… (your computer may ask for your password)");
  assert.equal(announceText(state("restarting")), "Restarting");
  assert.equal(announceText(state("failed", { error: "You cancelled the password." })), "The update was not installed. You cancelled the password.");
  assert.equal(announceText(state("installed")), "The update is installed, but CloudFerry could not restart. Log out and in again to finish.");
});

test("the window opens and closes by itself only when it has to", () => {
  const move = (a: string | null, b: string, current = "v1.1.0") => windowMove(a === null ? null : state(a, { current }), state(b));
  // The first state the window learns.
  assert.equal(move(null, "downloading"), "open");
  assert.equal(move(null, "installed"), "open");
  assert.equal(move("idle", "installing", ""), "open");
  assert.equal(move(null, "available"), null);
  assert.equal(move(null, "failed"), null);
  // The end of a running update is shown even if the window was closed.
  assert.equal(move("downloading", "failed"), "open");
  assert.equal(move("installing", "installed"), "open");
  // Cancel.
  assert.equal(move("waiting", "available"), "close");
  assert.equal(move("downloading", "available"), "close");
  // Nothing left to show.
  assert.equal(move("available", "idle"), "close");
  // Ordinary steps leave the window as the user had it.
  assert.equal(move("available", "downloading"), null);
  assert.equal(move("downloading", "waiting"), null);
  assert.equal(move("waiting", "installing"), null);
  assert.equal(move("failed", "failed"), null);
});

test("the view update opens nothing in idle, and waits while the copy is not known yet", () => {
  assert.equal(viewUpdate(null), "later");
  assert.equal(viewUpdate(state("idle", { current: "" })), "later");
  assert.equal(viewUpdate(state("idle")), "no");
  for (const phase of ["available", "downloading", "failed", "installed"]) assert.equal(viewUpdate(state(phase)), "open");
});

test("the manual check says what it found, or opens the window", () => {
  assert.deepEqual(checkResult(state("idle")), { kind: "newest", text: "You have the newest version." });
  assert.deepEqual(checkResult(state("available")), { kind: "available", text: "CloudFerry 1.2.0 is available." });
  assert.deepEqual(checkResult(state("failed")), { kind: "available", text: "CloudFerry 1.2.0 is available." });
  for (const phase of ["downloading", "waiting", "installing", "restarting", "installed"]) assert.equal(checkResult(state(phase)), null);
});

test("a build from source is information, not an error", () => {
  assert.equal(checkProblem("This copy was built from source and does not update itself.").kind, "info");
  assert.deepEqual(checkProblem("Could not check for updates. Try again later."), { kind: "error", text: "Could not check for updates. Try again later." });
});

test("the updated toast needs the view, a version and a finished run, and comes once", () => {
  const after = state("idle", { current: "9.9.9", version: "" });
  assert.equal(updatedToast(true, after, null), "CloudFerry was updated to 9.9.9.");
  assert.equal(updatedToast(true, state("idle", { current: "v1.2.0" }), null), "CloudFerry was updated to 1.2.0.");
  assert.equal(updatedToast(false, after, null), null);
  assert.equal(updatedToast(true, null, null), null);
  // Windows: the setup failed, the app came back and still is the old version.
  assert.equal(updatedToast(true, state("failed", { current: "1.1.0" }), null), null);
  assert.equal(updatedToast(true, state("idle", { current: "" }), null), null);
  // The view can come before the state: the version of a running update is still the old one.
  assert.equal(updatedToast(true, state("restarting", { current: "1.0.0" }), null), null);
  // Already shown for this version (a reload of the window); a later update is shown again.
  assert.equal(updatedToast(true, after, "9.9.9"), null);
  assert.equal(updatedToast(true, after, "1.2.0"), "CloudFerry was updated to 9.9.9.");
});

test("an answer of UpdateState that is older than an event is dropped", () => {
  const order = eventOrder();
  const first = order.ask();
  assert.equal(first(), true);
  order.event();
  assert.equal(first(), false);
  assert.equal(order.ask()(), true);
});

test("the view update is kept until the version is known", () => {
  assert.deepEqual(takeView(true, null), { open: false, wanted: true });
  assert.deepEqual(takeView(true, state("idle", { current: "" })), { open: false, wanted: true });
  assert.deepEqual(takeView(true, state("available")), { open: true, wanted: false });
  assert.deepEqual(takeView(true, state("idle")), { open: false, wanted: false });
  assert.deepEqual(takeView(false, state("available")), { open: false, wanted: false });
});

test("a check result belongs to one phase and version", () => {
  const key = resultKey(state("available"));
  assert.equal(resultKey(state("available", { done: 5, checked_at: "x" })), key);
  for (const other of [state("downloading"), state("idle"), state("available", { version: "1.3.0" }), state("available", { current: "1.2.0" })]) {
    assert.notEqual(resultKey(other), key);
  }
  assert.equal(resultKey(null), "");
});
