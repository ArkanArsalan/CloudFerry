# CloudFerry: Changelog

One line per completed task, newest last.

- 2026-11-11 P-0: Created subagents (go-developer, qa-tester, code-reviewer) and CLAUDE.md with the Planner process.
- 2026-11-11 P-1: Environment check; wrote PRD draft, TASKS, DECISIONS. Awaiting stakeholder approval.
- 2026-11-11 P-1: Added FR-37 (history store in SQLite, live progress in memory), tasks T-0.3.11–12, decision D-013.
- 2026-11-11 P-1b: PRD approved. Added docs/ARCHITECTURE.md, FR-38 (dedicated cloud folder), FR-39 (folder toggles) and their tasks; decisions D-014–D-017; repo connected to GitHub.
- 2026-11-11 T-0.1.1: Repo scaffold (go.mod, stdlib CLI with `version`/`help`, 14 package dirs with boundary comments, Makefile, .gitignore, README). 3 rounds; QA pass, review APPROVE. Decisions D-018–D-020.
- 2026-11-12 T-0.1.3: Config loading and strict validation (TOML), XDG dirs, mount-table sync-folder check. 3 rounds + approved fixes; QA pass, review APPROVE. Decisions D-021–D-023.
- 2026-11-12 T-0.1.2: Bisync spike with reviewed and corrected findings, 32 isolated scripts and evidence. Decisions D-024–D-028. Process change D-029 (one qa-reviewer agent, scoped testing).
- 2026-11-12 T-0.1.5: Recursive watcher (fsnotify), overflow reporting, ignore rules, no symlink or mount crossing. 1 round; qa-reviewer APPROVE.
- 2026-11-12 T-0.1.4: Change journal (append-only, group commit, crash-safe replay, mark/ack, compaction, single-writer lock, durable damage record). Approved after fixes.
- 2026-11-13 T-0.1.6: rclone runner (fixed bisync command, scrubbed environment, per-run trash dir, typed outcomes, filter file with marker). 1 round + small fixes; qa-reviewer APPROVE.
- 2026-11-13 T-0.1.7: Syncer (debounce, max wait, poll, start-up sync, single flight, mark/ack, backoff, blocked states that wait for the user) and watcher hardening. 1 round + one fix.
- 2026-11-13 T-0.1.8: Safe first link (preview, confirmed apply, local copies renamed so both versions are kept, resync path2 with trash). 1 round + one fix.
- 2026-11-13 T-0.1.10: CLI commands link, run, sync, status; runtime safety checks on the resolved folder; per-pair lock and state files. 1 round + small fixes. First-test guide docs/TESTING-v0.1.md.
- 2026-11-13 T-0.1.9: Stale rclone lock clearing, version-gated automatic listing repair (max 3), permanent errors block, delete-guard file list in status. Process D-032: QA/review once per milestone.
- 2026-11-13 T-0.1.11: systemd user service (cloudferry service install/uninstall/status); touches only its own marked unit.
- 2026-11-13 T-0.1.12: End-to-end tests for UC-1..5 and UC-7 in test/e2e (real binary, real rclone, local remote); README quickstart.
- 2026-11-14 M-0.1: v0.1 milestone QA+review (all invariants enforced); fixed stale-lock PID format (blocker), unknown errors now retry, failed link can be retried, ignore-list change refused, clearer messages (D-034). Milestone report docs/reports/M-0.1.md.
- 2026-11-14 D-035: public version connects iCloud from the app with a CloudFerry-owned rclone config; FR-40 and tasks T-0.3.14, T-0.3.15 added.
- 2026-11-14 A1: Engine/Provider/Platform seams + import-rule test (no behaviour change).
- 2026-11-14 A2: trash list/restore/empty, hourly retention purge; docs/API.md written.
- 2026-11-14 B1: daemon API on a unix socket; pause/resume; CLI uses the API.
- 2026-11-14 B2: event stream with progress, SQLite history (modernc.org/sqlite, +6.6 MB binary), conflicts and trash in the API, cloudferry log and watch.
- 2026-11-14 B3: desktop notifications (gdbus), login-expiry warning, auth status, cloudferry login with a CloudFerry-owned rclone config (own-config mode; advanced mode unchanged); login spike notes.
- 2026-11-14 M-B: quick QA over steps A+B: APPROVE; fixed login password exposure in argv (security review), pause clears a pending delete confirmation, history writes queued, stale-lock test race.
- 2026-11-14 C1: desktop app preview (Wails v3, React): status cards, sync now, pause/resume, live activity, tray menu, hide to tray; public api package for clients.
- 2026-11-14 C3a: conflict resolver (keep original / copy / both; discarded version to trash), read-only settings, open folder / open in iCloud / edit config in the app.
- 2026-11-14 C3b: in-app onboarding: daemon starts without config; add a folder, connect iCloud (Apple ID, password, 2FA) and first link with preview through the API; Sign in again; pairs added and linked without a restart.
- 2026-11-14 M-C: quick QA over step C: APPROVE. Fast path to the desktop app complete; report docs/reports/M-C.md.
- 2026-11-14 T-0.2.10: folder-toggles spike done; design accepted (D-040).
- 2026-11-14 T-0.2.11: sync units engine (whole mode unchanged; units mode runs folders one by one).
- 2026-11-14 T-0.2.12 + T-0.3.13: folder toggles API and `cloudferry folders` (enable, on, off).
- 2026-11-14 T-0.5.9: Folders screen in the app (toggles, preview, keep or trash local copy).
- 2026-11-14 M-FT: folder toggles milestone, QA APPROVE (5 safety tests added).
- 2026-11-14 T-0.3.4: per-file status API and files event.
- 2026-11-14 T-0.4.2–4: Nautilus extension core (emblems, status column, live refresh).
- 2026-11-14 T-0.4.5–7: Nautilus right-click menu, `cloudferry integration`, v0.4 checklist.
