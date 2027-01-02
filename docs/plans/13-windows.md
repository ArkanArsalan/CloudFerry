# CloudFerry for Windows Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task, with the project's own agents (CLAUDE.md "Dispatch rules"). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** CloudFerry on 64-bit Windows 10 and 11 with one public installer (#13).

**Architecture:** The daemon keeps its seams: `internal/platform/windows` implements `platform.Platform`, and the small `_other.go` fallbacks get real `_windows.go` versions. The tray app starts and watches the daemon. Inno Setup packs app, daemon and rclone. GitHub's Windows machines run the tests.

**Tech Stack:** Go, `golang.org/x/sys/windows` (already in `go.sum`), Wails v3, WebView2, Inno Setup 6, GitHub Actions.

**Spec:** `docs/specs/13-windows.md`

## Global Constraints
- 64-bit Windows 10 (1809+) and 11. No administrator rights anywhere.
- The invariants I1 to I8 hold. No protection may silently do nothing on Windows: where a check is impossible, it refuses.
- Linux behaviour does not change; the Linux checks stay green in every task.
- No new dependency except `golang.org/x/sys` as a direct one. OS code only in `internal/platform/windows` and in `_windows.go` files (D-019).
- Tests use temporary folders and a local folder as the cloud; no real cloud, registry tests only under `HKCU\Software\CloudFerry-test-<random>`, Credential Manager tests only with a random test name that is removed.
- A test may be skipped on Windows only through `testutil.NeedsShell(t)`; never in `internal/journal`, `internal/trash`, `internal/config`, `internal/watcher`, `internal/engine/units`, `test/e2e`.
- Work on `feat/windows`, pushed for the Windows CI. Commits: Conventional Commits, body `Refs #13`.

## Review Focus
1. The user renames or deletes a folder in Explorer while CloudFerry watches it: it works and the change is synced. Pinned in Task 4.
2. A cloud folder called `AppData` or `appdata`, or a file `NTUSER.DAT`: never written to the home folder. Pinned in Task 5.
3. A virus scanner or Word holds a file for a moment while CloudFerry replaces it: a short retry, then a clear error, never a lost file. Pinned in Task 3.
4. A user name with a space, an umlaut or 20 characters: the socket, the password command and the installer work. Pinned in Tasks 3, 6 and 10.
5. Windows shuts down during a sync: the next start recovers without a re-link. Pinned in Task 2.

## Order
Task 1 decides whether the rest goes on. Task 3 follows, then Task 2, whose end-to-end tests need the folders of Task 3. Then 4, 5 and 6 may run at the same time. Then 6b. Task 7 needs 6b; 8 needs 7; 9 needs 7; 10 needs 8 and 9; 11 needs 10.

---

### Task 1: Prove the two risky pieces, and a Windows CI job  `backend`, not small, `effort: high`
**Files:**
- Create: `internal/engine/rclonecmd/proc_windows.go`, `proc_windows_test.go`; `cmd/cloudferry/proc_windows.go`, `proc_windows_test.go`; `docs/spikes/windows.md`
- Modify: `internal/engine/rclonecmd/proc_other.go` and `cmd/cloudferry/proc_other.go` (build tags), `.github/workflows/ci.yml`, `go.mod`

**Interfaces:** the functions of `proc_other.go`, unchanged signatures: `terminate`, `wasSignaled`, `pidAlive`, `pidCmdline`, `startChild`; `tryFlock`, `isLocked`, `pidAlive`, `signalSync`, `ignoreSyncSignal`, `notifySync`.

- [x] Step 1: CI job `windows` on `windows-latest`: Go, rclone `CF_RCLONE_PIN` checked against rclone's `SHA256SUMS`, `go vet ./...`, `go build ./...`, then the packages listed in the job. The list starts with `./internal/engine/rclonecmd` and `./cmd/cloudferry` limited by `-run 'Windows'`, and grows with each task.
- [x] Step 2: failing tests. `TestWindowsGentleStop`: the real rclone runs `bisync` between two temporary folders with `--bwlimit 1M` and a 50 MB file; `terminate` makes it exit by itself within `DefaultStopTimeout` (35 s; rclone gives running transfers 30 s, on Linux too), its `*.lck` file is gone, and the next `bisync --resilient --recover` without `--resync` succeeds with equal folders. `TestWindowsLockTwoProcesses`: a second process gets `tryFlock` = false and `isLocked` = true and can read the PID text; after the first process is killed the lock is free within 2 s. `TestWindowsChildDiesWithParent`: killing the parent ends rclone within 5 s. `TestWindowsNoConsoleWindow`: the started child has no visible window.
- [x] Step 3: implement. `startChild`: `CREATE_NEW_PROCESS_GROUP`, and a job object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`. `terminate`: `GenerateConsoleCtrlEvent(CTRL_BREAK_EVENT, pid)`; it needs a console shared with the child, so a process without one joins the console of a windowless `cmd.exe` (`AllocConsole` leaves a visible window). An error falls back to `Kill`. Lock: `LockFileEx`, one byte at offset 1<<30, exclusive and fail-immediately; `isLocked` tries a shared lock and releases it. `pidAlive`: `OpenProcess` and `WaitForSingleObject(0)`; access denied counts as alive. `pidCmdline`: the program path if it is not rclone, else `ok=false`, so that a live rclone's lock is never removed. "Sync now": event `Local\CloudFerry-sync-<pid>`.
- [x] Step 4: `TestWindowsCaseOnlyNames`: a remote with `a.txt` and `A.txt` (a local folder made case sensitive with `fsutil file setCaseSensitiveInfo`, else a `:memory:`-style remote); record what bisync does and whether the existing duplicate-name signal of `classify.go` catches it.
- [x] Step 5: push, read the run, write `docs/spikes/windows.md`: what was proven with the run's link, what was not. **If the gentle stop or the lock fails: stop and tell Arkan.**

### Task 2: No sync can overlap, and every recovery works  `backend`, not small, `effort: high`
**Files:**
- Create: `internal/journal/lock_windows.go`, `internal/watcher/dev_windows.go`
- Modify: `internal/journal/lock_other.go`, `internal/watcher/dev_other.go` (tags), `internal/trash/trash.go`, `cmd/cloudferry/login_browser.go`, `internal/engine/rclonecmd/args.go`, `test/e2e/*_test.go`, `ci.yml`

**Interfaces:** Consumes Task 3 (`Dirs`, `Replace`, `testutil.NeedsShell`).

- [x] Step 1: tests: the journal's second writer gets `ErrLocked`; a trash move across volumes (`ERROR_NOT_SAME_DEVICE`, injected) copies, compares and removes; `buildEnv` on Windows also keeps `SystemRoot`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `TEMP`, `TMP`, and compares names without regard to capitals (`Path`), still dropping every `RCLONE_*`; stopping a browser sign-in uses the gentle stop of Task 1; `RepairListings` and `ClearStaleLock` work in a folder whose path contains `[` (`filepath.Glob` cannot escape on Windows).
- [x] Step 1b, from the review of Task 1: a hard stop because Ctrl+Break was not possible is logged; `ensureConsole` gives up after 10 s, uses `echo(` and runs in the system folder; the pair lock is unlocked before the file is closed; `pidCmdline` compares with the configured rclone program, not only with the name "rclone"; a test for a child on another console (it must end); the window test's control also proves that it can see a new window; test or correct the comment that the event for an ended group reaches the whole console.
- [x] Step 1c, from Task 3: journal compaction works on Windows, where a file that is open cannot be replaced: the lock must never be free for another writer in between, and a crash at any point leaves the old or the new journal complete. Opening a cloud file again replaces its read-only copy (`cmd/cloudferry/cloudedits.go`, `installCopy`) without losing an edit.
- [x] Step 1d, from the review of Task 3: `TestWindowsMountLookupFailsClosed`; one package comment for `internal/fsutil`.
- [x] Step 2: the end-to-end tests run on Windows: signals through a helper per OS (`stopDaemon`, `killDaemon`), folders through the environment. `TestFaultKillDaemonMidSync` and `TestFaultKillDuringUnitRun` pass unchanged in meaning: no lost file, no re-link.
- [x] Step 3: FAIL, implement, PASS on both systems; CI runs `./internal/journal ./internal/trash ./internal/syncer ./internal/engine/... ./test/e2e`; commit `feat(sync): keep the sync safety rules on windows`.

### Task 3: Folders, paths and file replacement  `backend`, not small
**Files:**
- Create: `internal/platform/windows/{doc,platform_windows,dirs_windows,volume_windows,knownfolders_windows}.go` and tests; `cmd/cloudferry/platform_windows.go`; `internal/fsutil/replace.go`, `replace_windows.go`; `internal/testutil/shell.go`
- Modify: `internal/config/config.go`, `app/internal/bridge/runtime.go`, `internal/archtest/arch_test.go`, every `os.Rename` that replaces a file

**Interfaces:**
```go
func Dirs(getenv func(string) string) (platform.Dirs, error) // package windows
func CheckSyncDir(path string) error
func SamePath(a, b string) bool                              // config: case-insensitive on Windows
func NeedsShell(t testing.TB)                                // testutil: skips on Windows, saying why
func Replace(from, to string) error                          // fsutil: rename; on Windows retries a sharing violation for up to 2 s
```
- [x] Step 1: tests, dirs: `%USERPROFILE%`, `%LOCALAPPDATA%\CloudFerry\{config,state,data,run}`; absolute `XDG_*` win; a relative or missing `LOCALAPPDATA` is an error. The app's copy of the rule gives the same path. A socket path over 107 bytes is refused with a clear text.
- [x] Step 2: tests, config: overlap, "inside CloudFerry's folder", "contains home" and duplicate-local rules ignore capitals on Windows; `C:\`, `\\server\share`, `C:foo` and `\\?\` paths are refused; `~\Documents` works like `~/Documents`.
- [x] Step 3: tests, `CheckSyncDir`: fixed NTFS or ReFS volume passes; removable, network, FAT and a drive root fail; a folder whose path crosses a junction or mounted volume fails; `InnerMounts` finds a junction inside; `MountPoints` failing means every path counts as one.
- [x] Step 4: tests, `Replace`: target held open for 500 ms: succeeds; held for longer: an error, both files unchanged.
- [x] Step 5: FAIL, implement, PASS; archtest gets the Windows rule like the Linux one; commit `feat(daemon): use windows folders and paths`.

### Task 4: Watch folders without blocking Explorer  `backend`, not small, `effort: high`
**Files:** Create `internal/watcher/watch_windows.go`, `watch_windows_test.go`; Modify `internal/watcher/watcher.go` (the fsnotify part behind a small internal interface).

- [x] Step 1: tests on Windows: with a watched tree three folders deep, `os.Rename` and `os.RemoveAll` of a middle folder succeed and events arrive; a buffer overflow gives `OpOverflow`; ignored and skipped folders give no events; `NewShallow` reports only direct entries; events carry the real spelling of names. The existing watcher tests pass on Windows. Known failures with fsnotify: `TestQARemoveThenRecreate`, `TestQAMoveInAndOut` (`Access is denied.`), `TestManyDirectories`; CI then runs the whole package. Two folders whose volume cannot be told are never "the same volume".
- [x] Step 2: implement with one `ReadDirectoryChangesW` on the root with subtree and a 64 KB buffer; short 8.3 names are expanded; commit `feat(watcher): watch a windows folder tree with one handle`.

### Task 5: Home folder rules and names  `backend`, not small, `effort: high`
**Files:** Modify `internal/engine/units/home.go`, `units.go`, `cmd/cloudferry/homemode.go`, `internal/engine/rclonecmd/filters.go`, `classify.go`; Create `internal/engine/units/homerules.go`, `homerules_windows.go`; tests.

**Interfaces:** `units.HomeRefuse func(name, abs string) string` (reason, "" = allowed), set by cmd from the platform; used by the home list, `homeJob`, `autoNewHome` and every run.

- [x] Step 0, from Task 3: `Documents` holds the junctions `My Music`, `My Pictures` and `My Videos`, so the inner-mount rule refuses it. `InnerMounts` leaves out a junction that is both hidden and system **only if** a test with the real rclone 1.75.2 shows that `bisync` and the first link neither enter, copy nor delete such a junction or its target; any other junction still stops the folder. If rclone enters it: ESCALATE. **Done: it does.** See the rulings below. `CheckSyncDir` refuses every folder inside, equal to or containing a OneDrive root, for ordinary pairs too; roots that cannot be read are a refusal. From the review of Task 3: a bus type that is unknown (0) or iSCSI (9) is refused; CloudFerry's own folders are compared by their long names, so that a short 8.3 name in the environment cannot hide an overlap. From Task 2: the remaining unescaped globs use `fsutil.GlobEscape` (`internal/engine/rclonecmd/deleteguard.go`, `newest.go`, `cmd/cloudferry/cloudedits.go`).
- [x] Step 1: tests: refused with a reason: `AppData` in any spelling, hidden or system folders, junctions, folders in a OneDrive root (environment `OneDrive*` and `HKCU\Software\Microsoft\OneDrive\Accounts\*\UserFolder`), OneDrive itself, known folders that Windows keeps elsewhere. A folder that becomes refused after it was switched on stops with that reason and deletes nothing on either side. A cloud folder of a refused name is not switched on.
- [x] Step 2: tests: `NTUSER.DAT*`, `ntuser.ini`, `desktop.ini`, `Thumbs.db`, `~$*` are never uploaded, downloaded or deleted, in any spelling. The filters file on Linux stays byte for byte the same, because a changed file forces a re-link.
- [x] Step 3: FAIL, implement, PASS; commit `feat(sync): protect the windows home folder`.

Rulings after step 0 (2026-12-30; they replace what steps 0 to 2 say differently). Evidence: `internal/engine/rclonecmd/junction_windows_test.go`. rclone 1.75.2 does not see such a junction, but writes a cloud folder of its name through it and deletes that cloud file in the next run.
1. Only hidden and system junctions named `My Music`, `My Pictures` or `My Videos`, directly in the synced folder, may be left out by `InnerMounts`, and only if the filters file of that link already excludes the name. The lines are anchored to the root, match any spelling in capitals, and are written at the first link, only when the folder holds such a junction then. Any other junction, or one that appears later without its line, stops the folder with the reason. The three names are listed as not synced, on both sides, while their lines are in the filters.
2. "Containing a OneDrive root" does not apply to the home folder itself in home mode; its subfolders are judged one by one. Ordinary pairs keep the full rule.
3. A hidden or system file directly in the home folder that no name filter covers stops the run of the files in the home folder (not the other folders), and the reason names the file. Nothing is deleted on either side.

Rulings after the review of Task 5 (2026-12-30; they replace ruling 1 and the list of OneDrive folders above).
4. Windows translates the names of these junctions, so no fixed names: a hidden and system junction directly in the synced folder is left out if its target is the user's own Music, Pictures or Videos folder. The filters carry the names found at the first link. Any other junction still stops the folder.
5. Every folder that a cloud program has registered with Windows is refused (`SyncRootManager`, `SyncEngines`), and also `iCloudDrive` in the home folder and Dropbox's folders. A list that exists but cannot be read is a refusal.

### Task 5b: Names that differ only in capitals, and held files  `backend`, not small, after 5, `effort: max`
**Files:** Modify `internal/engine/rclonecmd/{runner,link,classify}.go`, `internal/engine/units/*.go`, `cmd/cloudferry/app.go`; tests with the real rclone.

- [x] Step 3: tests: folder names that differ only in capitals are one folder on Windows; two cloud items that differ only in capitals stop the folder with the FR-46 (d) text before bisync starts. bisync alone replaces the local file first (`docs/spikes/windows.md`), so on Windows the cloud is listed for such names before every bisync, first link and re-link, for every cloud; a listing that fails stops the run as a network error. The existing signal is no longer dropped for iCloud and OneDrive on Windows (`duplicatePlace`). Test with the real rclone that a re-link in this state changes neither cloud file; a file open without sharing gives a retry, not a stop.
- [x] Step 4, from the probes of Task 5 (`git show bf7256e`):
  1. The same listing stops the folder if a cloud path would lead into a left-out junction in another way, for example through its short name `MYMUSI~1`.
  2. An item whose spelling differs only in capitals between this PC and the cloud gave `NeedsRelink` and `DeleteGuard` and never healed. It stops before bisync with a message that names both spellings and says that giving both the same spelling continues the sync. Test that this heals, without a lost or doubled file, for a file and for a folder, in a small folder and in one with 100 files.
  3. A file held open without sharing gave `NeedsRepair` and then `NotLinked`. Through the daemon's own path (`RepairListings`) it must end as a retry that heals when the file is closed. If it cannot: ESCALATE.
- [x] Step 5: FAIL, implement, PASS; commit `feat(sync): stop on names that differ only in capitals on windows`.

### Task 6: Credential Manager, notifications, start at login  `backend`, not small
**Files:** Create `internal/platform/windows/{secrets,notify,service}_windows.go` and tests; Modify `cmd/cloudferry/cmd_service.go`, `cmd_trash.go`, `keyring.go` (texts), `cmd_run.go` (stop event).

**Interfaces:** `platform.Secrets`, `Notifier`, `ServiceManager` for Windows; new command `cloudferry service stop` (Windows only): sets the event `Local\CloudFerry-stop-<pid>` and waits up to 60 s; exit 0 when no daemon runs.

- [x] Step 1: secrets: generic credential `CloudFerry/<name>`; not found is `ErrSecretNotFound`; no session is `ErrSecretsUnavailable`; a value over 2560 bytes is an error. `PasswordCommand` works from a program path with a space and an umlaut, tested with the real rclone.
- [x] Step 2: notifications with `Shell_NotifyIconW`, texts cut to Windows' limits at a whole character; no desktop is an error within 5 s.
- [x] Step 3: `Run` value `CloudFerry` = `"<dir>\cloudferry-app.exe" --background`; `StartupApproved\Run` off counts as off; `SetEnabled(true)` clears it; `Refresh` never turns it on; a foreign value of the same name is left alone; a copy that does not run from the installed folder never writes.
- [x] Step 3b: the text of `platform.ErrUnsupported` no longer says that only Linux is supported. `loginEnv` (`cmd/cloudferry/cmd_login.go`) keeps the same Windows variables as `buildEnv`, else rclone may have no network at sign-in. The daemon's own stop limit is longer than rclone's 31 s.
- [x] Step 4: the stop event ends the daemon as SIGTERM does on Linux: the running rclone stops gently first. When Windows shuts down or the user signs out there may be only seconds: rclone is ended, and the next start recovers without a re-link.
- [x] Step 5: FAIL, implement, PASS; commit `feat(daemon): add windows sign-in storage, notifications and start at login`.

### Task 6b: The daemon's own tests on Windows  `backend`, not small, after 4, 5b and 6
**Files:** Modify `cmd/cloudferry/*_test.go`, `ci.yml`; product code only where a test finds a bug.

- [x] Step 1: CI runs the whole package `./cmd/cloudferry` on Windows, split into parts that run at the same time. Fake rclone and secret programs are the test binary itself (`testutil.SelfAs`), not shell scripts; `testutil.NeedsShell` only where nothing else is possible, each case named in the report.
- [x] Step 2: every failure is fixed in the product if the product is wrong, else in the test without proving less. From the review of Task 2: in `installCopy` a copy that cannot be read is an error and not "changed"; the copy without a record must still be read-only after its hash is taken; `TestWindowsConsoleWaitEnds` accepts a range of seconds; a killed rclone shows as interrupted on Windows too, or the report says why not. From Tasks 4 and 6: the comment in `watch_windows_test.go` says what the test really reaches; Linux words in `cmd_service_test.go`, `keyring_test.go` and `missingkey_pass_test.go`; the flaky "text file busy" of `TestCloudDeleteNeedsTheRealRemoteType` and the flaky `TestDuplicateNamesBlocksAWholePair`. From Task 7: a daemon that finds another one holding the daemon lock ends at once, before it takes a pair lock (on Windows; exit code not 0, one clear message). Commit `test(daemon): run the daemon tests on windows`.

### Task 7: The app on Windows  `backend`, not small
**Files:** Create `app/os_windows.go`, `app/os_linux.go`, `app/internal/bridge/open_windows.go`, `ensure_windows.go`, `app/build/windows/*` (icon, manifest); Modify `app/main.go`, `app/update.go`, `Makefile`, `ci.yml`.

**Interfaces:** Produces the bridge method `Platform() string` ("linux", "windows") and `EnsureDaemon` for Windows: starts `cloudferry.exe run` with `CREATE_NO_WINDOW`, so that it owns a console rclone can share, again after an unexpected end, at most 3 times in 10 minutes, never while an update installs.

From Task 6: a daemon that ended with exit code 0 was stopped on purpose (`cloudferry service stop`) and is not started again by the app until the app itself is started again.

- [x] Step 1: tests with fakes for the start limit, for open (`ShellExecuteW`; only existing local paths and `https://`), and for the app leaving the daemon running on Quit.
- [x] Step 2: `make app-windows` builds `cloudferry-app.exe` without a console window, with icon, version and a manifest (per-monitor DPI, long paths, `asInvoker`).
- [x] Step 3: CI builds the app, runs its tests, starts it with `--background` next to a daemon with separate folders, and checks that both still run after 20 s. Commit `feat(ui): run the app on windows`.

### Task 8: Windows words in the app  `frontend`, not small
**Files:** Create `app/frontend/src/platform.ts` and test; Modify the screens that name the keyring, log out, `~/` or `systemctl` (`App.tsx`, `Settings.tsx`, `view.ts`, `HomeFolders.tsx`, `FolderRows.tsx`, `mock.ts`).

- [x] Step 1: tests for each text on both systems; on Linux every text stays the same. Paths show with `\` on Windows.
- [x] Step 2: a refused home folder shows its reason in the row; mock scenes for OneDrive-managed folders and for Windows; checked in light and dark. Commit `feat(ui): use windows words on windows`.

### Task 9: Right-click menu  `backend`, not small
**Files:** Create `internal/platform/windows/explorer_windows.go` and test, `app/action.go` and test; Modify `cmd/cloudferry/cmd_integration.go`, `cmd_run.go`, `app/main.go`.

**Interfaces:** `cloudferry-app.exe --action sync|conflicts|web|pause --path <abs>`: handed to the running app, no window except for `conflicts`; a path outside every synced folder does nothing.

- [x] Step 1: tests: exact registry keys under `HKCU\Software\Classes\{*,Directory,Directory\Background}\shell\CloudFerry` for given folders, an `AppliesTo` condition that matches only paths inside them, quotes and `%` in paths escaped; rewritten when folders change; foreign keys never touched; removed completely by `integration uninstall`.
- [x] Step 2: FAIL, implement, PASS; commit `feat(ui): add cloudferry to the explorer menu`.

### Task 10: Installer and updates  `backend`, not small, `effort: high`
**Files:** Create `packaging/windows/cloudferry.iss`, `packaging/windows/build.ps1`, `app/internal/update/apply_windows.go` and tests; Modify `packaging/fetch-rclone.sh`, `app/internal/update/{install,release,updater}.go`, `.github/workflows/release.yml`.

- [x] Step 1: updater tests: kind `inno` for `%LOCALAPPDATA%\Programs\CloudFerry\cloudferry-app.exe`; release file `CloudFerry-Setup-*.exe`; checksum again right before the start; argv `/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /UPDATE=1`; the app quits only after the installer has started; the expected version is stored first and compared at the next start; a mismatch shows "The new version was not installed."; the download is removed at the next start.
- [x] Step 2: installer: per user, x64, fixed `AppId`, app mutex, `cloudferry service stop` before copying (failure aborts before any file is replaced), WebView2 only if missing, start-at-login on for a new install (through `cloudferry service install`, because an earlier `service uninstall` leaves "off" saved) and untouched by an update, app started afterwards also when an update fails. Uninstaller as in the spec. The installer offers no other folder, because `Managed()` compares with the fixed one; the uninstaller calls `service stop` and `service uninstall` before it deletes files. The daemon is never killed, because the app would start it again. `restart()` in `app/internal/update` uses systemctl, and `relaunchApp` may meet the app's own single-instance lock: both need a Windows way.
- [x] Step 3: `release.yml`: `build-windows` and `test-windows` on `windows-latest`: install, versions, daemon, update over a running copy, uninstall, user file still there, from a profile path with a space; `publish` needs them and adds the file to the one `SHA256SUMS`. The Linux jobs stay the same.
- [x] Step 4: FAIL, implement, PASS; commit `feat(packaging): add the windows installer`.

### Task 11: Documents and report  tech lead
- [x] README (download, publisher warning, what differs, privacy, uninstall), CONTRIBUTING, `docs/ARCHITECTURE.md`, `docs/RELEASE.md`, `docs/reports/M-1.2.md` with test steps for a PC with folders that can be lost.
- [ ] All Linux checks and the full Windows job green on the final commit; whole-branch review; land on `dev` only after v1.1.0 is released.
