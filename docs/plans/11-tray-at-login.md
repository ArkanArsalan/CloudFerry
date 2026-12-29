# Tray Icon at Login Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task, with the project's own agents (CLAUDE.md "Dispatch rules"). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** With "Start CloudFerry when I log in" on, the tray icon appears at login without a window (#11).

**Architecture:** Packages install an autostart entry in `/etc/xdg/autostart`; a file of the same name in the user's autostart folder overrides it. The daemon's existing start-at-login switch writes that user file on a change only. The app gets a `--background` flag that creates its window hidden.

**Tech Stack:** Go (`cmd/cloudferry`, `internal/platform`, `app/`), Wails v3, bash, nfpm, RPM spec.

**Spec:** `docs/specs/11-tray-at-login.md`

## Global Constraints
- File name everywhere: `io.github.arkanarsalan.cloudferry.desktop`. System folder `/etc/xdg/autostart`, user folder `$XDG_CONFIG_HOME/autostart` (default `~/.config/autostart`).
- Only a daemon that runs as the installed service (`Managed()`) writes the user file, and never at daemon start.
- Tests never touch the real autostart folder, systemd or the installed CloudFerry: temporary `HOME`/`XDG_*`, fake `systemctl`.
- `GOOS=windows go vet ./...` passes. No new dependency.
- Commits: Conventional Commits, body `Refs #11`.

## Review Focus
1. The user disabled the entry in the desktop's settings (`Hidden=true` or `X-GNOME-Autostart-enabled=false`): a daemon restart and an update leave it so. Pinned in Task 1.
2. The path of the app contains a space or `%`: the entry still starts it. Pinned in Task 1.
3. `~/.config/autostart` is missing, or is a read-only folder: created, or reported in the note while the service part is applied. Pinned in Task 1.
4. The user opens CloudFerry from the menu while the hidden copy runs: the window shows. Pinned in Task 2.
5. Login with the entry while the app already runs: no window pops up. Pinned in Task 2.

---

### Task 1: The entry, the switch and the packages  `backend`, not small
**Files:**
- Create: `internal/platform/linux/autostart_linux.go`, `internal/platform/linux/autostart_linux_test.go`, `packaging/desktop/cloudferry-autostart.desktop`, `packaging/nfpm/postupgrade-arch.sh`
- Modify: `internal/platform/platform.go` (`ServiceManager`), its stubs, `internal/platform/linux/service_linux.go`, `cmd/cloudferry/startup.go`, `cmd/cloudferry/cmd_service.go`, `scripts/install.sh`, `scripts/uninstall.sh`, `packaging/make-release.sh`, `packaging/nfpm/nfpm.yaml`, `packaging/rpm/cloudferry.spec`, `.github/workflows/release.yml`, `app/frontend/src/Startup.tsx` (text only), `docs/API.md`, `docs/ARCHITECTURE.md`, `docs/INSTALL.md`
- Test: `cmd/cloudferry/startup_test.go`, `internal/platform/linux/autostart_linux_test.go`

**Interfaces:**
- Produces: `ServiceManager.SetTrayAutostart(on bool) error` and `ServiceManager.RemoveTrayAutostart() error`; `linux.Service` fields `AutostartDir string` (user folder), `SystemAutostartDir string` (default `/etc/xdg/autostart`), `App func() (string, error)` (nil: `cloudferry-app` next to `os.Executable()`; not found is `fs.ErrNotExist`). `cloudferry service refresh`: writes the unit file for the running binary when it is CloudFerry's own, runs `daemon-reload`, keeps `startup.json`, starts or enables nothing.

- [ ] Step 1: tests in `autostart_linux_test.go`:
  - `TestTrayAutostartOff`: writes the user file with `Hidden=true`, with and without a system entry, also over an existing file; creates the folder.
  - `TestTrayAutostartOnWithSystemEntry`: removes the user file; no file is no error.
  - `TestTrayAutostartOnWithoutSystemEntry`: full entry with `Exec="<path>" --background` and `TryExec=<path>`; a path with a space, `%`, `"` and `$` is escaped by the desktop entry rules (`%%` in Exec, unescaped percent in TryExec); no app: no file, no error.
  - `TestTrayAutostartUnwritable`: the folder cannot be created: error.
- [ ] Step 2: tests in `startup_test.go`: `set(false)`/`set(true)` on a managed daemon call `SetTrayAutostart` after `SetEnabled`, and also when `SetEnabled` failed; its failure gives the note `Could not change the tray icon at login: <error>` and is no API error; both failing: both texts, joined by `; `; unmanaged: not called; `applySaved()` never calls it. `service install` calls `SetTrayAutostart(true)`, a failure is a warning; `service uninstall` calls `RemoveTrayAutostart()`; `service refresh` keeps an off choice, calls neither enable nor start, and refuses a unit file without the marker.
- [ ] Step 3: run them, expect FAIL; implement; expect PASS. File writes are atomic (temp file and rename), mode 0644.
- [ ] Step 4: packaging. `cloudferry-autostart.desktop`: `Type=Application`, `Name=CloudFerry`, `Comment=Shows the CloudFerry tray icon`, `Exec=cloudferry-app --background`, `TryExec=cloudferry-app`, `Icon=cloudferry`, `Terminal=false`, `X-GNOME-Autostart-enabled=true`. nfpm installs it to `/etc/xdg/autostart/io.github.arkanarsalan.cloudferry.desktop` (type `config`); the spec file does so in the `app` package (`%config(noreplace)`); the release tarball carries it in `packaging/desktop/`. `install.sh` writes the user file with full paths only when none exists and `/etc/xdg/autostart` has none, before `service install`; with `CLOUDFERRY_UPDATE=1` in the environment it runs `cloudferry service refresh` in place of `service install` and does not touch an existing autostart file. `uninstall.sh` removes the user file. `postupgrade-arch.sh` runs `systemctl --global disable cloudferry.service` and is set as the Arch `postupgrade` script.
- [ ] Step 5: `release.yml`: in the four package tests replace both global checks by `if systemctl --global is-enabled cloudferry.service; then exit 1; fi` and `test -f /etc/xdg/autostart/io.github.arkanarsalan.cloudferry.desktop`. Check the YAML with a parser and the scripts with `bash -n` and `sh -n`; run `install.sh --dry-run --skip-build` in a temporary HOME.
- [ ] Step 6: Settings text: `Keeps your files syncing in the background and shows the tray icon after you sign in to your computer.`
- [ ] Step 7: all checks (CLAUDE.md "Finish" 1), UI tests and build; commit `feat(packaging): start the tray icon at login`.

### Task 2: Start hidden  `backend`, small
**Files:**
- Modify: `app/launch.go`, `app/main.go`; Test: `app/launch_test.go`

**Interfaces:**
- Produces: `func background(args []string) bool` in `app/launch.go`: true if any argument after the program name is exactly `--background`.

- [ ] Step 1: `TestBackground`: `[]string{"app"}` false; `{"app","--background"}` true; `{"--background"}` false; `{"app","--view=signin","--background"}` true; `parseLaunch` ignores the flag.
- [ ] Step 2: `func showSecond(args []string) bool` = `!background(args) || parseLaunch(args).View != ""`, with a test for each of the four combinations.
- [ ] Step 3: `main.go`: `WebviewWindowOptions.Hidden = background(os.Args) && parseLaunch(os.Args).View == ""`; `OnSecondInstanceLaunch` calls `show()` only if `showSecond(d.Args)`.
- [ ] Step 4: `cd app && CGO_ENABLED=0 go test -tags purego ./...`, `go vet`; commit `feat(ui): start hidden in the tray`.
