# CloudFerry: Tasks

## Where we are now

_Updated 2027-01-02._

- **Released:** v1.0.0 (2026-12-05, all distros, D-063). Latest GitHub release.
- **Built, waiting for Arkan:**
  - **v1.0.1** — #4 missing keyring key (D-064). Not tagged yet.
  - **v1.1.0** — #5 start at login, #6 OneDrive, #7 sign in again, #8 Cloud tab file actions (D-066–D-070). All closed; test steps in `docs/reports/M-1.1.md`. Release after Arkan's test.
  - **v1.1.0, added** — #10 Google Drive as a third cloud (FR-46, D-074, D-076, D-077). Test steps in the addendum of `docs/reports/M-1.1.md`; needs a check with a scratch Google account before the release.
  - **v1.1.0, added** — #11 tray icon at login (FR-47) and #12 update button (FR-48), both D-078. Test steps in `docs/reports/M-1.1.md`; the update needs a real try in a virtual machine with two pre-releases.
- **In progress: v1.2.0** — #13 CloudFerry for Windows (FR-49, D-079; plan `docs/plans/13-windows.md`) on the branch `feat/windows`. Built and reviewed; test steps in `docs/reports/M-1.2.md`. Lands on `dev` after v1.1.0 is released; before the public release Arkan decides on the two rare exceptions to the trash rule (D-084 d).
- **Open tests for Arkan:** real-iCloud checklist `docs/testing/TESTING-v1.0.md` and `make selftest` (findings become bug issues).
- **Workflow update (D-075, 2026-12-28):** caveman plugin, Sonnet reviewers, parallel tasks in worktrees, graphify refresh rules. See CLAUDE.md.
- **Workflow (D-071, D-072):** Superpowers drives design, debugging and review; `backend-dev-lite`, `backend-dev` and `frontend-dev` implement. See CLAUDE.md. Supersedes "architect first" (D-065) below.
- **Later:** download on click (v2.0, D-046); other clouds and macOS stay seams only; status icons on files in Windows Explorer follow v1.2.0.

### Earlier status (history, kept as written)

- **2026-12-05: v1.0.0 is released** (all distros, D-063). **v1.0.1**: fix #4 (missing keyring key, D-064, spec `docs/specs/4-missing-keyring-key.md`) is built and tested. From here every task starts with the architect (D-065).
- **2026-12-10: v1.1.0 built, waiting for Arkan's test** (`docs/reports/M-1.1.md`; GitHub milestone `v1.1.0`): #5 start at login, #6 OneDrive, #7 sign in again, #8 Cloud tab file actions (D-066–D-070).
- **Done:** v0.1 to v0.6 are built and passed QA (the COPR build moved into v1.0).
- **Only one milestone is left: v1.0, the public release (D-043).**
- **Waiting for Arkan:**
  1. Real-iCloud and on-screen tests: the app (`docs/reports/M-0.5.md`), folder toggles (`docs/reports/M-0.2.md`, part 1), Nautilus (`docs/testing/TESTING-v0.4.md`), keyring.
  2. The four questions at the end of `docs/reports/M-0.2.md` (part 3): new folders in folder mode, small-folder delete guard, fast single-file upload, license + COPR name.
- **Status 2026-11-16:** everything buildable for v1.0 is done and reviewed (T-1.0.2–T-1.0.5, T-1.0.6…T-1.0.9, T-1.0.11 preparation; `docs/reports/M-1.0.md` + addendum). **WAITING for Arkan:** `make selftest`, then the real-iCloud checklist in `docs/testing/TESTING-v1.0.md` (findings become more T-1.0.1 fixes), then publishing (Fedora account for COPR, tag, GitHub release).
- **v2.0 (later):** download on click (D-046).

## How this file works

**From v1.0.0 on (D-060, D-061):** new work is tracked as GitHub issues and milestones, and this file becomes the roadmap. Work happens on `dev`; `main` only changes at a release. Commits follow Conventional Commits (see `CONTRIBUTING.md`). The rest of this section describes how v0.1–v1.0 were run.

- There is **one list**, in build order: v0.1 → v0.6, then v1.0. Each version ends with a milestone row (`M-…`) that points to its report in `docs/reports/`.
- Status values: `todo` / `in-progress` / `done`.
- Per task: developer → Planner checks (gofmt, vet, tests) → commit → short report (from v1.0: chat + CHANGELOG only, no report file).
- No separate milestone reviewer: the tech lead reviews the whole milestone diff before the report (D-057, supersedes the qa-reviewer pass of D-032). Spikes write a note in `docs/spikes/`.
- **Naming:** a task is `T-<version>.<number>` (e.g. `T-0.2.13` = v0.2, task 13); a milestone is `M-<version>`. Follow-up tasks found during a milestone (fixes, small extras) get the next free number in their version. Reports use the same names: `docs/reports/T-0.2.13.md`, `docs/reports/M-0.2.md` (D-050).
- Review notes that are not fixed right away go in **Carry-over notes** at the end of this file.

Note on order: from 2026-11-14 the work jumped ahead to get the desktop app running first (D-037), so v0.3 and v0.5 were finished before parts of v0.2 and v0.4. The tables below show each task in its own version, whatever order it was built in.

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

## v0.2 Foundation

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.2.1 | `Engine` interface, result types, fake engine, contract tests; rclone runner behind it | 17 | done |
| T-0.2.2 | `Provider` interface + registry; generic rclone provider; iCloud provider on top | 16 | done |
| T-0.2.3 | `Platform` interfaces; Linux implementation; stubs so darwin/windows build | 18 | done |
| T-0.2.4 | Multi-pair: per-pair syncer supervision, overlap validation, per-pair state | 1 | done |
| T-0.2.5 | Trash: index, `trash list/restore/empty`, retention purge | 9 | done |
| T-0.2.6 | **Spike:** changed-paths sync without breaking bisync state (`docs/spikes/changed-paths.md`) | 13 | done (D-041) |
| T-0.2.7 | Changed-paths sync: in folder mode, a change runs only the folder that changed | 13 | done (re-scoped, D-041) |
| T-0.2.8 | Fault-injection tests: kill mid-sync, torn journal, rclone failure matrix, case/unicode collisions | 3, 7, 11 | done |
| T-0.2.9 | Import-rule test enforcing package boundaries | 16–18 | done |
| T-0.2.10 | **Spike:** folder toggles as per-folder sync units (`docs/spikes/folder-toggles.md`) | 39 | done |
| T-0.2.11 | Sync units: per-folder bisync state, root-files unit, selection in pair state | 39 | done |
| T-0.2.12 | Toggle on/off flows (first link per folder, keep/remove local copy), new-folder rules, `cloudferry folders` CLI | 39 | done |
| T-0.2.13 | One blocked folder no longer blocks the whole pair | 39 | done |
| T-0.2.14 | Back from folder mode to "sync everything" (`cloudferry folders disable`) | 39 | done |
| T-0.2.15 | Fault-test follow-ups: rclone stops when the daemon dies; look-alike (NFC/NFD) name warning | 7, 11 | done |
| T-0.2.16 | Second, independent mount check (statfs) | 1 | done |
| T-0.2.17, T-0.2.18 | Carry-over fixes | | done |
| M-0.2 | Milestone QA + report: `M-0.2.md` (three parts: folder toggles, QA round, v0.2 complete) | | done (real-iCloud test by Arkan pending) |

## v0.3 Daemon API

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.3.1 | API contract: `docs/API.md`, request/response types, contract test harness | 19 | done |
| T-0.3.2 | IPC server on unix socket: status, pairs, sync now; single-instance guard | 19 | done |
| T-0.3.3 | Event stream | 19, 20 | done |
| T-0.3.4 | Status store: per-file state, folder roll-up, single + batch lookup | 20 | done |
| T-0.3.5 | Conflict registry: detect from results, list/resolve endpoints | 7, 19 | done |
| T-0.3.6 | Pause/resume, persisted | 24 | done |
| T-0.3.7 | CLI as IPC client: `status`, `sync`, `pause`, `resume`, `conflicts`, `trash` | 14 | done |
| T-0.3.8 | Notifications over D-Bus, rate limiting | 21 | done |
| T-0.3.9 | Auth: error classification, auth-required state, session age, expiry warning, `auth status` | 22 | done |
| T-0.3.10 | Credential storage: Secret Service, rclone config encryption | 23 | done |
| T-0.3.11 | Live transfer progress: parse rclone stats, emit on the event stream (not stored) | 37 | done |
| T-0.3.12 | History store: SQLite, history endpoint (paging, filter, search), retention prune | 37 | done |
| T-0.3.13 | Folder endpoints: list folders with on/off, toggle | 39 | done (with T-0.2.12) |
| T-0.3.14 | **Spike:** creating an `iclouddrive` remote non-interactively (`docs/spikes/icloud-login.md`) | 40 | done (real-account login UNVERIFIED) |
| T-0.3.15 | `cloudferry login`: create/refresh the remote in CloudFerry's own encrypted rclone config | 23, 40 | done |
| T-0.3.16 | Exact per-file errors from rclone's JSON log | 20 | done |
| M-0.3 | Milestone QA + report: `M-0.5.md` (covers v0.3 and v0.5) | | done |

## v0.4 Nautilus integration

Prerequisite: `sudo dnf install nautilus-python`.

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.4.1 | **Spike:** emblems, status column and live refresh on Nautilus 51.1 | 25 | moved into Arkan's on-screen check |
| T-0.4.2 | Extension skeleton: non-blocking IPC client, status cache, event subscription | 25 | done |
| T-0.4.3 | Status emblems + icon set + live refresh | 25 | done |
| T-0.4.4 | "Sync status" column | 25 | done |
| T-0.4.5 | Right-click actions | 26 | done |
| T-0.4.6 | `cloudferry integration install/uninstall` via Platform | 18, 25 | done |
| T-0.4.7 | Extension tests against a fake daemon; manual test checklist | 25, 26 | done |
| M-0.4 | Milestone QA + report: `M-0.4.md` | | done (on-screen check by Arkan pending) |

## v0.5 Desktop app

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.5.1 | **Spike:** Wails v2 vs v3, tray on GNOME (`docs/spikes/desktop-app.md`; chose Wails v3, D-038) | 27, 31 | done |
| T-0.5.2 | App scaffold, IPC client binding, build | 27 | done |
| T-0.5.3 | Tray + overall status | 27 | done |
| T-0.5.4 | Activity feed | 28 | done |
| T-0.5.5 | Conflict resolver | 29 | done |
| T-0.5.6 | Settings, pairs, pause/resume, open folder / open in iCloud | 30 | done |
| T-0.5.7 | "Connect iCloud" onboarding in the app (Apple ID, password, 2FA) and first link with preview (D-035, D-039) | 31, 40 | done |
| T-0.5.8 | Expiry notification with re-login | 22, 31 | done |
| T-0.5.9 | Folder toggles screen: list, switch on (preview) / off (keep or remove local copy) | 30, 39 | done |
| T-0.5.10 | Confirm deletes in the app after the delete guard stops a sync | 9 | done |
| T-0.5.11 | Nautilus "Show conflict versions" opens the app on that conflict | 26, 29 | done |
| M-0.5 | Milestone QA + report: `M-0.5.md` | | done (on-screen check by Arkan pending) |

## v0.6 Packaging

| ID | Task | FRs | Status |
|---|---|---|---|
| T-0.6.1 | RPM spec: binary, user unit, extension, icons; rclone as a dependency (D-035) | 32, 40 | done (RPM not built yet: rpm-build missing) |
| T-0.6.2 | COPR project and build | 32 | moved to T-1.0.11 |
| T-0.6.3 | Flatpak feasibility + manifest for the desktop app | 32 | done (no Flatpak for now) |
| T-0.6.4 | Install/upgrade/uninstall docs, release checklist | 32 | done |
| M-0.6 | Milestone report | | merged into M-1.0 |

## v1.0 Public release (the last milestone)

From here the plan is simpler (D-043): **a few big tasks, 1 QA pass, 1 report**. No per-task report files. Each task gets a few lines in chat and in `docs/CHANGELOG.md`, and everything goes into `docs/reports/M-1.0.md` at the end.

| ID | Task | FRs | Status |
|---|---|---|---|
| T-1.0.1 | **Fix what Arkan's tests find:** the app, folder toggles, Nautilus, keyring, iCloud login/2FA. All findings in one batch, plus the open carry-over notes below | all | in-progress (fixes as Arkan tests) |
| T-1.0.2 | **Folder model (D-046), daemon side:** home folders (`~/Documents` ↔ `Fedora Link/Documents`), one-sided new folders switch on automatically, default name `Fedora Link`, API + CLI | 38, 39 | done |
| T-1.0.3 | **Delete-guard floor (D-045):** fewer than 5 deletes never trip the guard (computed `--max-delete`, no automatic force) | 9 | done |
| T-1.0.4 | **App:** setup default `Fedora Link`, Home folders screen (switch on/off with preview) | 30, 39 | done |
| T-1.0.5 | **Home folders everywhere:** watcher (instant sync), per-file status/Nautilus emblems, conflict scanner, look-alike scan, trash restore back to the home folder | 2, 9, 20, 25, 39 | done |
| T-1.0.6 | **Home mode, daemon (D-048):** home folder ↔ `Fedora Link`, top-level files, folder sizes and suggested folders for the tree, new cloud folders created in `~` | 38, 39, 40 | done |
| T-1.0.7 | **App redesign (D-048):** welcome screen with Connect to iCloud, sign-in with 2FA step, cloud folder name, home folder list with toggles and sizes, preview, Start, live main screen | 27–31, 39 | done |
| T-1.0.8 | **App UI rebuild per `docs/UI-PROMPT.md`:** onboarding steps, tabs (Status, Activity, Conflicts, Trash, Settings), status banner, delete guard panel, light/dark, mock mode (`?mock=`) | 27–31 | done |
| T-1.0.9 | **Sandbox self-test** `scripts/selftest.sh` + `docs/TESTING-v1.0.md` | all | done |
| T-1.0.10 | **Background check (D-049):** check jobs with live counts, quick check for large folders, every folder waits for Start, pop-ups, 5-step setup, main page shows each folder's stage | 10, 21, 27–31, 39 | done |
| T-1.0.12 | **Newest version wins (D-051):** first sync and normal sync; older version to the trash (cloud loser downloaded first); tie keeps both; `conflicts` setting; preview/app wording | 7, 9, 10 | done |
| T-1.0.13 | **Public readiness:** complete compact README, easy install (one command from source), CONTRIBUTING, SECURITY, issue templates, CI | 32 | done |
| T-1.0.14 | **Packages:** `.rpm` and `.deb` (nfpm) built, install-tested and attached by `.github/workflows/release.yml` on every tag; service enabled for every user's login; the app starts the service if it is down | 32 | done |
| T-1.0.15 | **Start by itself when the check is clean (D-052):** `auto_start` setting, daemon applies a clean check result itself, pop-up, app shows the setting | 38, 39 | done |
| T-1.0.16 | **Sign out (D-053):** API + CLI + Settings button; session removed, nothing else; different Apple ID → new checks | 30 | done |
| T-1.0.17 | **Change the iCloud folder (D-054):** rename (one-step server-side, crash-safe, records moved) and switch to a new/other folder; API + CLI + Settings | 38, 39 | done |
| T-1.0.18 | **Never touch other mounts in the home folder:** mount points (e.g. ~/OneDrive, ~/iCloud rclone mounts) are recognised from /proc/self/mountinfo alone and never stat'ed, sized, walked or watched; nested mounts skipped in size walks (incident 2026-11-21: a hung OneDrive mount left the daemon unkillable) | 33 | done |
| T-1.0.19 | **Status honesty (critique `.impeccable/critique/2026-11-22T16-11-18Z__app-frontend-src-status-tsx.md`, P1 + P2-D):** folder chips must follow the banner state (offline, retrying, signed out, error, unlinked never show green "Synced"); `aria-live` only on the banner title, not on time/progress | 27, 31 | done |
| T-1.0.20 | **Frontend backlog from the Status critique and the frontend audit (all remaining P2/P3):** needs-you screen without duplicate actions and clearer guard buttons; chips only for exceptions, no blue row tint; Waiting icon; switch and input contrast; active tab/filter contrast; placeholder color; 28 px dismiss targets; conflict button labels; text wrapping; reduced-motion scroll; toast cap keeps errors; "Open folder" wording; sign-in age warning. Old folder screens (Folders.tsx, HomeFolders.tsx) are NOT in scope (Arkan to decide) | 27, 31 | done |
| T-1.0.21 | **Harden (audit `.impeccable/audit/2026-11-22T16-31-02Z__app-frontend.md`, P1 + P2):** dark-mode danger-fill text contrast, error toasts stay until dismissed, keyboard-focusable scroll boxes | 27, 31 | done |
| T-1.0.22 | **Visual redesign "The Ferry Timetable" (Arkan 2026-11-25: UI too generic):** new world for the whole app per `.impeccable/surfaces/app-frontend-src-app-tsx.md`: harbour-navy rail, bundled Overpass + Overpass Mono, route-board status banner with the ferry marker, timetable folder list. Layout, controls, copy and behaviour unchanged; status colours stay meaning-only | 27, 31 | done |
| T-1.0.23 | **Flaky CI:** self-test pipes into `grep -q` failed under `pipefail` (check A4, SIGPIPE); `TestStartAndDebounce` timing margins widened; `TestChecksOneAtATimeAndAlongsideALink` waits for the first check instead of a fixed 500 ms. Tests only | — | done |
| T-1.0.24 | **Docs folders:** release notes moved to `docs/release-notes/`, testing guides to `docs/testing/`; live links updated. Docs only | — | done |
| T-1.0.25 | **Flaky CI:** `TestManyDirectories` waited a fixed 1 s for the initial walk; it now recreates the file until the event arrives. All tests then run 5 times on one CPU: the first-link tests expected tied file times but never set them; a later full run showed the journal visibility test searching a tail window and still allowing compaction. All fixed. Tests only | — | done |
| T-1.0.11 | **Release:** license file, COPR project + build (old T-0.6.2), `v1.0.0` tag, GitHub release with the tarball, README install section | 32 | in-progress (publishing waits for Arkan) |
| T-1.0.26 | **Contributor workflow (D-060):** Conventional Commits (PR-title check, `make hooks`), branch → PR → squash merge, CODEOWNERS for the safety packages, git-cliff changelog and release notes (`cliff.toml`, `make changelog`, root `CHANGELOG.md`), CONTRIBUTING/CLAUDE/RELEASE updated. Docs and CI only | — | done |
| T-1.0.27 | **Branches (D-061):** `main` = releases, `dev` = development and default branch, a branch per change; no PRs for Arkan's own work; release and hotfix steps in `docs/RELEASE.md`; "Idea" issue template | — | done (PR #1 merged; `dev` created and set as the default branch) |
| T-1.0.28 | **v1.0.0 for every distro (D-063):** bundled rclone 1.75.2 in every download and preferred by `cloudferry`; Arch package; `.rpm` installs on openSUSE too; distro-aware `install.sh`; install tests for openSUSE, Arch and the tarball; README download table | 32 | done |
| M-1.0 | One qa-reviewer pass over T-1.0.1…T-1.0.11, graphify, final report, Arkan installs from COPR on Fedora | | report written, QA APPROVE; waiting for Arkan's tests and publishing |

## v1.1 Cloud explorer (D-056)

| ID | Task | FRs | Status |
|---|---|---|---|
| T-1.1.1 | **Daemon:** read-only `GET /v1/pairs/{name}/cloud/list?path=` (one level, `rclone lsjson`), api client, `cloudferry cloud ls`, docs/API.md | 19, 38 | done |
| T-1.1.2 | **App:** "Cloud" tab: breadcrumbs, folder list, loading/empty/error states, synced-folder marks, mock data | 27, 31 | done |
| T-1.1.3 | **App:** Cloud tab in the Ferry Timetable world (T-1.0.22); gliding active-tab underline and directional page arrival | 27, 31 | done |
| M-1.1 | qa-reviewer pass, report `docs/reports/M-1.1.md`, Arkan tests on real iCloud and merges the branch | | QA APPROVE, report written; merged into main 2026-11-25 after Arkan's screen check; real-iCloud test still open |

## After v1.0: GitHub milestones

From v1.0.0 on, tasks are GitHub issues (D-060); this list only points to them.

| Milestone | Issues | Status |
|---|---|---|
| v1.0.1 | #4 missing keyring key | built and tested, not tagged |
| v1.1.0 | #5, #6, #7, #8 | built, waiting for Arkan's test (`docs/reports/M-1.1.md`) |

## After v1.0 (not planned)

Other clouds (FR-33), embedded librclone (FR-34), macOS (FR-35) and Windows (FR-36) stay as seams only. If Arkan wants one later, it becomes one milestone of at most 3 big tasks, using the same plan as v1.0.

## Carry-over notes

- (T-1.0.22) Finish review ceiling notes, not material: the Folders and Recent activity cards below the route board still read as standard cards; Activity could be set as a manifest (timetable time column). Old screens Folders.tsx/HomeFolders.tsx/Legacy.tsx keep `.pill`/`.error`/`button.link` styles. docs/screenshots/ show the old look.

Old notes (v0.1–v0.6) are in `docs/reports/carry-over-archive.md`. Still open, to fold into a v1.0 task:

| From | Carry to | Note |
|---|---|---|
| T-0.2.11 | T-1.0.1 if Arkan hits it | Pending count stays up for all folders while one is blocked; one confirm covers all guard-blocked folders. |
| T-0.2.12 | T-1.0.1 | Preview of a cloud-only folder creates the empty local folder. `List` fails when the cloud cannot be listed. Pairs named `enable`/`on`/`off` cannot be listed from the CLI. The app should say that a folder removed with "remove local copy" is purged with the trash after the retention period. |
| M-0.2 QA | later (harmless) | An abandoned switch-on preview leaves an empty local folder and markers. |
| M-1.0 QA | later (minor) | Small check-then-run gap for home folders (a symlink swap right after the check; delete guard + trash cover it). autoNew adds one cloud folder listing per full run. Trash entries trashed by home folders before T-1.0.5 restore under the pair folder. Case-only name clash (`documents` vs `Documents`) between a home folder and an iCloud folder is not checked. A cloud-only new folder with the same name as a home folder that is off gets switched on as a normal folder, which then blocks switching that home folder on. |
| M-1.0 fixes | later (minor) | The delete floor counts folder entries too, so in a small folder that has subfolders, deleting all of its files (not the subfolders) can pass without asking. The files still go to the trash. |
| T-1.0.6/5 QA | later (minor) | Home mode: a cloud folder `documents` next to a local `Documents` is created as a second folder `~/documents` (the name check is case-sensitive). The "Files directly in your home folder" row is pre-selected in setup (Planner: kept, it goes through the preview like every folder). |
| T-1.0.1 fix 3 | later (minor) | Failure/stop notes of a folder switch-on are kept in memory only (gone after a daemon restart; the folder is then just off). Between two queued switch-ons one normal sync may run. Apply needs the preview from the same daemon run (Planner decision: accepted, a restart asks for a new preview). |
| T-1.0.10 | later (minor) | Onboarding always starts a full check (a huge folder that exists on both sides gets the Quick choice only when switched on from the Status tab). The app computes "N ahead" itself; switch it to CheckInfo.queue_pos. A quick check holds both file listings in memory (fine for normal folders). Login is allowed while a check only waits as "checked". |
| T-1.0.12 QA | later (minor) | The home-watch event forwarder sends to its output without a stop case (could block if the consumer stopped reading; no hang reproduced). Winner detection reads rclone's "The winner is" log line (rclone pinned; a change falls back to keep-both). |
| T-1.0.16 | later (minor) | Sign-out session keys are matched by name (password, token, cookie, session, secret) because the exact iclouddrive key list is unconfirmed: check once against a real config. A sign-out waits for a running sync (client timeout 5 min). The app's vendored `api` copy must be re-copied when `api/` changes (T-1.0.15 missed it; fixed at merge). |
| T-1.0.17 | later (minor) | Whether iCloud reports DirMove is only known on the real remote (if not, rename is refused and switch is offered). The app detects rename_unsupported by message text (the Wails bridge drops the code). After a crash-recovery reset at start-up the folders show off (no automatic re-check). Rename/switch also allowed for advanced (own rclone config) setups. |
| QA T-1.0.14–17 | later (minor) | After a crash-recovery reset of the sync records at start-up, folders stay off with no automatic re-check (safe, less convenient). A second sign-out call during one in progress returns early before it finished. If a switch fails after saving the new remote_path, the syncer keeps the old one until a restart (every folder is off then, so nothing syncs). Packaging is only exercised by CI on a real tag. |
| T-1.0.18 | later (minor) | The watcher's mount list is a snapshot taken when the watcher starts (a mount created later inside a watched folder is not seen; such a folder is refused anyway). A symlink pointing at a mount root still has its target looked up once. |
- (T-1.0.21) Toast cap keeps the newest 4 and drops the oldest, so a stuck error toast can be pushed out by 4 newer toasts. Prefer dropping ok/info first. Fold into T-1.0.20.
