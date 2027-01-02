# CloudFerry: Architecture

Companion to `docs/PRD.md` (requirements) and `docs/DECISIONS.md` (why). This file is the map of how the pieces fit. It is updated at the end of each milestone.

## 1. The idea in one picture

A background daemon keeps a normal local folder and a dedicated folder in the cloud identical. Everything else (CLI, Nautilus, desktop app) is a client that asks the daemon.

```mermaid
flowchart LR
  subgraph Laptop["Fedora laptop"]
    FOLDER["~/Fedora Link<br/>(normal local folder)"]
    DAEMON["cloudferry daemon"]
    CLI["CLI"]
    NAUT["Nautilus extension"]
    APP["Desktop app"]
  end
  subgraph Apple["iCloud Drive"]
    REMOTE["Fedora Link/<br/>(dedicated folder,<br/>created at first link)"]
    OTHER["everything else<br/>(never touched)"]
  end
  PHONE["iPhone<br/>Files app"]

  FOLDER <--> DAEMON
  DAEMON <-->|rclone bisync| REMOTE
  PHONE <--> REMOTE
  CLI --> DAEMON
  NAUT --> DAEMON
  APP --> DAEMON
```

- CloudFerry only ever reads and writes inside the dedicated cloud folder (FR-38). The rest of iCloud Drive is out of reach by construction: the remote path of the pair is that folder.
- Inside the dedicated folder, the user chooses which subfolders sync to this computer (FR-39).

## 2. Components

```mermaid
flowchart TB
  subgraph Clients
    CLI[cloudferry CLI]
    NAUT[Nautilus extension<br/>Python, thin]
    APP[Desktop app<br/>Wails + React]
  end

  subgraph Daemon["cloudferry daemon (systemd user service)"]
    IPC[IPC server<br/>HTTP/JSON on unix socket<br/>+ event stream]

    subgraph Core
      WATCH[Watcher]
      JRNL[(Journal file)]
      SYNCER[Syncer<br/>one per pair]
      SEL[Folder selection<br/>sync units]
      STATUS[Status store<br/>in memory]
      HIST[(History<br/>SQLite)]
      TRASH[Trash]
    end

    subgraph Seams
      PROV[Provider]
      ENG[Engine]
      PLAT[Platform]
    end

    ICLOUD[provider/icloud]
    ONED[provider/onedrive]
    GDRV[provider/gdrive]
    GEN[provider/rclone]
    RCMD[engine/rclonecmd]
    LINUX[platform/linux]
    WINP[platform/windows]
  end

  FS[(Local sync folder)]
  RCLONE[[rclone binary]]
  CLOUD[(iCloud Drive)]

  CLI & NAUT & APP --> IPC
  IPC --> SYNCER & STATUS & HIST & TRASH & SEL
  FS --> WATCH --> JRNL --> SYNCER
  SEL --> SYNCER
  SYNCER --> PROV
  SYNCER --> STATUS & HIST
  PROV --- ICLOUD --> GEN --> ENG
  ENG --- RCMD --> RCLONE
  RCLONE <--> CLOUD
  RCLONE <--> FS
  RCLONE --> TRASH
  SYNCER --> PLAT --- LINUX & WINP
```

| Component | Package | Job | Knows about |
|---|---|---|---|
| Watcher | `internal/watcher` | Recursive fsnotify; turns kernel events into change records; signals overflow | filesystem only |
| Journal | `internal/journal` | Append-only record of local changes; survives crashes; cleared only after a successful sync | files only |
| Syncer | `internal/syncer` | Per-pair state machine: debounce, poll, single-flight, backoff, blocked/auth/offline states | Provider, Journal, Status |
| Folder selection | `internal/syncer` (units) | Which subfolders of the pair sync; turns the selection into sync units | config, Provider |
| Status store | `internal/status` | Per-file state and live transfer progress, in memory; conflict registry | — |
| History | `internal/history` | Past transfers, deletes, conflicts, errors in SQLite; paging, filter, search | — |
| Trash | `internal/trash` | Index, restore, retention purge of files removed locally by a sync | files only |
| Provider | `internal/provider/...` | What a cloud is: auth, login, sync, list folders and changes | Engine |
| Engine | `internal/engine/...` | How bytes move: bisync, probe, list. Today a `rclone` subprocess | rclone |
| Platform | `internal/platform/...` | OS services: autostart, notifications, secrets, paths, file-manager install | the OS |
| IPC | `internal/ipc` | The one API for all clients | Core |
| Config | `internal/config` | Load, validate, defaults | — |
| App updater | `app/internal/update` | In the app, not in the daemon: finds a newer GitHub release, downloads and checks it, has the package manager install it, restarts service and app (D-078) | GitHub, package managers |

## 3. The three seams

Rule: code above a seam never names what is below it. A test enforces the import rules (T-0.2.9).

```mermaid
flowchart LR
  SYNCER[Syncer] --> P{{Provider}}
  P --> ICLOUD[icloud] --> GEN[generic rclone provider]
  P --> OD[onedrive] --> GEN
  P --> GD[gdrive] --> GEN
  GEN --> E{{Engine}}
  E --> RCMD[rclone subprocess]
  E -.future.-> LIB[embedded librclone]
  E -.future.-> NATIVE[custom client]
  SYNCER --> PL{{Platform}}
  PL --> LINUX[linux: systemd, D-Bus, libsecret, Nautilus]
  PL -.future.-> MAC[darwin: launchd, Keychain, Finder Sync]
  PL --> WIN[windows: Run key, Credential Manager, Explorer menu]
```

```go
// What a cloud is (internal/provider). Moving bytes is the Engine's job.
type Provider interface {
    Name() string                          // "icloud", "onedrive", "gdrive", "rclone"
    Dest(remote, remotePath string) string // "remote:path"
    WebURL(remotePath string) string       // "Open in cloud (web)"; "" if none
    AuthHelp() string                      // how to log in again when AuthRequired
    Label() string                         // name shown to the user
    AuthFlow() string                      // "apple_id", "browser" or "" (no in-app sign-in)
    BackendType() string                   // rclone backend type
    SessionMaxAge() time.Duration          // 0: no fixed end
    AccountKey() string                    // config key that identifies the account
    ExtraIgnores() []string                // names the cloud cannot store
}
func Get(name string) (Provider, bool)
func Names() []string

// How bytes move (internal/engine). Nothing outside engine/rclonecmd sees an
// rclone flag or exit code. Result carries a typed Outcome (OK, Retryable,
// Offline, AuthRequired, DeleteGuard, LockHeld, AccessCheckFailed, NotLinked,
// NeedsRepair, NeedsRelink, Fatal); the syncer reacts to it, never to text.
type Engine interface {
    Sync(ctx context.Context, req Request) (Result, error)
    PreviewLink(ctx context.Context, req LinkRequest) (Preview, error)
    ApplyLink(ctx context.Context, req LinkRequest, p Preview) (Result, error)
    RepairListings(workDir string) error
    RepairSupported(ctx context.Context) bool
    Version(ctx context.Context) (string, error)
    ConfigFile(ctx context.Context) (string, error)
}

// What the OS provides (internal/platform). The implementation registers
// itself from an init in its own package (platform/linux); Current() returns
// a stub whose methods return ErrUnsupported when none is registered.
type Platform interface {
    Dirs() (Dirs, error)
    CheckSyncDir(path string) error
    InnerMounts(path string) ([]string, error)
    FSType(path string) (string, error)
    Service() (ServiceManager, error)
}
type ServiceManager interface {
    Install(binary string) error; Uninstall() error; Status() (string, error)
    SetEnabled(bool) error; IsEnabled() (bool, error) // start at login, never --now (FR-42)
    Managed() bool                                    // this process is cloudferry.service
    Refresh(binary string) (bool, error)              // rewrite the unit after an update; enable and start nothing
    SetTrayAutostart(bool) error; RemoveTrayAutostart() error // tray icon at login: XDG autostart entry (FR-47)
}
func Current() Platform
```


## 4. What happens when you save a file

```mermaid
sequenceDiagram
  actor U as You (Word / LibreOffice)
  participant FS as Local folder
  participant W as Watcher
  participant J as Journal
  participant S as Syncer
  participant R as rclone bisync
  participant C as iCloud
  participant N as Nautilus / app

  U->>FS: Save report.docx
  FS-->>W: write, rename events
  W->>J: append + fsync
  J-->>S: pending
  S-->>N: report.docx = pending
  Note over S: wait 5 s of quiet (max 60 s)
  S->>R: start (one at a time per pair)
  S-->>N: syncing + live progress
  R->>C: upload report.docx
  R-->>S: result (typed)
  alt success
    S->>J: clear entries older than sync start
    S-->>N: synced
  else failure
    Note over S: entries stay pending, retry with backoff
    S-->>N: error / offline / auth-required
  end
```

The other direction: every poll interval (2 min) the syncer runs the same sync; rclone finds what changed in the cloud and downloads it. Files it replaces or removes locally go to the trash first.

## 5. Pair state machine

```mermaid
stateDiagram-v2
  [*] --> Unlinked
  Unlinked --> Idle: cloudferry link (user confirms dry-run)
  Idle --> Pending: local change
  Pending --> Syncing: debounce elapsed
  Idle --> Syncing: poll timer / start-up / Sync now
  Syncing --> Idle: success
  Syncing --> Pending: changes arrived during sync
  Syncing --> Backoff: retryable error
  Backoff --> Syncing: timer
  Syncing --> Offline: no network
  Offline --> Syncing: network back
  Syncing --> AuthRequired: login expired
  AuthRequired --> Syncing: re-login
  Syncing --> Blocked: delete guard / needs re-link
  Blocked --> Syncing: explicit user action only
  Idle --> Paused: pause
  Paused --> Syncing: resume
```

`Blocked` and `AuthRequired` never leave by themselves. That is how invariants I1, I2 and I4 are enforced structurally rather than by scattered checks.

## 6. Dedicated cloud folder and folder toggles

**Sign-in and accounts (FR-43, FR-44).** The Apple ID flow and the browser flow (rclone serves OAuth on 127.0.0.1:53682, one per daemon) end in the same account check: the sync records belong to one account (a hash in the pair state). Before another or unknown account may sync, folder pairs are switched off and checked again and whole pairs are linked again; records are moved aside, never deleted. While a sign-in may have changed the account the pair is marked `account_unchecked` and nothing syncs, also after a crash. Switching the cloud of the home pair signs out, rewrites only the `provider` line of the config and uses a remote of its own (`cf-<pair>.onedrive`, `cf-<pair>.drive`).

**Google Drive (FR-46, D-074, D-076).** The provider is `gdrive`, rclone's backend type is `drive`, and it only works with CloudFerry's own sign-in. That sign-in writes `skip_gdocs`, `use_trash`, `skip_shortcuts` (My Drive only: a shortcut can lead into other people's folders) and `root_folder_id` into the remote's section. rclone already gets the first three with its first `config create` or `config update` call, so a saved token never lies in a section without them. `root_folder_id` is the account key. It comes from the line rclone logs when it looks up the My Drive root. The Cloud tab alone lists with `--drive-skip-gdocs=false` (`cmd/cloudferry/cloudgdocs.go`), so Google documents show up there and nowhere else. The user's own Google key lives in the same section (`cmd/cloudferry/providerkey.go`). Only a flag is kept in the pair state. The file `rclone.conf.generation` changes whenever the config is set aside (D-064), so that flag cannot outlive the key. A folder's own run cannot see a sibling with its name, so before a check, a first link or a switch-on the runner lists one level per part of the cloud path (`rclonecmd/twin.go`), and a full folder-mode sync compares the names in the top-level listing it already makes. iCloud and OneDrive pairs get neither.

**Two items with the same name.** rclone logs a line when it meets them and then acts on one. The engine turns that line into the outcome `DuplicateNames`, for syncs, checks and first links, only on clouds that allow such names. The folder stops as after a delete-guard stop. The outcome ranks below every other failure, so a passing network error in another folder keeps its retry.

**Dedicated folder (FR-38).** A pair's remote path is one folder in iCloud Drive, default `Fedora Link`. `cloudferry link` creates it if missing (`Provider.EnsureRoot`). An empty remote path (whole drive) is rejected unless the config sets `allow_drive_root = true`.

**Folder toggles (FR-39).** The top-level folders inside the dedicated folder can be switched on or off per computer:

```
iCloud Drive/Fedora Link/          ~/Fedora Link/
  Documents/   [on]      <->        Documents/
  Photos/      [off]                (not on this computer)
  Work/        [on]      <->        Work/
  notes.txt    (root files: on)     notes.txt
```

Design: each switched-on folder is its own **sync unit** with its own bisync state, plus one unit for files directly in the root.

```mermaid
flowchart LR
  PAIR[Pair: ~/Fedora Link ↔ icloud:Fedora Link] --> U0[unit: root files]
  PAIR --> U1[unit: Documents]
  PAIR --> U2[unit: Work]
  PAIR -. off .-> U3[Photos: no unit]
```

Why units rather than one bisync with a filter file: bisync requires a full re-link (`--resync`) whenever its filters change, and re-links are the riskiest operation we have. With units, switching a folder on is a first link of that folder alone (dry-run, nothing deleted), and switching it off just stops its unit. Other folders are not disturbed. Spike T-0.2.10 confirms this against real rclone before it is built.

Rules:
- Switching **off** never deletes anything in the cloud. The local copy stays unless the user picks "remove from this computer", which moves it to the trash.
- Switching **on** runs the safe first-link flow for that folder.
- A new folder created locally at the top level is switched on automatically (otherwise it would silently not sync). A new folder appearing in the cloud follows the pair's `new_folders` setting (default: on).
- The daemon owns the selection; the app's toggles call the API. The CLI can do the same (`cloudferry folders`).

**Cloud tab actions (FR-45, #8).** The only way CloudFerry reads or writes outside the cloud folder, and only when the user asks. The daemon runs them with the same `rclonecmd.Runner` and isolated config: `cmd/cloudferry/cloudscope.go` decides what is locked and where a synced copy is, `cloudjobs.go` runs transfers (one per pair, in memory, `.part` files recorded in `$XDG_STATE_HOME/cloudferry/cloudparts`), opened copies live in `$XDG_CACHE_HOME/cloudferry/open`. The app only calls the API; the bridge opens only paths inside the pair's local folder or results of an `open` job.

## 7. Storage

| What | Where | Format | Why this format |
|---|---|---|---|
| Config | `~/.config/cloudferry/config.toml` | TOML | hand-editable, comments |
| Journal (pending changes) | `~/.local/state/cloudferry/journal/<pair>.jsonl` | append-only JSON lines | simplest thing that survives a crash |
| Engine state (bisync listings, locks) | `~/.local/state/cloudferry/engine/<pair>/<unit>/` | rclone's own | owned by rclone |
| Pair state (linked, blocked, paused, selection) | `~/.local/state/cloudferry/state.json` | JSON, atomic rename | tiny, rarely written |
| History | `~/.local/state/cloudferry/history.db` | SQLite (v0.3) | paging, filter, search for the app |
| Live progress, per-file status | memory | — | derived; rebuilt on start |
| Trash | `~/.local/share/cloudferry/trash/<pair>/<run-time>/…` | plain files | restorable with `cp` if all else fails |
| Socket | `$XDG_RUNTIME_DIR/cloudferry/daemon.sock` | 0600 | same-user only |

Clients never open these files. They ask the daemon.

## 8. Client API (v0.3)

HTTP/JSON over the unix socket, under `/v1`. Full contract will live in `docs/API.md`.

| Area | Endpoints (sketch) |
|---|---|
| Status | `GET /status`, `GET /pairs`, `GET /events` (stream: state, progress, conflicts) |
| Files | `GET /files/status?path=`, `POST /files/status` (batch) |
| Actions | `POST /sync`, `POST /pause`, `POST /resume` |
| Folders | `GET /pairs/{id}/folders`, `PUT /pairs/{id}/folders/{name}` (on/off) |
| Conflicts | `GET /conflicts`, `POST /conflicts/{id}/resolve` |
| History | `GET /history?type=&q=&before=` |
| Trash | `GET /trash`, `POST /trash/restore`, `DELETE /trash` |
| Auth | `GET /auth`, `POST /auth/login` |

## 9. Package layout

```
cmd/cloudferry/            main, CLI commands
internal/config/           load, validate, defaults
internal/watcher/          recursive fsnotify
internal/journal/          append-only change journal
internal/syncer/           pair state machine, sync units, scheduling
internal/status/           per-file state, progress, conflict registry
internal/history/          SQLite history (v0.3)
internal/trash/            index, restore, retention
internal/engine/           Engine interface, result types, fake
internal/engine/rclonecmd/ rclone subprocess implementation
internal/provider/         Provider interface, registry
internal/provider/rclone/  generic rclone-remote provider
internal/provider/icloud/  iCloud specifics (auth)
internal/platform/         interfaces
internal/platform/linux/   systemd, D-Bus notify, libsecret, XDG
internal/platform/windows/ Run key, notifications, Credential Manager, volumes, Explorer menu (v1.2.0)
internal/ipc/              API types, server, client
extensions/nautilus/       cloudferry.py + icons
app/                       Wails desktop app (v0.5)
app/internal/bridge/       what the frontend can call; talks to the daemon
app/internal/update/       finds, downloads and installs new versions (v1.1.0)
packaging/                 systemd unit, RPM spec, Flatpak manifest
packaging/windows/         Inno Setup script and its build (v1.2.0)
docs/                      PRD, ARCHITECTURE, TASKS, DECISIONS, CHANGELOG, API, reports/, spikes/
```

## 10. Safety, by construction

| Invariant (PRD §4.1) | Where it is enforced |
|---|---|
| I1 never auto re-link | Only the `link` command path can build a resync request; the syncer's request type has no such field |
| I2 failure ≠ empty remote | Engine classifies errors; access-check marker file must be found on both sides |
| I3 local removals go to trash | Every bisync request carries a trash dir; the engine refuses to build a request without one |
| I4 delete guard | Passed on every run; `Blocked` state leaves only by user action |
| I5 one sync per pair | Syncer single-flight + cross-process lock file |
| I6 journal cleared only after success | Entries carry a sequence number; acknowledgement is "up to the sequence at sync start" |
| I7 no deletes outside own dirs | Trash purge and restore resolve and check paths against their root |
| I8 conflicts keep both | `--conflict-resolve newer --conflict-loser num`; verified by end-to-end tests |

## 11. Windows (v1.2.0, D-079 to D-085)

The daemon, the engine and the app are the same programs. Only what the system does differently is separate, in files that end in `_windows.go`.

| Topic | How |
|---|---|
| Who starts the daemon | The app, started at sign-in by the user's `Run` key with `--background`. It starts the daemon without a window and again if it ends unexpectedly (three times in ten minutes). There is no Windows service. |
| One daemon | The daemon holds the lock `+daemon.lock` in the run folder. A second one ends with exit code 1 before it takes a pair lock. |
| Locks | `LockFileEx` on a byte far behind the text, for pairs, the daemon and the journal (`<journal>.lock`). |
| Stopping | `cloudferry service stop` sets an event of the daemon. rclone gets Ctrl+Break first and is ended after the usual time. A job object ends rclone if the daemon dies. |
| Watching | One watch on the top folder, so that the folders in it can be renamed and deleted. |
| API socket | The same unix socket, in `%LOCALAPPDATA%\CloudFerry\run`. |
| Updates | The setup writes `update.pending`, replaces all programs, then removes it. While the file is there the app, `run`, `sync` and `link` refuse. |

**Before every sync, first link and re-link** (`internal/engine/rclonecmd`), because Windows takes two spellings of a name for one file and rclone does not:

1. List the cloud, and stop if two names fold together or the two sides spell a name differently (`names.go`).
2. Rewrite bisync's records if both sides changed a spelling alike (`respell.go`), and wait if a changed file is held open (`held.go`).
3. List the PC and write filter rules for what may appear after this check: short names and left-out items always; then either `--ignore-case-sync`, or, where names look alike to rclone, rules for other spellings (`gap.go`).
4. Look for junctions again, then start bisync.
5. Read bisync's list of changes and end rclone if a new spelling shows up there (`renamed.go`). This is a race with rclone's first write, an extra net and not a guarantee (D-084).
