# CloudFerry: Tasks

**Current gate: v0.4 Nautilus milestone complete (`docs/reports/M-0.4.md`). Bezon: "continue this app" (2026-11-14): Planner started T-0.3.10 (keyring encryption of the own rclone config). Still open for Bezon: on-screen Nautilus check, app and folder-toggle tests on real iCloud, the two FR-39 questions.**

### Fast path to the desktop app (D-037)

| Step | Task | Covers | Status |
|---|---|---|---|
| A1 | Seams: Engine, Provider, Platform interfaces; syncer and cmd use them; import-rule test | T-0.2.1, T-0.2.2, T-0.2.3, T-0.2.9 | done |
| A2 | Trash: index, `cloudferry trash list/restore/empty`, retention purge via `TrashExpired` | T-0.2.5 | done |
| B1 | IPC: `docs/API.md`, unix-socket HTTP server in the daemon (status, pairs, sync now, pause/resume), single instance | T-0.3.1, T-0.3.2, T-0.3.6 | done |
| B2 | Event stream, live progress, history store (SQLite), conflict registry | T-0.3.3, T-0.3.5, T-0.3.11, T-0.3.12 | done |
| B3 | CLI on the API; desktop notifications; auth-expiry detection | T-0.3.7, T-0.3.8, T-0.3.9 | done (merged with B4) |
| B4 | iCloud login spike + `cloudferry login` with CloudFerry-owned rclone config | T-0.3.14, T-0.3.15, T-0.3.10 | done in B3 (own config not encrypted yet: T-0.3.10 open; real-account login protocol UNVERIFIED) |
| M-B | done (APPROVE; follow-ups fixed: login password off argv, pause clears confirm, async history writes, stale-lock test race). Short QA pass over A + B. Include: `TestClearStaleLock` live-bisync case seen flaky once under full-suite load (sh exec race on /proc cmdline); Pair.Conflicts holds original paths while API.md example shows a copy name | | todo |
| C1 | Wails spike + app scaffold talking to the API (Wails v3.1.0, purego build, tray included) | T-0.5.1, T-0.5.2 | done (visual check by Bezon pending) |
| C2 | Tray, status, activity feed, pause/resume, sync now | T-0.5.3, T-0.5.4, T-0.5.6 | done in C1 |
| C3a | Conflict resolver (API + app), settings view (read-only + open config), open folder / open in iCloud | T-0.5.5, part of T-0.5.6 | done |
| C3b | Onboarding in the app: Connect iCloud (form: Apple ID, password, 2FA through the API) and first link with preview through the API; re-login from the expiry notification. Webview cookie sign-in stays a later option (UNVERIFIED with rclone) | T-0.5.7, T-0.5.8, FR-40 | done |
| M-C | Short QA pass over C; app runs | | done (APPROVE) |

Deferred until the app runs: folder toggles (T-0.2.10–12, T-0.3.13, T-0.5.9), changed-paths (T-0.2.6–7), fault injection (T-0.2.8), multi-pair supervision polish (T-0.2.4), Nautilus (v0.4), packaging (v0.6).

Status values: `todo` / `in-progress` / `done`. Each task is at most about half a day. Each task goes through developer → Planner verification → commit → Task report (`docs/reports/<task-id>.md`). One qa-reviewer pass per milestone, after its last task (D-032). Spikes produce a note in `docs/spikes/` and are checked by the Planner.

## Phase 0–1: Setup and PRD

| ID | Task | Status |
|---|---|---|
| P-0 | Subagent files in `.claude/agents/`, `CLAUDE.md` | done |
| P-1 | Environment check, PRD, TASKS, DECISIONS, CHANGELOG | done |
| P-1a | Stakeholder approves PRD | done |
| P-1b | `docs/ARCHITECTURE.md`; FR-38, FR-39 added; repo connected to GitHub | done |

## v0.1 Core daemon

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.1.1 | Repo scaffold: `go.mod`, package dirs, `.gitignore`, Makefile (`build`, `test`, `lint`), README stub | — | done |
| T-0.1.2 | **Spike:** real rclone 1.75.2 bisync against two local dirs with a private config. Pin down: first-run/resync behaviour, conflict naming, `--max-delete` semantics, `--backup-dir1`, `--check-access` marker, exit codes, JSON log shape, recovery after kill. Output `docs/spikes/bisync.md` | 4, 7–11 | done |
| T-0.1.3 | Config: TOML load, validation, defaults. Directories and mount-point detection are supplied by `platform/linux` (XDG resolution lives there, D-018) | 1 | done |
| T-0.1.4 | Journal: append, batched fsync, replay, torn-tail handling, acknowledge-by-sync-start, compaction | 3 | done |
| T-0.1.5 | Watcher: recursive fsnotify, new/renamed directories, overflow signal, ignore rules | 2, 12 | done |
| T-0.1.6 | rclone runner (`engine/rclonecmd`): build bisync args, run without shell, cancel, classify result from exit code + JSON log; fake rclone binary for tests | 4, 7, 8, 9a | done |
| T-0.1.7 | Syncer: pair state machine, debounce + max wait, single-flight, poll timer, startup sync, journal acknowledgement | 4, 5, 6 | done |
| T-0.1.8 | Safe first link (library in `engine/rclonecmd`): create the dedicated cloud folder, marker, preview of differences, rename differing local copies, resync path2 with trash, one retry (D-025). The `cloudferry link` command itself is wired in T-0.1.10 | 8, 10, 38 | done |
| T-0.1.9 | Reliability: backoff, offline detection, crash/stale-lock recovery, clean shutdown | 11 | done |
| T-0.1.10 | CLI: `run`, `sync`, `status` (status from a state file until v0.3), cross-process pair lock | 14 | done |
| T-0.1.11 | systemd user unit, `cloudferry service install/uninstall/status` | 15 | done |
| T-0.1.12 | End-to-end suite in `test/e2e/` (D-033): real rclone + local-dir remote covering UC-1…UC-5, UC-7; README quickstart | 1–12 | done |
| M-0.1 | Milestone QA+review pass (D-032), milestone report, graphify, stakeholder real-iCloud test on a test folder | | done (stakeholder real-iCloud test still open; graphify not installed) |

### Carry-over notes from reviews (include in the brief of the named task)

| From | Carry to | Note |
|---|---|---|
| T-0.1.1 review, Later-1 | T-0.1.8 or T-0.1.10, whichever is first | Replace `parseNoArgs` in `cmd/cloudferry/main.go` with a `parseArgs(fs, name, synopsis, args, nargs, stdout, stderr)` helper so commands can define flags; help prints synopsis + flag defaults to stdout. Nested commands (`service …`) get a second dispatcher with the same rules. |
| T-0.1.1 review, Later-2 (data safety) | T-0.1.8, T-0.1.10 | Go's flag parsing stops at the first positional argument, so `link A B --dry-run` would treat `--dry-run` as an argument. Commands must check the exact argument count and reject any positional argument starting with `-` ("flags must come before arguments"). Add a test for exactly this. |
| T-0.1.3 QA (data safety, major if missed) | T-0.1.8, T-0.1.10 | Config validation is purely syntactic and does not resolve symlinks. Before the first sync and at every daemon start, `link`/`run` must `EvalSymlinks` each pair's local path and re-run on the resolved path: not Home or an ancestor of it, not overlapping CloudFerry's dirs, not a mount point, not overlapping any other pair's resolved path. Also check the directory exists. |
| T-0.1.3 QA | T-0.1.10 | Wiring: convert `platform.Dirs` to `config.Dirs` in cmd and pass the Linux mount check; `Parse` refuses an incomplete `Env`. The runtime fallback dir `State/run` must be created 0700 by whoever uses it. |
| T-0.1.3 review C1 | T-0.1.5 | Watcher matches each ignore pattern against **every path element** of an event path (anything under an ignored directory is ignored, and an ignored directory is not watched). Use `path.Match`, never `filepath.Match`. |
| T-0.1.3 review C2 | T-0.1.6 | Runner turns each ignore pattern `p` into two filter lines `- p` and `- p/**`, written to a deterministic `--filters-file`. Verify `[!x]`, `?` and escaping mean the same in rclone as in `path.Match` (reject `[!` in config if not). Always pass `remote:path` as one argument. `--workdir` under `Dirs.State/engine`, `--backup-dir1` under `Dirs.Data/trash`, taken from `cfg.Dirs`. Resolve `rclone_path` once to an absolute path; reject relative paths such as `./rclone`. |
| T-0.1.3 review C3, C4 | T-0.1.8, T-0.1.10 | Re-run the exported local-path check on the `EvalSymlinks` result at link time and every daemon start (mounts can appear later). Ask rclone for its effective config path (`rclone config file`) and reject a local folder that contains it. Two remote names pointing at the same account cannot be detected: document. |
| T-0.1.3 re-review b1 (data safety, major for those tasks) | T-0.1.5, T-0.1.6, T-0.1.8, T-0.1.10 | A mount point INSIDE the sync folder is not detected by config. If that inner mount drops, its files look deleted and bisync could delete them in the cloud. Watcher must not cross mount points; runner passes `--one-file-system` and the spike/tests verify bisync honours it; the runtime check rejects any mount point strictly inside a pair's local folder. |
| T-0.1.3 re-review b2–b5 | T-0.1.8 | Mount check hardening: with stacked mounts at one point, reject if ANY entry there is a rejected filesystem (do not rely on table order); decide fail-closed when no mount contains the path; keep "resolve path before reading mountinfo" (automount) with a comment and test; `link` warns for tmpfs/ramfs; mount-point error suggests "use a folder inside it, e.g. <mp>/Sync". |
| T-0.1.3 re-review b6 | T-0.1.10 | `CheckLocal` compares against `cfg.Pairs[].Local` as given: the runtime re-check must pass a cfg whose Local paths are symlink-resolved too. |
| T-0.1.3 re-review b8 | next task touching config | Merge the six test files in `internal/config` into one or two; remove the `pathMatch` → `pathMatchImpl` indirection; turn log-only checks into assertions or delete them. |
| T-0.1.2 spike + review | T-0.1.5 | Add `*.partial` to the built-in ignore list (config). Watcher never follows symlinks and never crosses mount points. |
| T-0.1.2 spike + review | T-0.1.6 | Implement D-024 exactly: fixed argument list with a golden test; scrubbed environment (no inherited `RCLONE_*`); forbidden-flag test; outcome classification from log text + exit code (table in `docs/spikes/bisync.md` §3); log parser tolerates non-JSON lines, strips ANSI codes, has no 64 KiB line limit, and always drains stderr; trash run dir via exclusive mkdir, symlink-resolved, no overlap with local; `--workdir` kept short (state file names contain both paths: reject at link if too long); per-run mount scan blocks the pair if any mount is inside local; classify trash-disk-full, file-changed-during-transfer, dir-replaced-by-file; skipped symlinks/special files surfaced. |
| T-0.1.2 spike + review | T-0.1.8 | Implement D-025 (check + rename + resync path2 + one retry with a new trash dir; marker copied with mtime preserved; `--download` when no common hash; rename target free on both sides; `rclone check` output parsed, any other ERROR aborts). Re-link shows files that will come back. Never recreate a missing marker automatically. User-confirmed one-time `--force` run for a delete-guard trip (D-027). |
| T-0.1.2 spike + review | T-0.1.9 | Implement D-026 (listing restore, version-gated, max 3, with an end-to-end test of partly-done runs: overwrite, delete, conflict rename, then repair) and lock hygiene per D-024(6). Shutdown per D-028. |
| T-0.1.2 spike + review | T-0.1.11 | systemd unit `TimeoutStopSec=45`. |
| T-0.1.2 review B3, B4, B6 | M-0.1 stakeholder test on a real iCloud **test** folder | Does iCloud give hashes to `rclone check`? Modtime precision (link a folder with files copied from iCloud). Is a same-size different-content file detected? Behaviour when the remote listing is partial. |
| T-0.1.4 review b1 | T-0.1.5 | Watcher and journal: append EVERY event (never skip because an identical entry is pending; coalescing keeps I6 safe). Do not call `Append` from the fsnotify read loop: drain into a channel and append from another goroutine (each Append waits for an fsync, about 1–10 ms on a real disk). On `ErrPathEncoding` (file name not valid UTF-8) append an `OpOverflow` entry instead. |
| T-0.1.5 qa-review | T-0.1.7 (do first, small) | Watcher hardening: an unreadable directory during the initial walk must be skipped and reported (Skipped/Unreadable list + one OpOverflow), not fatal; after a Remove/Rename event, Lstat the path and re-scan if a directory exists there and is not watched; log the error text in `handleError` and `scanFailed`. Consumers: OpOverflow means full sync; debounce bursts; do not rely on `IsDir` for removes (duplicates occur); surface `Skipped()`. |
| T-0.1.2 spike | T-0.1.6 | Verify that the built-in ignore pattern `.cloudferry-*` in the filters file does not hide the access-check marker `.cloudferry-marker` from `--check-access`; if it does, rename one of them. |
| T-0.1.6 qa-review | T-0.1.7 | Syncer and runner: keep its own "linked" flag (a never-linked pair comes back as `NeedsRelink` or `NotLinked`); retry automatically only `Retryable`, `Offline`, `LockHeld`; never retry `DeleteGuard`, `AccessCheckFailed`, `NeedsRelink`, `NotLinked` (pair blocked); `NeedsRepair` goes to the D-026 repair (T-0.1.9); production must set `Runner.InnerMounts` (nil skips the check) and an absolute `RcloneConfig`; `ErrInnerMount` blocks the pair. |
| T-0.1.6 qa-review | T-0.1.8 | The link command needs its own invocation path (the runner's `Request` cannot express `--resync` by design); model it on the `link()` helper in `real_test.go`. Docs: in ignore patterns, "not x" is `[^x]`, not `[!x]` (same in rclone and Go). |
| T-0.1.6 qa-review | T-0.1.9 | A `DeleteGuard` result should carry what would be deleted (from the log) for `status` and later the UI. Offline/auth log patterns are unverified until the milestone test on a real account. |
| T-0.1.6 qa-review | T-0.2.3 (Windows port) | `buildEnv` must also pass SystemRoot, APPDATA, USERPROFILE on Windows; the runner has no graceful stop there. |
| T-0.1.8 qa-review | T-0.1.10 | `cloudferry link`: show the preview (uploads, downloads, files kept twice with their new names, whether the cloud folder will be created, the size-only warning) and ask for confirmation; on a failed apply show `Result.LocalRenamed` and say that running link again is safe (the renamed files then appear as local-only). |
| T-0.1.8 qa-review | M-0.1 real-iCloud test | First link on a small test folder: does iCloud give a common hash (watch for the size-only warning; `--download` reads every file, so keep the test folder small)? A cloud name differing only in letter case from a local name; a file edited while linking; running preview twice. |
| T-0.1.8 qa-review | later (minor) | Rename planning does not see a cloud DIRECTORY with the candidate name, nor case-only differences; no loss (cloud wins, local copy in trash). A file name containing ": file not in " could hide one error line from `checkErrors`; exit code and `!` lines are the backstop. |
| T-0.1.10 qa-review | T-0.1.9 | Daemon does not reload config or notice a later `link` without a restart (document; reload is v0.3). When a pair's watcher dies, consider restarting it once the folder is back. |
| T-0.1.10 qa-review | T-0.3.2 (IPC) | Replace the PID-file + SIGUSR1 mechanism with the socket API (no PID reuse risk). |
| M-0.1 review | T-0.2.8 | Fault injection: real rclone lock-file format fixture; the Fatal-retry policy (D-034); journal failed state end to end. |
| M-0.1 review | T-0.2.4 | Re-resolve each pair's local folder before every run (today it is resolved once at start; a later symlink swap is caught only by the marker). Restart a pair's watcher when its folder comes back. |
| M-0.1 review | v0.2 housekeeping | Merge the test files in cmd/cloudferry (8) and internal/config (5) into one or two per package (carried from T-0.1.1 Later-3 and T-0.1.3 b8). `service install` has no `--config`: the service always uses the default config file. |
| T-0.1.7 qa-review | T-0.1.8 | The syncer only reads `Config.Linked`: after a successful link, build a new Syncer (or add `SetLinked`); never mutate the config of a running one. |
| T-0.1.7 qa-review | T-0.1.9 | An engine error other than `ErrInnerMount` (e.g. rclone binary missing) goes to automatic backoff forever: classify permanent errors as blocked. Add a test that a failed Ack leaves entries pending and only sets Reason. |
| T-0.1.7 qa-review | T-0.1.10 | `ConfirmDeletes` is only meaningful together with `SyncNow`, from the delete-guard prompt. Show `watcher.Unreadable()`, `Skipped()` and `LastError()` in `status`. |
| T-0.1.4 review b2 | T-0.1.7 | Syncer and journal: take `m := Mark()` before starting rclone; `Ack(m)` only after success, with that same `m`; never re-read Mark at the end; no Ack on failure; an `OpOverflow` entry pending means a full sync; pending entries can disappear without an Ack (coalescing), so key any status on path, never on seq. |
| T-0.1.4 review b3 | T-0.1.9 | A journal in the failed state stays failed for that handle: surface it as a pair error and recover by Close + Open. Document recovery from `ErrSeqExhausted` (delete the journal file, full sync). |
| T-0.1.4 review b5 | T-0.3.4 (per-file status), T-0.2.7 | Do not call `Pending()` per status query (it copies every entry). Add `IsPending(path)` or a path-set snapshot, and `Snapshot() (mark, pending)` read atomically. |
| T-0.1.4 review b6 | T-0.2.3 (Windows port) | Journal on Windows: no lock (needs `LockFileEx`), compaction's rename over an open file fails (close first or `ReplaceFile`), directory fsync is a no-op. |
| T-0.1.3 review C5 | T-0.2.5 | Trash purge uses only `Pair.TrashExpired`; test that "forever" never purges and nothing outside the trash dir is touched. |
| T-0.1.3 review | T-0.2.3 (macOS/Windows ports) | Local path overlap is case-sensitive (right for Linux; APFS and NTFS are not). Windows drive roots are not caught by the root check. NFC/NFD forms of a remote name are not detected as equal. |
| T-0.1.1 review, Later-3 | first new-command task | Merge the four test files in `cmd/cloudferry/` into one (one stream/exit-code table, the exact-stderr table, `TestVersionOverride`); make "no output on either stream" a per-row flag. |
| T-0.1.1 review, Later-4 | T-0.1.3 (housekeeping) | Add `/cmd/cloudferry/cloudferry` to `.gitignore`. |
| T-0.1.1 review, Later-6 | T-0.1.10 | For machine-readable output (`status`), a failed write to stdout must give a non-zero exit code. |
| T-0.1.1 review, #14, #16 | T-0.2.3 | Makefile `cross` target (darwin/windows vet); `*_linux.go` / build tags in `platform/linux`, untagged doc.go, `platform_linux.go` + `platform_other.go` in cmd. |
| T-0.1.1 review, Later-5c | T-0.2.9 | Reconcile ARCHITECTURE §2 diagram (Syncer → Platform, History) with the §2 table and `syncer/doc.go`. |
| T-0.1.1 review, #8 | T-0.3.1 | Reword `internal/ipc/doc.go`: "talks to the core only through its exported APIs". |
| T-0.2.11 | later | One guard-blocked folder unit makes the whole pair blocked until confirmed or that folder is switched off (switch-off now unblocks without force). |
| T-0.2.12 | T-0.5.9 | `folders enable` has no way back to whole mode (app and CLI now confirm, CO-1). Preview of a cloud-only folder creates the empty local folder. `List` fails when the cloud cannot be listed (no local-only view). Pairs named `enable`/`on`/`off` cannot be listed from the CLI. A folder removed with remove_local is purged with the trash after the retention period: say so in the app. |
| M-FT QA | later | (3) An abandoned switch-on preview leaves an empty local folder and markers (harmless). (1, 2 fixed in CO-1.) |
| T-0.3.4 | v0.4 / later | Per-file `error` state parses `<path>: ` from rclone messages: check against a real bisync error log; better to keep the JSON log `object` field in engine.Result. |
| M-0.4 QA | later | Optional app `--view conflicts` flag for the Nautilus item (needs Wails second-instance hand-off). (Cache cap, try/except fixed in CO-1; Wrap seeding is correct as is.) |
| T-0.2.8 | later | (1) Killed daemon orphans its rclone child → 30 s LockHeld wait after restart: set Pdeathsig on the child (Linux) or wait for the old run. (2) NFC/NFD same-name files side by side locally: one never syncs and sides never converge; detect and warn (or rename to a free name) — important with Apple clients. |

## v0.2 Foundation

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.2.1 | `Engine` interface, result types, fake engine, contract tests; rclone runner behind it | 17 | done in A1 |
| T-0.2.2 | `Provider` interface + registry; generic rclone provider; iCloud provider on top | 16 | done in A1 |
| T-0.2.3 | `Platform` interfaces; Linux implementation; stubs so darwin/windows build | 18 | done in A1 |
| T-0.2.4 | Multi-pair: per-pair syncer supervision, overlap validation, per-pair state | 1 | todo |
| T-0.2.5 | Trash: index, `trash list/restore/empty`, retention purge | 9 | done in A2 |
| T-0.2.6 | **Spike:** changed-paths sync without breaking bisync state. Output `docs/spikes/changed-paths.md` with a go/no-go | 13 | done (D-041) |
| T-0.2.7 | Changed-paths sync per spike outcome (or re-scope with stakeholder) | 13 | done (re-scoped, D-041) |
| T-0.2.8 | Fault-injection tests: kill mid-sync, torn journal, rclone failure matrix, case/unicode collisions | 3, 7, 11 | done |
| T-0.2.9 | Import-rule test enforcing package boundaries | 16–18 | done in A1 |
| T-0.2.10 | **Spike:** folder toggles as per-folder sync units vs filter file, on real rclone with local dirs. Output `docs/spikes/folder-toggles.md` | 39 | done |
| T-0.2.11 | Sync units: per-folder bisync state, root-files unit, selection in pair state | 39 | done |
| T-0.2.12 | Toggle on/off flows (first link per folder, keep/remove local copy), new-folder rules, `cloudferry folders` CLI | 39 | done (with T-0.3.13) |
| M-0.2 | Milestone report | | todo |

## v0.3 Daemon API

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.3.1 | API contract: `docs/API.md`, request/response types, contract test harness | 19 | done in B1 |
| T-0.3.2 | IPC server on unix socket: status, pairs, sync now; single-instance guard | 19 | done in B1 |
| T-0.3.3 | Event stream | 19, 20 | done in B2 |
| T-0.3.4 | Status store: per-file state, folder roll-up, single + batch lookup | 20 | done |
| T-0.3.5 | Conflict registry: detect from results, list/resolve endpoints | 7, 19 | done in B2 |
| T-0.3.6 | Pause/resume, persisted | 24 | done in B1 |
| T-0.3.7 | CLI as IPC client: `status`, `sync`, `pause`, `resume`, `conflicts`, `trash` | 14 | done in B3 |
| T-0.3.8 | Notifications over D-Bus, rate limiting | 21 | done in B3 |
| T-0.3.9 | Auth: error classification, auth-required state, session age, expiry warning, `auth status` | 22 | done in B3 |
| T-0.3.10 | Credential storage: Secret Service, optional rclone config encryption | 23 | done |
| T-0.3.13 | Folder endpoints: list folders with on/off, toggle | 39 | done in T-0.2.12 |
| T-0.3.14 | **Spike:** creating an `iclouddrive` remote non-interactively (Apple ID, password, 2FA code, or cookies + trust token) in a CloudFerry-owned rclone config; what Apple's current login requires. Output `docs/spikes/icloud-login.md` | 40 | done in B3/B4 |
| T-0.3.15 | `cloudferry login [provider]`: create/refresh the remote in CloudFerry's own encrypted rclone config (key in libsecret); config default switches to the own config, existing remote stays an advanced option | 23, 40 | done in B3/B4 |
| T-0.3.11 | Live transfer progress: parse rclone stats, emit on the event stream (not stored) | 37 | done in B2 |
| T-0.3.12 | History store: SQLite schema, record results, history endpoint (paging, filter, search), retention prune, corrupt-file recovery | 37 | done in B2 |
| M-0.3 | Milestone report | | todo |

## v0.4 Nautilus integration

Prerequisite: `sudo dnf install nautilus-python`.

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.4.1 | **Spike:** emblems, status column and live refresh on Nautilus 51.1 (stakeholder looks at the result on screen) | 25 | moved to the M-0.4 stakeholder check (nautilus-python not installed here) |
| T-0.4.2 | Extension skeleton: non-blocking IPC client, status cache, event subscription | 25 | done (on-screen check by Bezon pending) |
| T-0.4.3 | Status emblems + icon set + live refresh | 25 | done (on-screen check by Bezon pending) |
| T-0.4.4 | "Sync status" column | 25 | done (on-screen check by Bezon pending) |
| T-0.4.5 | Right-click actions | 26 | done |
| T-0.4.6 | `cloudferry integration install/uninstall` via Platform | 18, 25 | done |
| T-0.4.7 | Extension tests against a fake daemon; manual test checklist | 25, 26 | done (on-screen check by Bezon pending) |
| M-0.4 | Milestone report | | done (QA APPROVE; on-screen check by Bezon pending) |

## v0.5 Desktop app

Prerequisite: `sudo dnf install webkit2gtk4.1-devel nodejs npm`.

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.5.1 | **Spike:** Wails v2 vs v3, tray on GNOME, reading webview cookies for iCloud login | 27, 31 | todo |
| T-0.5.2 | App scaffold, IPC client binding, build | 27 | todo |
| T-0.5.3 | Tray + overall status | 27 | todo |
| T-0.5.4 | Activity feed | 28 | todo |
| T-0.5.5 | Conflict resolver | 29 | todo |
| T-0.5.6 | Settings, pairs, pause/resume | 30 | todo |
| T-0.5.9 | Folder toggles screen: list, switch on (preview) / off (keep or remove local copy) | 30, 39 | done |
| T-0.5.7 | Login helper: webview sign-in → CloudFerry's own rclone config; first-launch "Connect iCloud" onboarding (D-035) | 31, 40 | todo |
| T-0.5.8 | Expiry notification with one-click re-login | 22, 31 | todo |
| M-0.5 | Milestone report | | todo |

## v0.6 Packaging

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.6.1 | RPM spec: binary, user unit, extension, icons; rclone as a dependency or bundled, so users never install it by hand (D-035) | 32, 40 | done (RPM not built yet: rpm-build missing) |
| T-0.6.2 | COPR project and build | 32 | todo |
| T-0.6.3 | Flatpak feasibility + manifest for the desktop app | 32 | todo |
| T-0.6.4 | Install/upgrade/uninstall docs, release checklist | 32 | done |
| M-0.6 | Milestone report | | todo |
