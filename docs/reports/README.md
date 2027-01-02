# Reports

Every report is named after what it reports on. There are only two kinds:

| Name | Kind | Example |
|---|---|---|
| `M-<version>.md` | **Milestone report:** what works now, how to test it (Fedora, from v1.2 also Windows), known issues, questions for Arkan | `M-0.2.md` = the v0.2 milestone |
| `T-<version>.<n>.md` | **Task report:** what one task changed and how it was checked | `T-0.2.13.md` = v0.2, task 13 |

A few task reports cover several tasks done together; the file name shows the range (`T-0.4.2-4.md` = tasks 2 to 4 of v0.4).
From v1.0 there are no task report files any more: tasks are in `docs/CHANGELOG.md` and the milestone report (D-043).

**Start with the milestone reports.** Task reports are an archive for when you want to know why something was built a certain way.

## Milestone reports

| File | What it covers |
|---|---|
| [M-0.1.md](M-0.1.md) | v0.1 core sync engine: watcher, journal, rclone runner, syncer, safe first link, CLI, systemd service |
| [M-0.2.md](M-0.2.md) | v0.2 foundation, in three parts: folder toggles; a QA round; v0.2 complete (ends with four questions for Arkan) |
| [M-0.4.md](M-0.4.md) | v0.4 Nautilus: emblems, status column, right-click menu |
| [M-0.5.md](M-0.5.md) | v0.5 desktop app and in-app iCloud sign-in; also covers v0.3 (the daemon API) |
| [M-1.2.md](M-1.2.md) | v1.2.0: CloudFerry for Windows. Waits for v1.1.0. |
| [M-1.1.md](M-1.1.md) | v1.1.0: start at login, OneDrive, sign in again. **The current one.** |
| [M-1.0.md](M-1.0.md) | v1.0 public release: home mode, new app, background checks, self-test. |
| [M-1.1.md](M-1.1.md) | v1.1 cloud explorer: browse the whole iCloud Drive read-only (Cloud tab, `cloud/list`, `cloudferry cloud ls`) |

There is no `M-0.3.md` (it is part of `M-0.5.md`) and no `M-0.6.md` (packaging was reviewed in `M-0.2.md` part 2 and finishes in v1.0).

## Task reports

### v0.1 Core daemon
| File | Task |
|---|---|
| [T-0.1.1](T-0.1.1.md) | Project scaffold: folders, Makefile, basic CLI |
| [T-0.1.2](T-0.1.2.md) | Research: how `rclone bisync` behaves (spike) |
| [T-0.1.3](T-0.1.3.md) | Config file: loading and validation |
| [T-0.1.4](T-0.1.4.md) | Change journal (crash-safe list of pending changes) |
| [T-0.1.5](T-0.1.5.md) | Folder watcher |
| [T-0.1.6](T-0.1.6.md) | rclone runner |
| [T-0.1.7](T-0.1.7.md) | Syncer: when to sync, retries |
| [T-0.1.8](T-0.1.8.md) | Safe first link: preview, keep both versions |
| [T-0.1.9](T-0.1.9.md) | Reliability: offline, crash recovery, stale locks |
| [T-0.1.10](T-0.1.10.md) | Command line: `run`, `sync`, `status`, `link` |
| [T-0.1.11](T-0.1.11.md) | systemd background service |
| [T-0.1.12](T-0.1.12.md) | End-to-end tests |

### v0.2 Foundation
| File | Task |
|---|---|
| [T-0.2.4](T-0.2.4.md) | Several sync folders: a crash in one does not stop the others |
| [T-0.2.6](T-0.2.6.md) | Research: syncing only changed files (spike) |
| [T-0.2.7](T-0.2.7.md) | Sync only the folder that changed |
| [T-0.2.8](T-0.2.8.md) | Fault tests: kill mid-sync, rclone failures |
| [T-0.2.10](T-0.2.10.md) | Research: folder toggles (spike) |
| [T-0.2.11](T-0.2.11.md) | Folder toggles: engine |
| [T-0.2.12](T-0.2.12.md) | Folder toggles: switch on/off, API, CLI (also T-0.3.13) |
| [T-0.2.13](T-0.2.13.md) | One blocked folder no longer blocks the others |
| [T-0.2.14](T-0.2.14.md) | Back from folder mode to "sync everything" |
| [T-0.2.15](T-0.2.15.md) | rclone stops when the daemon dies; look-alike file name warning |
| [T-0.2.16](T-0.2.16.md) | Second safety check against mounted/network folders |
| [T-0.2.17](T-0.2.17.md) | Small fixes from reviews (round 1) |
| [T-0.2.18](T-0.2.18.md) | Small fixes from reviews (round 2) |

T-0.2.1–3, T-0.2.5, T-0.2.9 have no own report: they are in [M-0.5.md](M-0.5.md) (step A).

### v0.3 Daemon API
| File | Task |
|---|---|
| [T-0.3.4](T-0.3.4.md) | Per-file status (used for Nautilus emblems) |
| [T-0.3.10](T-0.3.10.md) | CloudFerry's rclone config encrypted with your keyring |
| [T-0.3.16](T-0.3.16.md) | Exact per-file errors, so the right file is marked |

The other v0.3 tasks are in [M-0.5.md](M-0.5.md) (step B).

### v0.4 Nautilus
| File | Task |
|---|---|
| [T-0.4.2-4](T-0.4.2-4.md) | Extension core: emblems, column, live refresh |
| [T-0.4.5-7](T-0.4.5-7.md) | Right-click menu, `cloudferry integration`, test checklist |

### v0.5 Desktop app
| File | Task |
|---|---|
| [T-0.5.9](T-0.5.9.md) | Folder toggles screen |
| [T-0.5.10](T-0.5.10.md) | Confirm deletes in the app after the delete guard stops a sync |
| [T-0.5.11](T-0.5.11.md) | Nautilus "Show conflict versions" opens the app on that conflict |

The other v0.5 tasks are in [M-0.5.md](M-0.5.md) (step C).

### v0.6 Packaging
| File | Task |
|---|---|
| [T-0.6.1](T-0.6.1.md) | RPM spec, tarball, install docs (also T-0.6.4) |
| [T-0.6.3](T-0.6.3.md) | Research: Flatpak (result: no Flatpak for now) |

## Other files
- [carry-over-archive.md](carry-over-archive.md): old review notes moved out of `docs/TASKS.md`. History only.

## Old names
Before 2026-11-16 some reports and tasks had their own codes (D-050). Git commit messages and a few code comments still use them:

| Old | New | | Old | New |
|---|---|---|---|---|
| FT-2 | T-0.2.13 | | V1-1 | T-1.0.1 |
| FT-3 | T-0.2.14 | | V1-2a | T-1.0.2 |
| FX-1 | T-0.2.15 | | V1-2b | T-1.0.3 |
| HX-1 | T-0.2.16 | | V1-2c | T-1.0.4 |
| CO-1 | T-0.2.17 | | V1-2d | T-1.0.5 |
| CO-2 | T-0.2.18 | | V1-4 | T-1.0.6 |
| FS-2 | T-0.3.16 | | V1-5 | T-1.0.7 |
| APP-1 | T-0.5.10 | | V1-6 | T-1.0.8 |
| APP-2 | T-0.5.11 | | V1-7 | T-1.0.9 |
| M-FT, M-R1, M-R2 | M-0.2 (parts 1–3) | | V1-8 | T-1.0.10 |
| M-C (and its QA pass M-B) | M-0.5 | | V1-3 | T-1.0.11 |
