# CloudFerry: Product Requirements Document

> Carries your files between your cloud and your desktop, both ways.

| | |
|---|---|
| Status | **Approved by stakeholder 2026-11-11** |
| Version | 1.0 (2026-11-11) |
| Stakeholder | Arkan |
| Binary / module | `cloudferry` / `github.com/ArkanArsalan/CloudFerry` |
| Scope now | Fedora (GNOME, Nautilus) + iCloud Drive |

## 0. Environment check (2026-11-11)

| Component | Found | Verdict |
|---|---|---|
| Fedora | 45, Wayland, GNOME | OK |
| Go | 1.27.3 | OK |
| rclone | 1.75.2, `iclouddrive` backend present | OK (needs ≥ 1.69) |
| Nautilus | 51.1, `nautilus-extensions` 51.1 (extension API typelib `Nautilus-4.1`) | OK |
| nautilus-python | **not installed** (4.1.0-12 is in the Fedora repos) | Needed for v0.4: `sudo dnf install nautilus-python` |
| GNOME Shell | 51.1 | OK. No built-in tray, see Q7 |
| libsecret | 0.21.8 | OK |
| WebKitGTK | `webkit2gtk4.1` runtime present; `-devel`, `nodejs`, `npm` missing | Needed for v0.5: `sudo dnf install webkit2gtk4.1-devel nodejs npm` |
| systemd user session | running | OK |
| inotify watches | 273 988 max | OK |
| rclone remotes already configured | `icloud:`, `icloudphotos:`, `onedrive:` | See Q1. Tests never touch these |
| Graphify | **not found** (no `graphify` command, no `/graphify` skill in this session) | See Q10 |

Nothing blocks v0.1–v0.3. The Nautilus extension API on this machine was inspected directly; §6 is based on it.

## 1. Problem, goals, non-goals

### Problem
Arkan uses an iPhone with iCloud Drive and a Fedora laptop. Apple ships no iCloud client for Linux. `rclone mount` makes iCloud files visible on Fedora, but local adds, updates and deletes are not reliably synced back. Arkan wants true two-way sync that works in the background.

### Goals
- G1. A normal local folder (e.g. `~/iCloud`) stays in two-way sync with iCloud Drive with no manual steps.
- G2. A file is never silently lost: conflicts keep both versions, deletes are recoverable, mass deletes are stopped.
- G3. Sync state is visible where the user works: in Nautilus, per file and folder.
- G4. Survives the real world: offline periods, reboots, crashes, Apple login expiry.
- G5. Adding another cloud or OS later touches only that cloud's or OS's package.

### Non-goals (now)
- Other clouds and other OSes (seams only).
- On-demand / placeholder files (download on click). Every synced file is fully downloaded. Planned for v2.0 (D-046).
- iCloud Photos, shared-folder permissions, version history browsing.
- Accounts with Advanced Data Protection (unsupported by rclone's backend).
- Real-time push from iCloud. Remote changes arrive by polling.
- Selective sync UI (config-level filters only).

## 2. Users and use cases

One primary user: a Linux desktop user with an iPhone, comfortable with a terminal for setup but expecting sync to be invisible afterwards.

| ID | Use case | Expected behavior |
|---|---|---|
| UC-1 | Edit on laptop → appears on iPhone | Save in `~/iCloud`. Upload starts within ~10 s. Nautilus shows pending → syncing → synced. |
| UC-2 | Edit on iPhone → appears on laptop | The change lands locally within one poll interval (~2 min) plus transfer time. |
| UC-3 | Offline edits | Changes are journaled. When the network returns, sync resumes without user action. Changes made while the daemon was not running are also picked up at next start. |
| UC-4 | Conflict (same file edited on both sides between syncs) | Newest edit keeps the file name. The other version is kept next to it as a conflict copy. The user is notified and can pick a version. |
| UC-5 | Delete | A delete on one side propagates to the other. A file removed locally by sync goes to CloudFerry's local trash and can be restored within the retention period. A sync that would delete too much is stopped and asks. |
| UC-6 | Login expiry | Sync pauses (it never treats "cannot log in" as "cloud is empty"). The user gets a notification with a re-login action, and a warning a few days before the ~30-day expiry. |
| UC-7 | First link | Linking a folder that already has files to an iCloud folder that already has files merges both. Nothing is deleted on first link. |

## 3. Functional requirements

Status: **Now** = Fedora + iCloud scope. **Future** = seam only, not built. "Ms" = milestone that delivers it.

### 3.1 Sync core

| ID | Requirement | Status / Ms | Acceptance criteria |
|---|---|---|---|
| FR-1 | **Sync pairs in config.** A config file lists sync pairs: local folder ↔ provider + remote path, each with its own settings. | Now / v0.1 (one pair), v0.2 (many) | (a) Config at `$XDG_CONFIG_HOME/cloudferry/config.toml` loads and validates. (b) Rejected with a clear error: relative or missing local path, two pairs whose local paths overlap, a local path containing CloudFerry's state or trash dirs, unknown provider. (c) Defaults applied for debounce (5 s), poll (2 m), delete guard, trash retention (30 d). |
| FR-2 | **Recursive watcher.** Detect every create, write, delete, rename under a pair's local folder, including inside directories created after start. | Now / v0.1 | (a) An event for a file in a 5-level-deep, newly created directory is reported within 1 s. (b) Directory rename/move is reported and watches follow it. (c) On kernel queue overflow the watcher reports "unknown changes" and the syncer schedules a full sync; no event loss is silent. (d) Ignored patterns (FR-12) produce no events. (e) 10 000 directories are watched without error. |
| FR-3 | **Change journal.** Every watcher event is appended to a per-pair journal on disk before it counts as recorded. | Now / v0.1 | (a) Append-only; each entry fsynced (batched ≤ 100 ms). (b) After `kill -9` and restart, all acknowledged entries are still present and marked pending. (c) A torn final line is detected and skipped without losing earlier entries. (d) Entries are cleared only after a successful sync that *started after* the entry was written. (e) Journal is compacted so it does not grow without bound. |
| FR-4 | **Debounced push sync.** After local changes settle, run a two-way sync. | Now / v0.1 | (a) Sync starts 5 s (configurable) after the last change. (b) Under continuous changes a sync is forced after a max wait (default 60 s). (c) At most one sync per pair runs at a time. (d) Changes arriving during a sync trigger exactly one follow-up sync. |
| FR-5 | **Remote polling.** Periodically sync to pull remote changes. | Now / v0.1 | (a) Runs every 2 min (configurable) when idle. (b) Skipped while a sync is running; the timer restarts when it ends. (c) Interval backs off on repeated failure (FR-11). |
| FR-6 | **Catch-up sync.** Pick up changes made while the daemon was off or offline. | Now / v0.1 | (a) A sync runs at daemon start. (b) A file changed locally while the daemon was stopped reaches the remote after start, even though the watcher never saw it. (c) A sync runs when connectivity returns after an offline period. |
| FR-7 | **Conflict handling.** Newest edit wins; the loser is kept. | Now / v0.1 | (a) When a file changed on both sides, the newer version keeps the name; the older is kept as `name.conflict<N>.ext` beside it. (b) No conflict ever results in a version existing nowhere. (c) Each conflict is recorded (path, time, both versions) and is listed by `cloudferry status` (v0.1) and the API (v0.3). (d) Identical content on both sides is not a conflict. |
| FR-8 | **Delete guard.** Stop syncs that would delete too much. | Now / v0.1 | (a) If a sync would delete more than the threshold (default 25 % of files on either side, configurable) it aborts before deleting anything. (b) The pair enters a **blocked** state; no automatic retry bypasses the guard. (c) `cloudferry status` explains why and what would be deleted; only an explicit user command proceeds. (d) A missing or empty local folder (e.g. disk not mounted) or unlistable remote aborts the sync rather than propagating deletes (access-check marker). |
| FR-9 | **Local trash.** Anything a sync removes or overwrites locally is kept. | Now / v0.1 (kept), v0.2 (retention, restore) | (a) A file deleted or overwritten locally *by a sync* is moved to `$XDG_DATA_HOME/cloudferry/trash/<pair>/<run-time>/…`, preserving relative path. (b) `cloudferry trash list / restore / empty` work. (c) Entries older than retention (30 d default) are purged; purge never touches anything outside the trash dir. (d) If the trash dir is on a different filesystem from the sync folder, the move either completes as copy-then-delete or the sync aborts; a file is never deleted without its trash copy existing first. |
| FR-10 | **Safe first link and re-link.** | Now / v0.1 | (a) `cloudferry link` shows a dry-run summary (files to upload, to download, differing on both sides) and requires confirmation. (b) First link deletes nothing on either side; a file differing on both sides keeps both versions. (c) The daemon never performs a first link or a re-link (resync) on its own; if the engine demands one, the pair goes **blocked** and the user is told. |
| FR-11 | **Reliability.** | Now / v0.1 | (a) Failed syncs retry with exponential backoff (30 s → 30 min cap) and reset on success. (b) A sync interrupted by crash, reboot or kill recovers on the next run without user action and without data loss. (c) Stale engine lock files from a dead process are cleared safely. (d) Network-down is distinguished from other failures and shown as "offline". |
| FR-12 | **Ignore rules.** | Now / v0.1 | (a) Built-in ignores for editor/OS temp files (`.~lock.*`, `*.swp`, `.goutputstream-*`, `*.part`, `.DS_Store`, …). (b) Per-pair extra patterns in config. (c) The watcher and the engine use the same rule set. (d) Changing rules on a linked pair is detected and handled by a guided re-link, never silently. |
| FR-38 | **Dedicated cloud folder.** CloudFerry syncs with one folder it creates in iCloud Drive, not the whole drive. | Now / v0.1 | (a) A pair's remote path defaults to `Fedora Link` in the drive root (asked at setup, changeable; was `CloudFerry` until D-046). (b) `cloudferry link` creates the folder if it does not exist and says so. (c) Sync never lists, changes or deletes anything outside that folder; outside it only the user's own actions in the Cloud tab do (FR-45, D-070). (d) An empty remote path (whole drive) is rejected unless `allow_drive_root = true` is set. |
| FR-39 | **Folder toggles (selective sync).** The user chooses which top-level folders inside the dedicated folder sync to this computer. | Now / v0.2 (engine + CLI), v0.3 (API), v0.5 (app toggles) | Preceded by spike T-0.2.10. (a) The daemon lists the folders with on/off state. (b) Switching a folder off stops syncing it, deletes nothing in the cloud, and leaves the local copy unless the user chooses to remove it (then it goes to trash). (c) Switching a folder on runs the safe first-link flow for that folder only: nothing deleted, differing files keep both versions. (d) Toggling one folder does not re-link or disturb the others. (e) A new top-level folder created locally is switched on automatically; a new one in the cloud follows the pair's `new_folders` setting (default on). (f) Files directly in the root always sync. (g) **Home folders (D-046, v1.0):** a top-level folder of the home folder (e.g. `~/Documents`) can be switched on; it syncs two-way, in place, with `<dedicated folder>/<name>`. (h) From v1.0 a new folder present on one side only is switched on automatically (D-046). |
| FR-13 | **Changed-paths sync.** When only a few known local paths changed, avoid a full two-sided scan. | Now / v0.2 | Preceded by a spike (see R4): rclone's bisync does not accept `--files-from` from the caller. (a) A single small local edit is uploaded without listing the whole remote. (b) The result is indistinguishable from a full sync: the next full sync finds nothing to do and reports no conflict. (c) If the spike finds no safe way, this FR is re-scoped with the stakeholder; safety wins over speed. |

### 3.2 Interfaces and architecture seams

| ID | Requirement | Status / Ms | Acceptance criteria |
|---|---|---|---|
| FR-14 | **CLI.** `run`, `sync`, `status`, `link`, `service` in v0.1; `trash` in v0.2; `pause`, `resume`, `conflicts`, `auth`, `login` in v0.3. | Now | (a) `cloudferry run` runs the daemon in the foreground and exits cleanly on SIGTERM, finishing or safely aborting a running sync. (b) `cloudferry sync` triggers a sync and reports the result with a non-zero exit code on failure. (c) `cloudferry status` shows per-pair state, last sync, pending count, conflicts, errors. (d) From v0.3 every command except `run` goes through the IPC API. |
| FR-15 | **Background service.** | Now / v0.1 | (a) `cloudferry service install` writes and enables a systemd **user** unit; `uninstall` removes it. (b) Starts at login, restarts on failure, logs to the journal. (c) No root needed. |
| FR-16 | **Provider interface.** One implementation per cloud: auth status, login, sync, list changes. | Now / v0.2 | (a) iCloud provider implements it. (b) A generic rclone-backed provider exists as the base iCloud builds on. (c) No package outside `provider/icloud` mentions iCloud. (d) A test provider can be registered without changing the syncer. |
| FR-17 | **Engine interface.** The rest of the app talks to rclone only through it. | Now / v0.2 | (a) Subprocess implementation passes the engine contract test suite. (b) Only `engine/rclonecmd` executes `rclone` or knows its flags. (c) A fake engine drives syncer tests. |
| FR-18 | **Platform layer.** Service/autostart, notifications, credential store, file-manager integration, paths: one implementation per OS. | Now / v0.2 (Linux only) | (a) Interfaces in `platform`; Linux implementation in `platform/linux` behind build tags. (b) `GOOS=darwin` and `GOOS=windows` `go build ./...` succeed with stub implementations returning "not supported". |
| FR-19 | **Daemon API (IPC).** One local API for CLI, Nautilus extension and desktop app. | Now / v0.3 | (a) HTTP/JSON over a unix socket at `$XDG_RUNTIME_DIR/cloudferry/daemon.sock`, mode 0600, versioned under `/v1`. (b) Endpoints: daemon and pair status, per-file status (single and batch), sync now, pause/resume, conflicts list/resolve, auth status, trash, event stream. (c) Contract documented in `docs/API.md`; contract tests fail on undocumented changes. (d) A second daemon instance refuses to start. |
| FR-20 | **Per-file status.** The daemon knows each path's state: synced, syncing, pending, conflict, error (plus ignored). | Now / v0.3 | (a) State changes are emitted on the event stream within 500 ms. (b) A folder's state is the "worst" of its children. (c) Batch lookup of 1 000 paths answers in < 50 ms. |
| FR-21 | **Notifications.** | Now / v0.3 | Desktop notifications for: new conflict, delete guard tripped, auth problem, persistent sync failure. No notification for routine successful syncs. Rate limited. |
| FR-22 | **Auth status and expiry.** | Now / v0.3 | (a) Auth failures are recognised from engine output and put the pair in **auth-required**; syncing stops and nothing is deleted. (b) Session age is tracked; a warning fires 5 days before the ~30-day expiry. (c) `cloudferry auth status` reports state and days left. |
| FR-23 | **Credential storage.** | Now / v0.3 | (a) CloudFerry stores no Apple password in its own files. (b) Secrets it must hold go to the Secret Service (libsecret). (c) Option to keep the rclone config encrypted with its password in libsecret. (d) Config and state files are 0600. |
| FR-24 | **Pause / resume.** | Now / v0.3 | Pause stops new syncs (a running one finishes); the journal keeps recording; resume triggers a sync. Survives restart. |
| FR-37 | **History store and live progress.** | Now / v0.3 | (a) Every completed transfer, delete, conflict and error is recorded in a SQLite file in `$XDG_STATE_HOME/cloudferry/`, opened only by the daemon. (b) API: history with paging, type filter and name search. (c) Live transfer progress is emitted on the event stream at most once per second per file and is not stored. (d) History older than a retention period (default 90 d) is pruned. (e) A missing or corrupt history file never stops syncing: it is set aside and recreated. |

### 3.3 File manager, desktop app, packaging

| ID | Requirement | Status / Ms | Acceptance criteria |
|---|---|---|---|
| FR-25 | **Nautilus status indicators.** | Now / v0.4 | (a) Each file and folder inside a sync pair shows its state (§6). (b) Indicators update within 2 s of a state change without reloading the folder. (c) Nautilus never blocks on the daemon: with the daemon stopped or slow, browsing is unaffected and no indicators are shown. |
| FR-26 | **Nautilus right-click actions.** | Now / v0.4 | Inside a sync pair only: *Sync now*, *Show conflict versions* (only on files with conflicts), *Open in cloud (web)*, *Pause/Resume syncing* (folder background). Nothing is added outside sync pairs. |
| FR-27 | **Desktop app: tray and status.** | Now / v0.5 | Tray icon reflects overall state; menu has pause/resume, sync now, open folder, open app. See Q7 for GNOME tray. |
| FR-28 | **Desktop app: activity feed and progress.** | Now / v0.5 | (a) Live per-file transfer progress (name, direction, percent, speed) and overall sync progress, from the event stream. (b) History of uploads, downloads, deletes, conflicts and errors, with paging, filter by type and search by name, served by the daemon from the history store (FR-37). |
| FR-29 | **Desktop app: conflict resolver.** | Now / v0.5 | For each conflict: show both versions (size, time, origin), keep A / keep B / keep both. The discarded version goes to trash, not deleted. |
| FR-30 | **Desktop app: settings and folder toggles.** | Now / v0.5 | (a) Edit pairs, intervals, delete-guard threshold, retention; changes validated by the daemon. (b) A list of the cloud folders with a toggle each (FR-39); switching on shows the first-link preview, switching off asks whether to keep the local copy. |
| FR-31 | **Login helper.** | Now / v0.5 | (a) Sign in to iCloud in an embedded webview; cookies and trust token are written into CloudFerry's own rclone config automatically. (b) Expiry notification has a one-click re-login. (c) The password is never stored or logged by CloudFerry. Preceded by a feasibility spike (R1). |
| FR-41 | **Missing keyring key (D-064, #4).** | v1.0.1 | (a) If the key of the encrypted own rclone config is missing while the keyring works, the pair is in state `auth-required` (outcome `KeyMissing`) with "sign in again", one notification, and no retries. (b) Sign-in and sign-out then set the unreadable config aside as `rclone.conf.unreadable-<timestamp>` and continue; nothing is deleted at that moment, and set-aside files are removed 30 days later. (c) Each config file has its own keyring entry; the old shared entry keeps working and is never deleted. A locked keyring is never treated as a missing key. |
| FR-42 | **Start at login (D-066, #5).** | v1.1.0 | (a) The background service starts at login, on by default for new installs and upgrades. (b) A Settings switch turns it off and on; an explicit off survives upgrades and never stops the running daemon. (c) The test copy never changes the real service. |
| FR-43 | **OneDrive (D-067, #6).** | v1.1.0 | (a) Setup offers iCloud Drive or OneDrive; OneDrive signs in through the browser. (b) Settings switches the cloud; no file is deleted on either side and every folder that was on is checked again. (c) One cloud at a time per pair. (d) Existing iCloud setups are unchanged. Brings FR-33 forward for OneDrive only. |
| FR-44 | **Sign in again (D-068, #7).** | v1.1.0 | (a) Every sign-in, session or key error, in sync or any other operation, puts the pair in auth-required with a "Sign in again" button in the app and tray. (b) A locked keyring offers unlock and "Try again". (c) Every sign-in checks the account; a different or unknown one resets folders without deleting files. |
| FR-45 | **Cloud tab file actions (D-070, #8, spec `docs/specs/8-cloud-file-actions.md`).** | v1.1.0 | (a) Open, download, properties, selection. (b) New folder, upload, rename, move, copy, delete to the cloud's bin; nothing overwritten; synced folders and markers protected. (c) Upload edits of opened files, cut/paste, CLI. |
| FR-46 | **Google Drive (D-074, #10, spec `docs/specs/10-google-drive.md`).** | v1.1.0 | (a) Setup and the Settings cloud switch offer Google Drive as a third cloud; one cloud at a time per pair, switching deletes nothing. (b) Browser sign-in with rclone's built-in Google key; an optional own key (client ID and secret) can be set in Settings and is never shown or logged. (c) Google Docs, Sheets and Slides are not synced; the Cloud tab lists them with only "Open in Google Drive". (d) Two files with the same name in one folder stop that folder until one is renamed; nothing is deleted or renamed automatically. (e) Deletes go to the Google Drive bin. (f) My Drive only, no shared drives. (g) Shortcuts are not synced. Two folders with the same name at or above a synced folder refuse its check, first link and switch-on, and a full sync that lists them stops that folder. (h) Replaces the key part of (b), D-077: the user's own Google key is required and asked for before the first sign-in; rclone's shared key is never used. |
| FR-47 | **Tray icon at login (D-078, #11, spec `docs/specs/11-tray-at-login.md`).** | v1.1.0 | (a) With the FR-42 switch on, the tray icon appears at login and no window opens. (b) Off switches off both. (c) A change made in the desktop's own startup settings is respected. |
| FR-48 | **Update button (D-078, #12, spec `docs/specs/12-update-button.md`).** | v1.1.0 | (a) The app shows an Update button when a newer release exists; Settings can check at any time. (b) One click downloads, checks, installs and restarts, with visible progress; nothing is installed without a matching checksum. (c) Running work is waited for unless the user skips it. (d) After a failure or a refused password the old version keeps running and the reason is shown. (e) Settings, sign-ins and the start-at-login choice are kept. (f) Only the newest version is asked for, about once a day; nothing about the user is sent. |
| FR-49 | **Windows (D-079, #13, spec `docs/specs/13-windows.md`).** | v1.2.0 | (a) One installer for 64-bit Windows 10 and 11, without administrator rights, on the release page. (b) The same clouds, screens, safety rules and update button as on Linux. (c) Starts at login with the tray icon; the switch of FR-42 works. (d) Right-click actions on one file or folder inside synced folders (D-082); no status icons on files yet. (e) Folders managed by OneDrive or another cloud program, `AppData`, and hidden and system entries are never synced. (f) Uninstalling keeps the user's files. Brings FR-36 forward except the status icons. (g) Two items whose names differ only in capitals, in the cloud or between the PC and the cloud, stop their folder with a message that names both, as in FR-46 (d); the sync goes on once one is renamed. A changed file that another program holds open makes its folder wait until it is closed (D-084). |
| FR-40 | **Connect a cloud from the app, no manual rclone (D-035).** | Now / v0.3 (CLI `cloudferry login`, own rclone config), v0.5 (app onboarding) | (a) A first-time user connects iCloud entirely from CloudFerry: no terminal, no `rclone config`. (b) CloudFerry keeps its own rclone config, encrypted, with the key in libsecret; it never reads or writes the user's own rclone config unless the user chooses "use an existing rclone remote" (advanced). (c) After connecting, CloudFerry creates the dedicated cloud folder and runs the first-link preview (FR-10, FR-38). (d) On expiry, the same flow re-connects the account without losing the pair's sync state. (e) The packaged app works without the user installing rclone (v0.6). |
| FR-32 | **Packaging.** | Now / v0.6 | RPM (COPR) installs binary, user unit, Nautilus extension, icons. Flatpak for the desktop app if feasible (the daemon and Nautilus extension cannot live in a Flatpak sandbox). |
| FR-33 | More clouds through the generic rclone provider (Google Drive, OneDrive, Dropbox, WebDAV, S3). | Future | — |
| FR-34 | Embedded librclone engine. | Future | — |
| FR-35 | macOS: launchd, Finder Sync Extension, Keychain. | Future | — |
| FR-36 | Windows: startup task/service, Cloud Files API / Explorer, Credential Manager, named-pipe IPC. | Future | — |

## 4. Non-functional requirements

### 4.1 Data safety: invariants

These hold in every milestone. The code reviewer checks each change against them.

- **I1.** The daemon never runs a first link or re-link (bisync `--resync`) by itself.
- **I2.** An auth, network or listing failure is never interpreted as "the other side is empty".
- **I3.** Every file a sync deletes or overwrites locally goes to the local trash first.
- **I4.** The delete guard is bypassed only by an explicit user action for that one sync. (Fewer than 5 deletes never trip the guard: D-045, D-046 (d).)
- **I5.** At most one sync per pair at a time, across processes (lock), including CLI-triggered syncs.
- **I6.** A journal entry is cleared only by a successful sync that started after it was written.
- **I7.** CloudFerry deletes nothing outside the sync folders and its own state/trash dirs, except cloud items the user deletes in the Cloud tab, which go to the cloud's bin (D-070).
- **I8.** A conflict always leaves both versions on disk somewhere the user can find: by default the newer version stays in place and the older one is kept in CloudFerry's trash (D-051); with `conflicts = "keep-both"` both stay side by side.

### 4.2 Performance
- Idle daemon: < 1 % of one core averaged over 10 min, < 50 MB RSS (rclone runs excluded), with 10 000 dirs / 100 000 files watched.
- Local change → upload begins: ≤ 10 s (5 s debounce + start-up).
- Remote change → local: ≤ poll interval + transfer (≈ 2–3 min for a small file).
- Nautilus extension answers from cache; never a blocking call on Nautilus's main thread.

### 4.3 Reliability
- Retry with backoff; resume after reboot via systemd unit + journal + engine recovery.
- Daemon shutdown is clean within 45 s; a running rclone is signalled and waited for up to 35 s (it needs about 31 s to stop gracefully), then killed (D-028).
- Logs to stderr/journald, structured (`log/slog`), with a `--verbose` level that includes engine output.

### 4.4 Security
- Unix socket 0600 in `$XDG_RUNTIME_DIR`; same-user only.
- No secrets in logs. rclone config stays 0600; optional encryption with the key in libsecret.
- The rclone binary path is resolved once and configurable; never run through a shell.

### 4.5 Extensibility
- Adding a cloud = a new package under `provider/`. Adding an OS = a new package under `platform/`. Replacing rclone = a new package under `engine/`.
- A test enforces import rules between packages (v0.2).

### 4.6 Simplicity
- Standard library first. Planned dependencies: `fsnotify` (watcher), a TOML parser (config), `godbus` (notifications and Secret Service, v0.3), a pure-Go SQLite driver (history store, v0.3). Each new one is justified in DECISIONS.md.

## 5. Architecture

The full architecture, with sequence and state diagrams, the dedicated-folder and folder-toggle design, storage and API sketch, is in `docs/ARCHITECTURE.md`. This section is the summary.

```mermaid
flowchart LR
  subgraph Clients
    CLI[cloudferry CLI]
    NAUT[Nautilus extension<br/>Python, thin]
    APP[Desktop app<br/>Wails + React]
  end

  subgraph Daemon["cloudferry daemon (systemd user service)"]
    IPC[IPC server<br/>HTTP/JSON on unix socket]
    SYNCER[Syncer<br/>debounce, poll, single-flight,<br/>backoff, pair state machine]
    WATCH[Watcher<br/>recursive fsnotify]
    JRNL[(Change journal<br/>append-only)]
    STATUS[Status store<br/>per-file state, conflicts]
    TRASH[Trash<br/>retention, restore]
    PROV[Provider interface]
    ICLOUD[iCloud provider<br/>auth handling]
    GENERIC[Generic rclone provider]
    ENG[Engine interface]
    RCMD[rclone subprocess engine]
    PLAT[Platform interface<br/>service, notify, secrets, paths]
    LINUX[Linux: systemd, D-Bus,<br/>libsecret, XDG]
  end

  FS[(Local sync folder)]
  RCLONE[[rclone binary]]
  CLOUD[(iCloud Drive)]

  CLI --> IPC
  NAUT --> IPC
  APP --> IPC
  IPC --> SYNCER
  IPC --> STATUS
  IPC --> TRASH
  FS --> WATCH --> JRNL --> SYNCER
  SYNCER --> PROV
  SYNCER --> STATUS
  PROV --- ICLOUD
  ICLOUD --> GENERIC --> ENG
  ENG --- RCMD --> RCLONE --> CLOUD
  RCLONE --> FS
  RCLONE --> TRASH
  SYNCER --> PLAT
  PLAT --- LINUX
```

### 5.1 Components

- **Watcher.** fsnotify (inotify) has no recursive mode on Linux, so the watcher walks the tree, adds a watch per directory, and adds watches for directories as they appear (re-scanning a new directory to catch files created before the watch landed). Emits normalised events to the journal.
- **Journal.** One append-only JSON-lines file per pair in `$XDG_STATE_HOME/cloudferry/journal/`. It is the trigger for syncing, the source of "pending" status, and the crash-recovery record. It is *not* the source of truth for what differs between the two sides: the engine's own listing comparison is, which is why changes made while the daemon was off are still found (FR-6).
- **Syncer.** One goroutine per pair owning a small state machine: `idle → pending → syncing → idle`, plus `offline`, `auth-required`, `blocked` (needs the user), `paused`. Owns debounce, polling, backoff and journal acknowledgement.
- **Provider.** What a cloud is. Sketch:
  ```go
  type Provider interface {
      Name() string
      AuthStatus(ctx context.Context) (AuthStatus, error)
      Login(ctx context.Context, in LoginInput) error
      Sync(ctx context.Context, req SyncRequest) (SyncResult, error)
      ListChanges(ctx context.Context, since Cursor) ([]Change, Cursor, error)
  }
  ```
  The generic rclone provider implements this for any rclone remote. The iCloud provider embeds it and adds auth-error classification, session-age tracking and writing cookies/trust token.
- **Engine.** What rclone does for us, independent of how it is invoked:
  ```go
  type Engine interface {
      Bisync(ctx context.Context, req BisyncRequest) (BisyncResult, error)
      Probe(ctx context.Context, remote string) error // connectivity + auth
      List(ctx context.Context, remote, path string) ([]Entry, error)
      Version(ctx context.Context) (string, error)
  }
  ```
  `BisyncResult` carries typed outcomes (transfers, deletes, conflicts, and an error class: retryable, needs-relink, delete-guard, auth, offline), parsed from exit codes and rclone's JSON log. Nothing outside `engine/rclonecmd` sees a flag or an exit code.
- **Platform.** `ServiceManager`, `Notifier`, `SecretStore`, `Paths`, `FileManagerIntegration` (install/uninstall of the extension).
- **IPC.** HTTP/JSON over a unix socket using `net/http`; events as a server-sent stream. Chosen because the standard library covers server and client, and Python (Nautilus) and JS (Wails) can speak it without generated code.
- **Status store.** In-memory map of path → state, derived from journal (pending), running sync (syncing), results (synced/error) and the conflict registry. Persisted conflict registry only.
- **Trash.** The engine moves locally removed/overwritten files into a per-run trash directory; the trash package indexes, restores and purges.

### 5.2 Baseline engine invocation

Confirmed by spike T-0.1.2 on rclone 1.75.2 (`docs/spikes/bisync.md`); the full rules are decisions D-024 to D-028:

```
rclone bisync <local> <remote>:<path>
  --conflict-resolve newer --conflict-loser num --conflict-suffix conflict
  --suffix-keep-extension
  --max-delete <1..99> --check-access --check-filename .cloudferry-marker
  --backup-dir1 <data>/trash/<pair>/<run-id>
  --resilient --recover
  --create-empty-src-dirs --compare size,modtime
  --filters-file <rules> --workdir <state>/engine/<pair>/<unit>
  --use-json-log -v --stats 1s
```

rclone runs with a scrubbed environment (no inherited `RCLONE_*`). Outcomes are classified from log text plus exit code, because exit codes alone are ambiguous.

### 5.3 Package layout

```
cmd/cloudferry/            main, CLI commands
internal/config/           load, validate, defaults
internal/watcher/          recursive fsnotify
internal/journal/          append-only change journal
internal/syncer/           scheduling and pair state machine
internal/status/           per-file state, conflict registry
internal/trash/            index, restore, retention
internal/engine/           Engine interface, result types, fake
internal/engine/rclonecmd/ rclone subprocess implementation
internal/provider/         Provider interface, registry
internal/provider/rclone/  generic rclone-remote provider
internal/provider/icloud/  iCloud specifics (auth)
internal/platform/         interfaces
internal/platform/linux/   systemd, D-Bus notify, libsecret, XDG
internal/ipc/              API types, server, client
extensions/nautilus/       cloudferry.py + icons
app/                       Wails desktop app (v0.5)
packaging/                 systemd unit, RPM spec, Flatpak manifest
docs/                      PRD, TASKS, DECISIONS, CHANGELOG, API, reports/, spikes/
```

v0.1 already uses the `engine/rclonecmd` and `platform/linux` package locations with concrete types; v0.2 introduces the interfaces above them, so the refactor is moving nothing.

## 6. File-manager UX (Nautilus 51.1)

What the installed extension API (`Nautilus-4.1`) offers, checked on this machine:

| API | Present | Use |
|---|---|---|
| `InfoProvider.update_file_info` + `FileInfo.add_emblem` | yes | Status emblem on the file icon |
| `FileInfo.add_string_attribute` + `ColumnProvider` | yes | Optional "Sync status" list-view column |
| `FileInfo.invalidate_extension_info` | yes | Live refresh when the daemon reports a change |
| `MenuProvider.get_file_items` / `get_background_items` | yes | Right-click actions |
| `PropertiesModelProvider` | yes | "CloudFerry" section in Properties (stretch) |
| `LocationWidgetProvider` (banner on top of a folder) | **removed** in the GTK4 API | Not available; no in-folder banner |

The API exposes emblems, but whether and how Nautilus 51.1 *draws* them in grid and list view must be seen on screen. v0.4 starts with a spike (T-0.4.1) that needs `nautilus-python` installed. If emblems render poorly, the status column becomes the primary indicator and emblems are dropped.

### Status states

| State | Meaning | Emblem (own icon set, shipped) | Column text |
|---|---|---|---|
| Synced | Same on both sides | green check | Synced |
| Syncing | Being transferred now | blue arrows | Syncing… |
| Pending | Changed locally, waiting for debounce, network or pause | grey clock | Waiting to sync |
| Conflict | A conflict copy exists for this file | orange warning | Conflict |
| Error | Last sync failed for this path, or pair blocked / auth required | red cross | Error: reason |
| (none) | Outside any sync pair, ignored by rules, or daemon unreachable | no emblem | — |

Folders show the worst state among their descendants (error > conflict > syncing > pending > synced).

### Right-click actions

| Action | Where | Does |
|---|---|---|
| Sync now | File, folder, folder background | Triggers an immediate sync of the pair |
| Show conflict versions | Files in Conflict state, and conflict copies | Selects the versions in Nautilus (v0.4); opens the resolver in the desktop app (v0.5) |
| Open in cloud (web) | File, folder | Opens iCloud Drive on icloud.com. iCloud has no stable per-file web link, so this opens the Drive page; the provider supplies the URL, so other clouds can deep-link |
| Pause / Resume syncing | Folder background | Toggles pause for the pair |

Items are grouped under one "CloudFerry" submenu and appear only inside sync pairs.

## 7. Risks and mitigations

| ID | Risk | Mitigation |
|---|---|---|
| R1 | **Apple auth breaks.** HTTP 400 / invalid session token reported since Dec 2025; workaround is cookies + trust token from a browser login. Sessions expire about every 30 days. All of this is outside our control and may change again. | Auth lives only in `provider/icloud`. Auth errors pause sync, never delete (I2). Expiry warning (FR-22). Login helper (FR-31) after a spike on whether the embedded webview's cookies are reachable; fallback is a documented manual flow and `cloudferry login` wrapping `rclone config reconnect`. The stakeholder validates on the real account each milestone. |
| R2 | **Advanced Data Protection** accounts cannot be used. | Documented non-goal; detected and reported as a clear error if the login response indicates it. |
| R3 | **bisync edge cases:** needs `--resync` on first run and after some failures; resync can resurrect deleted files or, with wrong settings, overwrite; filter changes force a resync; interrupted runs. | I1 (never auto-resync), FR-10 guided link with dry-run, `--resilient --recover`, access-check marker, delete guard, local trash. Spike T-0.1.2 pins down real behaviour on rclone 1.75.2 before syncer code is written. End-to-end tests run real rclone against local directories. |
| R4 | **bisync does not take `--files-from`**, so "sync only changed paths" cannot be a flag. A side-channel `rclone copy` of changed paths risks disagreeing with bisync's saved listings. | Spike T-0.2.6 before any implementation; FR-13(b) requires equivalence with a full sync; fall back to full bisync if not provably safe. |
| R5 | **Remote polling cost.** The iCloud backend has no change feed in rclone; each poll lists the remote tree. Slow on large drives; possible throttling. | Poll interval configurable with backoff; measure on the real account at the v0.1 milestone; consider syncing a subfolder (Q2); `ListChanges` seam allows a cheaper custom check later. |
| R6 | **Large initial sync:** everything is downloaded (no placeholders); disk space; hours of transfer; interruption. | Dry-run preview with sizes before linking; free-space check; resumable; progress in `status`. |
| R7 | **Name differences:** iCloud is case-insensitive and normalises Unicode; Linux is neither. `Report.txt` and `report.txt` collide. | Detect collisions locally before sync and mark them Error rather than letting one overwrite the other; test cases for unicode and case. |
| R8 | **Files changing while being uploaded** (large saves, editors writing temp files). | Debounce; ignore rules for temp files; rclone aborts a transfer whose source changed, and the next sync retries. |
| R9 | **Nautilus extension API changes** between GNOME releases. | Extension is a thin Python file with all logic in the daemon; version check at load; a failure disables indicators, never sync. |
| R10 | **GNOME has no tray.** Tray icons need the AppIndicator shell extension. | Q7. The app works without a tray; notifications and Nautilus carry status. |
| R11 | **Wails:** tray support and webview cookie access differ between Wails v2 and v3. | Spike T-0.5.1 decides the version; the app is only an IPC client, so swapping toolkits costs little. |
| R12 | **Existing rclone setup.** The machine has live `icloud:`, `icloudphotos:`, `onedrive:` remotes and possibly an rclone mount. | Tests use a private rclone config in a temp dir and can never see these remotes. The sync folder must not be a mount point (validated). |

## 8. Milestones

| Ms | Name | Delivers | FRs |
|---|---|---|---|
| v0.1 | Core daemon | Config, recursive watcher, journal, debounced bisync + polling, safe first link into a dedicated cloud folder, delete guard, conflict copies, basic local trash, CLI (`run`, `sync`, `status`, `link`, `service`), systemd user service | 1–12, 14, 15, 38 |
| v0.2 | Foundation | Provider/Engine/Platform interfaces, multi-pair, folder toggles (after spike), trash retention + restore, changed-paths sync (after spike), fault-injection test suite | 9, 13, 16–18, 39 |
| v0.3 | Daemon API | Unix-socket IPC, per-file status, live progress + history store, CLI on the API, notifications, auth-expiry detection, credential storage, pause/resume | 19–24, 37 |
| v0.4 | Nautilus | Status indicators, right-click actions | 25, 26 |
| v0.5 | Desktop app | Tray, activity feed, conflict resolver, settings, webview login | 27–31 |
| v0.6 | Packaging | RPM spec, tarball, install docs (Flatpak: not for now) | 32 |
| v1.0 | Public release (last milestone, D-043) | Fixes from real-iCloud tests, stakeholder answers applied, license, COPR build, GitHub release | all, 32 |
| Future | | Embedded librclone, more clouds, macOS, Windows | 33–36 |

Two changes from the brief, both for safety, both small: the guided first link (FR-10) and the raw local trash (FR-9a) are in v0.1 rather than later, because v0.1 is the first version tested against the real iCloud account.

Tasks: `docs/TASKS.md`.

## 9. Open questions for the stakeholder

**Status 2026-11-11:** PRD approved; build started. Q2 is answered (dedicated cloud folder, FR-38; folder toggles, FR-39). The other questions run on the recommended answers as working defaults (DECISIONS D-016); any of them can still be changed.

Recommended answer first in each. Q1–Q5 affect v0.1.

- **Q1. Which rclone config?** (a) *Recommended:* use your existing `~/.config/rclone/rclone.conf` and the `icloud:` remote by name; CloudFerry only reads it until the login helper (v0.5). (b) A separate CloudFerry-owned rclone config, which means logging in again.
- **Q2. What syncs where?** Local folder `~/iCloud` ↔ the whole iCloud Drive root, or one subfolder? Roughly how big is your iCloud Drive (GB, number of files)? Everything in scope is downloaded. Is `~/iCloud` currently an rclone mount point? If so, the sync folder needs a different path or the mount must go.
- **Q3. Delete guard threshold.** *Recommended:* stop when a sync would delete more than 25 % of files (rclone's default is 50 %). Alternative: also an absolute cap (e.g. 100 files).
- **Q4. Conflict copies sync to iCloud too.** The losing version is renamed `name.conflict1.ext` and exists on both sides, so you also see it on the iPhone. *Recommended:* accept; it is rclone's native behaviour and keeps both sides identical. Alternative: keep losers only in the local trash (more custom logic).
- **Q5. Trash.** Local retention 30 days? Should files deleted *from iCloud* by a laptop-side delete also be kept in a remote trash folder, or is iCloud's own "Recently Deleted" enough? *Recommended:* 30 days local, rely on iCloud for remote.
- **Q6. Module path.** You specified `github.com/ArkanArsalan/CloudFerry`, but the repo is `github.com/ArkanArsalan/CloudFerry`. `go install` only works if they match. *Recommended:* keep your path for now (it only matters for `go install` by others); change before v0.6 if the repo stays where it is.
- **Q7. Tray on GNOME.** GNOME shows no tray icons without the AppIndicator extension (`gnome-shell-extension-appindicator`). Install it for v0.5, or should the app be a normal window with notifications only?
- **Q8. Nautilus extension language.** *Recommended:* Python via `nautilus-python` (one small file, needs `sudo dnf install nautilus-python`). Alternative: C (no Python dependency, more build and packaging work).
- **Q9. Git and GitHub.** One commit per task locally is in your brief. When should I push to GitHub: after every task, or only after you approve a milestone? Which license (MIT recommended, matching rclone)?
- **Q10. Graphify.** I could not find it on this machine (no `graphify` command, no `/graphify` skill). Please install it or tell me where it is; until then I skip that step and say so in milestone reports.
- **Q11. Advanced Data Protection** is off on your Apple account, correct?
