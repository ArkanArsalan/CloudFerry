# Milestone report: fast path to the desktop app (steps A, B, C)

- **Date:** 2026-11-14. **Status:** all steps done; short QA passes after B and C both APPROVE. **Waiting for:** Bezon to try the app and the in-app setup on real iCloud.

## What works now

- **Desktop app** (`app/build/bin/cloudferry-app`, Wails v3, no extra system packages needed):
  - overall status, a card per folder (state, reason, last sync, pending, live progress), Sync now / Pause / Resume, Open folder, Open in iCloud;
  - live "Recent activity";
  - Conflicts screen: keep this version / that version / both, the discarded one goes to the trash;
  - Settings (read-only) with Edit config file;
  - tray icon (Open, Sync now, Pause all / Resume all, Quit); closing hides to the tray; single instance.
- **First-run setup in the app:** add a folder → Connect iCloud (Apple ID, password, 2FA) → preview → link. No terminal, no rclone setup; CloudFerry keeps its own rclone configuration. "Sign in again" when the login expires.
- **Daemon:** local API on a private socket (status, events, history, conflicts, trash, config, pause/resume, onboarding); starts without any config; notifications; login-expiry warning after 25 days; 90-day history (`cloudferry log`, `cloudferry watch`); `cloudferry trash list/restore/empty`; `cloudferry pause/resume`; `cloudferry login`.
- **Code structure:** Engine / Provider / Platform interfaces, enforced by an architecture test, ready for other clouds and OSes.

## QA

- Step B pass: APPROVE. Follow-ups fixed: the login password was on rclone's command line (also caught by the security review) and now goes only through stdin and CloudFerry's own 0600 file; pause clears a pending delete confirmation; history writes queued; a test timing race.
- Step C pass: APPROVE, no issues to fix (one optional URL-parsing hardening noted).
- Every commit verified by the Planner: format, vet (Linux and Windows), macOS build, full test suite, end-to-end suite, app build.

## Not verified (needs your real account and screen)

- The app's look, dark mode, tray icon, and the folder picker.
- Signing in to iCloud through CloudFerry (the 2FA step with rclone's non-interactive mode): the protocol is documented in `docs/spikes/icloud-login.md` but marked UNVERIFIED.
- How iCloud reports an expired login or network trouble.

## Known limits

- Settings are read-only in the app (edit the file, then restart).
- Embedded-browser sign-in (cookies) is not built; the app uses an Apple ID + password + 2FA form.
- CloudFerry's own rclone config is not yet encrypted with a keyring key (file is owner-only).
- Deferred until after this: folder toggles, changed-paths sync, fault-injection suite, Nautilus integration, packaging.

## Next (after your test)

Fix what your test finds; then, in an order you choose: Nautilus integration (status icons and right-click actions in Files), folder toggles, keyring encryption of the own rclone config, packaging (RPM/COPR).
