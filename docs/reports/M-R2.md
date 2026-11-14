# M-R2 Milestone report: v0.2 complete + hardening round

Since M-R1: FT-3 (back from folder mode to whole sync), T-0.6.3 (Flatpak spike: no Flatpak for now), HX-1 (statfs mount check), FS-2 (exact per-file errors), T-0.2.4 (multi-pair: panic isolation, max 2 concurrent syncs), APP-2 (Nautilus opens the app on Conflicts). QA + review: **APPROVE**, no blockers or majors, no tests needed; 3 minors in carry-over. Race detector clean on syncer, daemon, engine, platform. Graph refreshed (code-only): 2400 nodes, 111 communities, no import cycles.

All of v0.2 is done. Built with two developers in parallel (worktrees), merged and checked one by one.

## What works now (new since M-0.4)
- CloudFerry's own rclone config is encrypted, key in your keyring (`cloudferry keyring status`).
- Folder mode: only the changed folder syncs; one blocked folder no longer stops the others; you can go back to "sync everything" (`cloudferry folders disable`, or the app).
- The app can confirm deletes after the delete guard stops a sync.
- Killed CloudFerry no longer leaves rclone running; look-alike (NFC/NFD) names are warned about.
- Sync folders on FUSE/network file systems are refused by two independent checks.
- Nautilus error emblems show exactly the failing files; "Show conflict versions" opens the app on that conflict.
- Several pairs: a crash in one does not stop the others; at most 2 syncs at once.
- RPM spec (3 packages) and install docs.

## How to test on Fedora (test pair and test folder only)
```bash
cd ~/CloudFerry-build && git pull && make build && export PATH="$PATH:$HOME/go/bin" && make app
./bin/cloudferry run
./bin/cloudferry keyring status     # own-config pairs: "encrypted (key in the Secret Service)"
```
Then: the app test (`docs/reports/M-C.md`), folder toggles (`M-FT.md`, now also `folders disable test`), Nautilus (`docs/TESTING-v0.4.md`, needs `sudo dnf install nautilus-python`), and optionally `sudo dnf install rpm-build rpmlint && make rpm`.

## Known issues
- Not yet seen on screen: app panels, Nautilus emblems and menu, the single-instance hand-off.
- Real iCloud not yet tested by Bezon (login/2FA, error texts, listing cost per folder unit).
- While one folder is blocked, the pending count stays up for all folders until the next fully OK sync.

## Questions for Bezon
1. New folders in folder mode: keep "ask first", or auto-switch-on one-sided new folders?
2. Small folders and the delete guard: keep strict, or add a minimum number of deletes?
3. Fast single-file upload (D-041): accept a tiny overwrite risk for speed? Default no.
4. License (needed for the RPM and any public release) and the COPR project name.

## Next
Waiting for your real-iCloud and on-screen test results; fixes come first. Remaining work is mostly what your tests turn up, plus COPR publishing once the license and name are chosen.
