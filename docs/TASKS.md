# CloudFerry: Tasks

**Current gate: PRD approved 2026-11-11 (D-014). Phase 2 build loop is running on milestone v0.1.** Next gate: milestone report M-0.1, then wait for stakeholder approval.

Status values: `todo` / `in-progress` / `done`. Each task is at most about half a day. Each task goes through developer → QA → review → commit → Task report (`docs/reports/<task-id>.md`). Spikes produce a note in `docs/spikes/` and go through review only.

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
| T-0.1.2 | **Spike:** real rclone 1.75.2 bisync against two local dirs with a private config. Pin down: first-run/resync behaviour, conflict naming, `--max-delete` semantics, `--backup-dir1`, `--check-access` marker, exit codes, JSON log shape, recovery after kill. Output `docs/spikes/bisync.md` | 4, 7–11 | todo (started 2026-11-11, stopped when the usage limit was reached; restart from scratch with the same brief: isolated rclone wrapper, local dirs only; discard any partial `docs/spikes/` output and the scratch dir) |
| T-0.1.3 | Config: TOML load, validation, defaults. Directories and mount-point detection are supplied by `platform/linux` (XDG resolution lives there, D-018) | 1 | todo |
| T-0.1.4 | Journal: append, batched fsync, replay, torn-tail handling, acknowledge-by-sync-start, compaction | 3 | todo |
| T-0.1.5 | Watcher: recursive fsnotify, new/renamed directories, overflow signal, ignore rules | 2, 12 | todo |
| T-0.1.6 | rclone runner (`engine/rclonecmd`): build bisync args, run without shell, cancel, classify result from exit code + JSON log; fake rclone binary for tests | 4, 7, 8, 9a | todo |
| T-0.1.7 | Syncer: pair state machine, debounce + max wait, single-flight, poll timer, startup sync, journal acknowledgement | 4, 5, 6 | todo |
| T-0.1.8 | Safe first link: `cloudferry link` creates the dedicated cloud folder if missing, dry-run preview + confirmation, access-check marker, blocked state, never auto-resync; whole-drive remote path rejected by default | 8, 10, 38 | todo |
| T-0.1.9 | Reliability: backoff, offline detection, crash/stale-lock recovery, clean shutdown | 11 | todo |
| T-0.1.10 | CLI: `run`, `sync`, `status` (status from a state file until v0.3), cross-process pair lock | 14 | todo |
| T-0.1.11 | systemd user unit, `cloudferry service install/uninstall/status` | 15 | todo |
| T-0.1.12 | End-to-end suite: real rclone + local-dir remote covering UC-1…UC-5, UC-7; README quickstart | 1–12 | todo |
| M-0.1 | Milestone report, graphify, stakeholder real-iCloud test on a test folder | | todo |

### Carry-over notes from reviews (include in the brief of the named task)

| From | Carry to | Note |
|---|---|---|
| T-0.1.1 review, Later-1 | T-0.1.8 or T-0.1.10, whichever is first | Replace `parseNoArgs` in `cmd/cloudferry/main.go` with a `parseArgs(fs, name, synopsis, args, nargs, stdout, stderr)` helper so commands can define flags; help prints synopsis + flag defaults to stdout. Nested commands (`service …`) get a second dispatcher with the same rules. |
| T-0.1.1 review, Later-2 (data safety) | T-0.1.8, T-0.1.10 | Go's flag parsing stops at the first positional argument, so `link A B --dry-run` would treat `--dry-run` as an argument. Commands must check the exact argument count and reject any positional argument starting with `-` ("flags must come before arguments"). Add a test for exactly this. |
| T-0.1.1 review, Later-3 | first new-command task | Merge the four test files in `cmd/cloudferry/` into one (one stream/exit-code table, the exact-stderr table, `TestVersionOverride`); make "no output on either stream" a per-row flag. |
| T-0.1.1 review, Later-4 | T-0.1.3 (housekeeping) | Add `/cmd/cloudferry/cloudferry` to `.gitignore`. |
| T-0.1.1 review, Later-6 | T-0.1.10 | For machine-readable output (`status`), a failed write to stdout must give a non-zero exit code. |
| T-0.1.1 review, #14, #16 | T-0.2.3 | Makefile `cross` target (darwin/windows vet); `*_linux.go` / build tags in `platform/linux`, untagged doc.go, `platform_linux.go` + `platform_other.go` in cmd. |
| T-0.1.1 review, Later-5c | T-0.2.9 | Reconcile ARCHITECTURE §2 diagram (Syncer → Platform, History) with the §2 table and `syncer/doc.go`. |
| T-0.1.1 review, #8 | T-0.3.1 | Reword `internal/ipc/doc.go`: "talks to the core only through its exported APIs". |

## v0.2 Foundation

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.2.1 | `Engine` interface, result types, fake engine, contract tests; rclone runner behind it | 17 | todo |
| T-0.2.2 | `Provider` interface + registry; generic rclone provider; iCloud provider on top | 16 | todo |
| T-0.2.3 | `Platform` interfaces; Linux implementation; stubs so darwin/windows build | 18 | todo |
| T-0.2.4 | Multi-pair: per-pair syncer supervision, overlap validation, per-pair state | 1 | todo |
| T-0.2.5 | Trash: index, `trash list/restore/empty`, retention purge | 9 | todo |
| T-0.2.6 | **Spike:** changed-paths sync without breaking bisync state. Output `docs/spikes/changed-paths.md` with a go/no-go | 13 | todo |
| T-0.2.7 | Changed-paths sync per spike outcome (or re-scope with stakeholder) | 13 | todo |
| T-0.2.8 | Fault-injection tests: kill mid-sync, torn journal, rclone failure matrix, case/unicode collisions | 3, 7, 11 | todo |
| T-0.2.9 | Import-rule test enforcing package boundaries | 16–18 | todo |
| T-0.2.10 | **Spike:** folder toggles as per-folder sync units vs filter file, on real rclone with local dirs. Output `docs/spikes/folder-toggles.md` | 39 | todo |
| T-0.2.11 | Sync units: per-folder bisync state, root-files unit, selection in pair state | 39 | todo |
| T-0.2.12 | Toggle on/off flows (first link per folder, keep/remove local copy), new-folder rules, `cloudferry folders` CLI | 39 | todo |
| M-0.2 | Milestone report | | todo |

## v0.3 Daemon API

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.3.1 | API contract: `docs/API.md`, request/response types, contract test harness | 19 | todo |
| T-0.3.2 | IPC server on unix socket: status, pairs, sync now; single-instance guard | 19 | todo |
| T-0.3.3 | Event stream | 19, 20 | todo |
| T-0.3.4 | Status store: per-file state, folder roll-up, single + batch lookup | 20 | todo |
| T-0.3.5 | Conflict registry: detect from results, list/resolve endpoints | 7, 19 | todo |
| T-0.3.6 | Pause/resume, persisted | 24 | todo |
| T-0.3.7 | CLI as IPC client: `status`, `sync`, `pause`, `resume`, `conflicts`, `trash` | 14 | todo |
| T-0.3.8 | Notifications over D-Bus, rate limiting | 21 | todo |
| T-0.3.9 | Auth: error classification, auth-required state, session age, expiry warning, `auth status` | 22 | todo |
| T-0.3.10 | Credential storage: Secret Service, optional rclone config encryption | 23 | todo |
| T-0.3.13 | Folder endpoints: list folders with on/off, toggle | 39 | todo |
| T-0.3.11 | Live transfer progress: parse rclone stats, emit on the event stream (not stored) | 37 | todo |
| T-0.3.12 | History store: SQLite schema, record results, history endpoint (paging, filter, search), retention prune, corrupt-file recovery | 37 | todo |
| M-0.3 | Milestone report | | todo |

## v0.4 Nautilus integration

Prerequisite: `sudo dnf install nautilus-python`.

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.4.1 | **Spike:** emblems, status column and live refresh on Nautilus 51.1 (stakeholder looks at the result on screen) | 25 | todo |
| T-0.4.2 | Extension skeleton: non-blocking IPC client, status cache, event subscription | 25 | todo |
| T-0.4.3 | Status emblems + icon set + live refresh | 25 | todo |
| T-0.4.4 | "Sync status" column | 25 | todo |
| T-0.4.5 | Right-click actions | 26 | todo |
| T-0.4.6 | `cloudferry integration install/uninstall` via Platform | 18, 25 | todo |
| T-0.4.7 | Extension tests against a fake daemon; manual test checklist | 25, 26 | todo |
| M-0.4 | Milestone report | | todo |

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
| T-0.5.9 | Folder toggles screen: list, switch on (preview) / off (keep or remove local copy) | 30, 39 | todo |
| T-0.5.7 | Login helper: webview sign-in → rclone config | 31 | todo |
| T-0.5.8 | Expiry notification with one-click re-login | 22, 31 | todo |
| M-0.5 | Milestone report | | todo |

## v0.6 Packaging

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.6.1 | RPM spec: binary, user unit, extension, icons | 32 | todo |
| T-0.6.2 | COPR project and build | 32 | todo |
| T-0.6.3 | Flatpak feasibility + manifest for the desktop app | 32 | todo |
| T-0.6.4 | Install/upgrade/uninstall docs, release checklist | 32 | todo |
| M-0.6 | Milestone report | | todo |
