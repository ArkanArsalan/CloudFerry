# M-FT Milestone report: folder toggles (FR-39)

Tasks: T-0.2.10 (spike), T-0.2.11 (units engine), T-0.2.12 + T-0.3.13 (flows, API, CLI), T-0.5.9 (app screen). QA + review: **APPROVE**, no blockers or majors; 5 safety tests added (`internal/engine/units/qa_safety_test.go`). Minors are in the TASKS carry-over.

## What works now
- A pair still syncs everything until you choose folders (nothing changes for existing setups).
- "Choose folders…" (app) or `cloudferry folders enable <pair> [--off A,B]`: checks both sides are identical, then syncs each top-level folder on its own. Files directly in the main folder always sync.
- Switch a folder on: preview, then a fresh first link (nothing deleted, differing files keep both versions).
- Switch a folder off: nothing deleted in iCloud; keep the local copy, or move it to CloudFerry's trash (restorable).
- New folders show as "New: switch on?"; nothing switches on by itself (I1).
- A folder missing on one side stops only that folder ("switch it off or restore it"); nothing is deleted.

## How to test on Fedora (use your test pair and test folder only)
```bash
cd ~/CloudFerry-build && git pull && make build && export PATH="$PATH:$HOME/go/bin" && make app
./bin/cloudferry run                     # terminal 1
./bin/cloudferry folders test            # terminal 2: lists folders, mode "whole"
```
1. In the test folder make two folders with a file each (e.g. `A/a.txt`, `B/b.txt`); wait for the sync.
2. `./bin/cloudferry folders enable test` (or in the app: Folders… → Choose folders… → Yes). Expect: both on, nothing copied.
3. `./bin/cloudferry folders off test B` → B stays on this computer and in iCloud, edits to B no longer sync.
4. `./bin/cloudferry folders on test B` → preview, confirm → B syncs again.
5. Create folder `C` in iCloud's web page → `folders test` shows it as "new"; switch it on.
6. `./bin/cloudferry folders off --remove-local test C` → C gone locally, still in iCloud; `./bin/cloudferry trash list` shows `C/...`.

## Known issues
- No way back from per-folder mode to "sync everything" yet.
- One folder blocked by the delete guard blocks the pair until confirmed or switched off.
- The extra time per folder on real iCloud is not measured yet.

## Questions for Arkan
1. New folders: keep "ask before switching on", or let CloudFerry switch on by itself a new folder that exists on only one side?
2. Small folders and the delete guard: keep strict (2 of 5 deleted asks for confirmation) or add a minimum number of deletes?

## Next (proposal)
Your app test results first. Then: Nautilus integration (v0.4, status emblems + right-click), or packaging (RPM/COPR), or keyring encryption of CloudFerry's own rclone config.
