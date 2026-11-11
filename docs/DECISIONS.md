# CloudFerry: Decisions

Append-only. Planner decisions are marked **Planner**; stakeholder decisions **Bezon**. A Planner decision can be overturned by the stakeholder at any time.

| ID | Date | By | Decision | Why |
|---|---|---|---|---|
| D-001 | 2026-11-11 | Bezon | Scope now is Fedora + GNOME/Nautilus + iCloud Drive via rclone `iclouddrive`. Other clouds/OSes get seams only. | Brief |
| D-002 | 2026-11-11 | Bezon | Sync folder is a real local folder, synced with `rclone bisync`; newest wins with conflict copy; delete guard; local trash. | Brief |
| D-003 | 2026-11-11 | Planner | Guided first link (FR-10) and raw local trash via `--backup-dir1` (FR-9a) move into v0.1. | v0.1 is the first version run against the real account; both are cheap and protect data. Flagged in PRD §8. |
| D-004 | 2026-11-11 | Planner | The daemon never runs `--resync` on its own (invariant I1). | Resync is where bisync can lose or resurrect files. |
| D-005 | 2026-11-11 | Planner | The journal is trigger + pending status + crash record. The engine's listing comparison stays the source of truth for differences. | Changes made while the daemon is off never reach the watcher; bisync still finds them. |
| D-006 | 2026-11-11 | Planner | IPC is HTTP/JSON over a unix socket, events as a server-sent stream. | Standard library only; trivially usable from Python (Nautilus) and JS (Wails). |
| D-007 | 2026-11-11 | Planner | Config format TOML (one small dependency, to be named in T-0.1.3). Journal is JSON lines, no database. | Config is hand-edited and needs comments; everything else stays stdlib. |
| D-008 | 2026-11-11 | Planner | CLI uses the standard `flag` package, no CLI framework. | Few dependencies. |
| D-009 | 2026-11-11 | Planner | v0.1 code already lives in `engine/rclonecmd` and `platform/linux`; v0.2 adds interfaces above. | Avoids a move-everything refactor. |
| D-010 | 2026-11-11 | Planner | Tests use real rclone only with a private config file in a temp dir and local-directory remotes, or a fake rclone binary. The user's rclone config is never read by tests. | The machine has live `icloud:`, `icloudphotos:`, `onedrive:` remotes. |
| D-011 | 2026-11-11 | Planner | `--files-from` cannot be passed to bisync; changed-paths sync (FR-13) is gated on spike T-0.2.6. | PRD R4. |
| D-012 | 2026-11-11 | Planner | Added `CLAUDE.md` holding the Planner process so a model switch or new session resumes with the same rules. | Communication rule 4. |
| D-013 | 2026-11-11 | Planner, after stakeholder question | Three storage kinds. Live transfer progress: in memory, streamed over the event stream, never stored. Pending changes: plain journal file (unchanged). History (activity, past conflicts, errors): SQLite from v0.3, pure-Go driver, one file owned by the daemon; clients reach it only through the API. bbolt rejected (key-value only, no filtering/search). | The desktop app needs paging, filtering and search over history; the journal needs only append + replay and maximum crash safety. Supersedes the "no database" part of D-007 for history only. |
| D-014 | 2026-11-11 | Bezon | PRD approved; start the build. CloudFerry syncs with a dedicated folder it creates in iCloud Drive (FR-38). The desktop app has per-folder toggles for what syncs (FR-39). Connect the repo to GitHub. | Stakeholder message |
| D-015 | 2026-11-11 | Planner | Folder toggles are built as one sync unit (own bisync state) per switched-on top-level folder plus one for root files, not as one bisync with a changing filter file. Gated on spike T-0.2.10. Switching off never deletes in the cloud and keeps the local copy by default. | Changing bisync filters forces a full re-link, the riskiest operation; units make a toggle affect one folder only. |
| D-016 | 2026-11-11 | Planner (working defaults, Bezon has not answered) | Q1 use the existing `icloud:` remote from the user's rclone config. Q3 delete guard 25 %. Q4 conflict copies exist on both sides. Q5 trash 30 days local, iCloud's own Recently Deleted for remote. Q6 keep module path `github.com/bezon/cloudferry`. Q8 Nautilus extension in Python. Q11 ADP assumed off. Q7 (tray) deferred to v0.5. Q9: push to GitHub at the initial commit and at each approved milestone; no license file until Bezon picks one. Q10: graphify step skipped until installed. | Stakeholder said to start; these are the recommended answers and all are cheap to change before M-0.1. |
| D-017 | 2026-11-11 | Planner | Default local folder is `~/CloudFerry`, default remote folder `CloudFerry`. Config validation rejects a local path that is a mount point. | `~/iCloud` is currently a live `rclone mount` of `icloud:` (and `~/OneDrive` of `onedrive:`); a sync folder cannot be a mount. Bezon can switch to `~/iCloud` after retiring the mount. |

## Pending stakeholder decisions

PRD §9: Q7 (tray), Q9 (license, push cadence), Q10 (graphify) are still open; the rest run on D-016 defaults until Bezon says otherwise.
