# Update Button Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task, with the project's own agents (CLAUDE.md "Dispatch rules"). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An Update button that downloads, checks and installs a newer release and restarts CloudFerry (#12).

**Architecture:** A new package `app/internal/update` without any Wails import holds everything: finding a release, how CloudFerry was installed, the download and the update as one state machine. The app wires it to the bridge, the tray and its own restart; the frontend only shows its state.

**Tech Stack:** Go standard library, Wails v3, React/TS.

**Spec:** `docs/specs/12-update-button.md`

## Global Constraints
- Releases only from `https://api.github.com/repos/ArkanArsalan/CloudFerry/releases?per_page=20`; User-Agent `CloudFerry`; nothing about the user is sent. Files only from `https://github.com/ArkanArsalan/CloudFerry/releases/download/<tag>/`; redirects only to HTTPS.
- At most 200 MB for the file, 1 MB for other answers. Download folder: new, 0700, in the user's cache folder; always removed.
- No checksum match, no install. Commands run without a shell.
- No test, and no copy with `CLOUDFERRY_APP_DEV` set, contacts GitHub or runs `pkexec`, a package manager, `systemctl` or `install.sh`: commands, HTTP and paths are injected.
- No new Go or npm dependency. Existing look (DESIGN.md), light and dark.
- Commits: Conventional Commits, body `Refs #12`.

## Review Focus
1. The user closes the window while it installs: the install finishes and the app still restarts. Pinned in Task 2.
2. The computer sleeps or goes offline during the download: a clear failure, the old version runs, "Try again" works. Pinned in Task 2.
3. A release whose packages are still being uploaded (no file for this system, or no `SHA256SUMS`): no update is offered yet. Pinned in Task 1.
4. GitHub answers 403 (rate limit): the automatic check stays silent, the manual one says "Could not check for updates. Try again later." Pinned in Task 1.
5. The daemon does not answer while the app decides whether work is running: treated as not busy. Pinned in Task 2.

---

### Task 1: Find a newer release and how CloudFerry was installed  `backend`, not small
**Files:**
- Create: `app/internal/update/version.go`, `release.go`, `install.go` and their tests

**Interfaces (package `update`):**
```go
type Version struct{ Major, Minor, Patch, RC int; Pre bool }
func ParseVersion(s string) (Version, bool) // "1.2.0", "v1.2.0", "1.2.0-rc1", "v1.2.0-rc1", "1.2.0-1" (RPM release, not a pre-release); all else false
func (v Version) Less(o Version) bool       // 1.2.0-rc1 < 1.2.0-rc2 < 1.2.0
func (v Version) String() string            // "1.2.0", "1.2.0-rc1"

type Kind string // "deb", "dnf", "zypper", "pacman", "tarball", "" (unknown)
type Runner func(ctx context.Context, name string, args ...string) (out string, code int, err error)
func Detect(ctx context.Context, appPath, home string, look func(string) (string, error), run Runner) Kind

type Release struct{ Version Version; Tag, PageURL, FileURL, FileName, SumsURL string; Size int64 }
type Finder struct{ Client *http.Client; URL string }
func (f Finder) Newer(ctx context.Context, cur Version, k Kind) (*Release, error) // nil, nil: none
```
- [ ] Step 1: `TestParseVersion`, `TestVersionLess`: the forms above; false for `dev`, ``, `v1.2.0-5-gabc123`, `v1.2.0-rc1-3-gabc`, `1.2`, `v1.2.0-dirty`.
- [ ] Step 2: `TestNewer`: highest newer version wins regardless of order; drafts ignored; a final version is offered only finals, a pre-release also pre-releases; a release without `SHA256SUMS` or without the file for `k` is skipped; `FileName` contains no `/` and the URLs start with the release prefix, else skipped; for kind "" the release is returned with an empty `FileURL`; HTTP 403, 500, broken JSON and an answer over 1 MB are errors.
- [ ] Step 3: file per kind: `deb` `cloudferry_*_amd64.deb`; `dnf`/`zypper` `cloudferry-*.x86_64.rpm`; `pacman` `cloudferry-*-x86_64.pkg.tar.zst`; `tarball` `cloudferry-*-linux-x86_64.tar.gz`. Test with the names of v1.0.0 and of an rc release.
- [ ] Step 4: `TestDetect` with a fake runner: `dpkg-query -S <path>` answers `cloudferry: <path>`; `rpm -qf --qf %{NAME} <path>` answers `cloudferry` and `dnf` or `zypper` exists (dnf first); `pacman -Qqo <path>` answers `cloudferry`; path `<home>/.local/bin/cloudferry-app` is `tarball`; another package name, a missing `pkexec` for a package kind, or any other path is "". Only on `GOARCH` amd64, else "".
- [ ] Step 5: FAIL, implement, PASS; app checks; commit `feat(ui): find newer cloudferry releases`.

### Task 2: Download, check, install  `backend`, not small
**Files:**
- Create: `app/internal/update/updater.go`, `download.go`, `apply.go` and their tests

**Interfaces:**
- Consumes: Task 1; from #11 `cloudferry service refresh` and `CLOUDFERRY_UPDATE=1` for `install.sh`.
- Produces:
```go
type Phase string // "idle","available","downloading","waiting","installing","restarting","failed","installed"
type State struct {
	Phase Phase `json:"phase"`; Current string `json:"current"`; Version string `json:"version"`
	PageURL string `json:"page_url"`; Manual bool `json:"manual"` // Manual: only the download page can help
	Done int64 `json:"done"`; Total int64 `json:"total"`; Error string `json:"error"`
	CheckedAt *time.Time `json:"checked_at"`
}
type Options struct { Current string; Kind Kind; Finder Finder; Client *http.Client; CacheDir, AppPath string
	Run Runner; Busy func() bool; Changed func(State); Relaunch func(version string) }
func New(o Options) *Updater
func (u *Updater) State() State
func (u *Updater) Check(ctx context.Context) (State, error) // manual check; error text for the user
func (u *Updater) Follow(ctx context.Context)               // after 30 s, then every 24 h; silent
func (u *Updater) Start() error // runs in the background; error if one runs or none is available
func (u *Updater) Now()         // skip waiting
func (u *Updater) Cancel()      // while downloading or waiting only
```
- [ ] Step 1: tests, download: right file and sum; wrong sum, name missing in `SHA256SUMS`, more bytes than 200 MB or than announced, HTTP error, broken connection, redirect to `http://`: phase `failed`, no install command, folder removed. The checksum is computed from the file on disk after it is closed.
- [ ] Step 2: tests, commands: exact argv per kind: `pkexec apt-get install -y -o DPkg::Lock::Timeout=60 <file>`, `pkexec dnf install -y <file>`, `pkexec zypper --non-interactive install --allow-unsigned-rpm <file>`, `pkexec pacman -U --noconfirm <file>`; tarball: unpacked with `archive/tar` into the private folder (no absolute path, no `..`, no links that leave it, at most 500 MB), then `env CLOUDFERRY_UPDATE=1 <dir>/install.sh --no-nautilus`. Exit 126: "You cancelled the password." 127: "You are not allowed to install programs on this computer." Any other failure: the last line of the output, at most 300 characters.
- [ ] Step 3: tests, result: success is decided only by `<dir of AppPath>/cloudferry version` printing the expected version, whatever the exit code (zypper 102/103/106); then `systemctl --user daemon-reload` and `systemctl --user restart cloudferry.service`, then `Relaunch`. A failed restart: phase `installed` with the error, no `Relaunch`.
- [ ] Step 4: tests, flow: busy: `waiting`, polled every 2 s (injectable) until free or `Now()`; `Cancel` while downloading and waiting goes back to `available` and removes the folder; `Cancel` while installing does nothing; a second `Start` is refused; after `failed`, `Start` works again; a context that ends (window closed) does not stop an install; `Check` during an update changes nothing. An unparsable `Current`: `Check` returns "This copy was built from source and does not update itself.", `Follow` returns at once.
- [ ] Step 5: FAIL, implement, PASS, also with `-race`; commit `feat(ui): download and install updates`.

### Task 3: Wire it into the app  `backend`, not small
**Files:**
- Create: `app/internal/bridge/update.go` and test, `app/update.go` and test
- Modify: `app/main.go`, `app/tray.go`, `app/launch.go`, `app/frontend/bindings` (generated)

**Interfaces:**
- Consumes: Task 2, `background()` of #11.
- Produces: bridge methods `UpdateState() update.State`, `CheckUpdate() (update.State, error)`, `StartUpdate() error`, `UpdateNow()`, `CancelUpdate()`, `OpenUpdatePage() error` (opens only a page below `https://github.com/ArkanArsalan/CloudFerry/releases/`); event `cloudferry:update` (data `update.State`); launch view `update` (tray item) and `updated` (after the restart).

- [ ] Step 1: tests: `Busy` is true when a pair or folder is syncing or being checked, or a Cloud tab job is running; false when the daemon does not answer. `OpenUpdatePage` refuses another address. The current version comes from `cloudferry version` next to the app. `parseLaunch` accepts `update` and `updated`.
- [ ] Step 2: dev copies (`devMode()`) get a fake: version 1.0.0, an update to 9.9.9 is available, `Start` walks through all phases in about 6 seconds, runs no command and does not restart. `CLOUDFERRY_APP_DEV_UPDATE=fail` ends in `failed`.
- [ ] Step 3: tray item `Update to <version>…` after "Sign in again…", visible only in phase `available` or `failed`; it shows the window with view `update`.
- [ ] Step 4: restart: `Relaunch` stores the version and calls `app.Quit()`; after `app.Run()` returns, `main` replaces itself with `syscall.Exec(<app path taken at start>, {"cloudferry-app", "--view=updated"}, os.Environ())`. The path is read at start, because Linux marks a replaced program as deleted. The window's "hide instead of close" hook must not stop this quit.
- [ ] Step 5: bindings regenerated; all app checks; `make app` builds; commit `feat(ui): connect updates to the app`.

### Task 4: Banner, window and Settings  `frontend`, not small
**Files:**
- Create: `app/frontend/src/Update.tsx`, `update.ts`, `update.test.ts`
- Modify: `App.tsx`, `Settings.tsx` (About), `api.ts`, `real.ts`, `mock.ts`, `store.ts`, `README.md` (Update, Privacy)

**Interfaces:** Consumes the methods and event of Task 3.

- [ ] Step 1: `update.test.ts` for `updateSteps(state)` (three or four steps with `done`/`now`/`todo`; the waiting step only when it was reached), `percent(state)`, `canCancel(state)`, and the banner rule: shown in `available` and `failed`, hidden during setup.
- [ ] Step 2: the texts of the spec, word for word: banner "CloudFerry 1.2.0 is available." with "What's new" and "Update"; window "Updating to CloudFerry 1.2.0" with "Downloaded and checked", "Waiting for the current sync to finish" and "Update now", "Installing… (your computer may ask for your password)", "Restarting", "Your files are safe. Syncing continues after the restart."; failure "The update was not installed. <reason>", "CloudFerry 1.1.0 is still running.", "Try again", "Open the download page", "Close"; phase `installed`: "The update is installed, but CloudFerry could not restart. Log out and in again to finish."; after the restart the toast "CloudFerry was updated to 1.2.0.". With `manual`, the banner has "Open the download page" in place of "Update".
- [ ] Step 3: Settings, About: "Check for updates" with the results "You have the newest version.", "CloudFerry 1.2.0 is available." and the error text.
- [ ] Step 4: the window cannot be dismissed while installing or restarting; focus moves to it and returns; progress is announced; reduced motion respected.
- [ ] Step 5: mock scenarios for every phase; looked at in light and dark; `npm test`, `npm run build`; README: the "Update" point and the privacy line of the spec; commit `feat(ui): add the update button`.
