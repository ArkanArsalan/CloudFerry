# Installing CloudFerry

Target: Fedora 45 (x86_64). The RPM is split into three packages:

| Package | What it has | Needs |
|---|---|---|
| `cloudferry` | `cloudferry` command, sync daemon, systemd user unit | `rclone` (1.69 or newer; tested with 1.75.x) |
| `cloudferry-app` | desktop app: window, tray icon, connect iCloud | `gtk4`, `webkitgtk6.0` |
| `cloudferry-nautilus` | emblems, "Sync status" column, right-click actions in Files | `nautilus-python` |

`cloudferry` recommends the other two, so `dnf install cloudferry` pulls them in unless you pass `--setopt=install_weak_deps=False`.

## 1. From COPR

`<fas-user>` is the Fedora account that owns the COPR project (filled in when the project is published).

```
sudo dnf copr enable <fas-user>/cloudferry
sudo dnf install cloudferry cloudferry-app cloudferry-nautilus
```

## 2. From a local RPM

Build it (needs `rpm-build`, Go 1.27, node 22 with npm, network for the first build):

```
sudo dnf install rpm-build
make rpm                     # dist/rpmbuild/RPMS/*/cloudferry-*.rpm
sudo dnf install dist/rpmbuild/RPMS/x86_64/cloudferry-*.rpm dist/rpmbuild/RPMS/noarch/cloudferry-nautilus-*.rpm
```

`make rpm` builds from the last commit (`git archive HEAD`), not from uncommitted changes.

## 3. From source (one command, no sudo)

Needs `rclone` 1.69 or newer, and to build: `golang` (the version in `go.mod`), `nodejs` and `npm`. The app also needs `gtk4` and `webkitgtk6.0` at run time (usually already installed). `nautilus-python` is optional.

```
git clone https://github.com/ArkanArsalan/CloudFerry.git && cd CloudFerry
scripts/install.sh            # same as: make install
```

What the script does, in order:

1. Refuses to run as root. Checks for Fedora, `go`, `node`, `npm` and `rclone` (and the rclone version). If something is missing it prints the exact `sudo dnf install ...` line and stops. With `--deps` it shows that line and runs it with sudo.
2. Builds `bin/cloudferry` and the app (`make build app`, which installs the Wails build tool with `make app-deps` if `wails3` is not found; this needs network the first time).
3. Installs `cloudferry` and `cloudferry-app` into `~/.local/bin`, the menu entry `cloudferry-app.desktop` (with the full path to the app) into `~/.local/share/applications` and the icon into `~/.local/share/icons/hicolor/scalable/apps`.
4. Writes `~/.config/autostart/io.github.arkanarsalan.cloudferry.desktop`, which starts the app hidden in the tray at login, unless that file (or the package's entry in `/etc/xdg/autostart`) already exists.
5. Runs `cloudferry service install`: a per-user systemd unit that runs the binary in `~/.local/bin`, starts it now and at every login. It also sets "Start CloudFerry when I log in" back to on, including the tray icon. With `CLOUDFERRY_UPDATE=1` in the environment it runs `cloudferry service refresh` instead: the unit file is updated, the setting stays and nothing is started.
6. Nautilus: asks whether to run `cloudferry integration install` (only if `nautilus-python` is present and you are at a terminal), or does it with `--nautilus`, or skips it with `--no-nautilus`. Then run `nautilus -q` once.

Running it again is safe: it rebuilds and replaces the files. Other options: `--no-service`, `--skip-build` (use the binaries already built), `--dry-run` (show everything, change nothing), `make install ARGS="--nautilus"`.

Make sure `~/.local/bin` is on your `PATH` to use `cloudferry` in a terminal (Fedora's default `~/.bashrc` does this at the next login). The menu entry works either way.

Manual steps instead of the script:

```
make build
make app-deps && make app
./bin/cloudferry service install        # per-user systemd unit (uses the path of this binary)
./bin/cloudferry integration install    # per-user Nautilus extension (needs nautilus-python)
```

## After installing

RPM install only: start the sync daemon (it then also starts at every login). The install script does this for you.

```
systemctl --user enable --now cloudferry.service
```

Then open **CloudFerry** from the app grid and connect iCloud. The setup syncs your home folder in home mode: nothing moves until you switch a folder on, and only the folders you choose are synced with the iCloud folder `Fedora Link` (you can change that name). No `rclone config` is needed: CloudFerry keeps its own encrypted rclone config.

To sync a folder of your home folder (for example Documents) with `Fedora Link/Documents`, switch it on in the app (Home folders screen) or from a terminal:

```
cloudferry folders home <pair>                  # list your home folders and which ones sync
cloudferry folders home on <pair> Documents     # preview, then confirm (or --yes)
cloudferry folders home off <pair> Documents    # stop; local and cloud copies stay as they are
```

Folders you do not switch on never leave the laptop. Restart Nautilus once to load the extension: `nautilus -q`.

The package ships the unit, the extension and the autostart entry of the app (`/etc/xdg/autostart/io.github.arkanarsalan.cloudferry.desktop`) system-wide. The tray icon appears from the next login; the Settings switch "Start CloudFerry when I log in" turns it off together with the service. Do not also run `cloudferry service install` or `cloudferry integration install`: with the package present they print "Not needed" (`service install` also puts "Start CloudFerry when I log in" back to on). If you used them earlier (from source), run `cloudferry service uninstall` and `cloudferry integration uninstall` first, so the per-user copies do not shadow or double the packaged ones. If "Start CloudFerry when I log in" was off, switch it off again after installing the package (in Settings: on, then off), because `service uninstall` removes the file that keeps the tray icon from starting.

## Upgrade

From source: `git pull && scripts/install.sh --no-nautilus` (it replaces the programs and restarts nothing by itself; then `systemctl --user restart cloudferry.service`).

RPM:

```
sudo dnf upgrade cloudferry     # or: dnf install the new local RPMs
systemctl --user restart cloudferry.service
nautilus -q
```

The package does not restart a running daemon for you (it is a per-user service). Pending changes are in the journal and survive the restart.

## Uninstall

Installed with `scripts/install.sh`:

```
scripts/uninstall.sh                    # same as: make uninstall
scripts/uninstall.sh --purge-settings   # also settings, state and TRASH (asks you to type "delete")
```

This removes the service, the two programs, the menu entry, the autostart entry, the icon and the Nautilus extension. It never removes your synced folders, and without `--purge-settings` it keeps settings, state and trash (see the table below). Use `--dry-run` to see what it would do.

Installed from the RPM:

```
systemctl --user disable --now cloudferry.service
sudo dnf remove cloudferry cloudferry-app cloudferry-nautilus
nautilus -q
```

What stays behind (all per user, none of it is removed by the package):

| What | Where | Remove? |
|---|---|---|
| Your synced folders | the local folders you chose | Never removed. They are your files. |
| Your cloud files | iCloud Drive, folder `Fedora Link` (or the name you chose) | Never touched. |
| `.cloudferry-marker` files | one in every home folder you switched on, and one in the cloud folder (`Fedora Link`) | Small files that CloudFerry uses to recognise a folder it syncs (a safety check against an empty or lost folder). Safe to delete after you have stopped CloudFerry and switched the folders off; leaving them does no harm. |
| Config and private rclone config (encrypted) | `~/.config/cloudferry/` | Safe to delete once you do not need the pairs. |
| State, journal, history, rclone bisync listings | `~/.local/state/cloudferry/` | Safe to delete. A new install starts with a fresh first-link preview. |
| Trash (files CloudFerry removed locally, kept 30 days) | `~/.local/share/cloudferry/trash/` | **Look first.** This is the only copy of files that sync removed. Restore what you want with `cloudferry trash list` and `cloudferry trash restore`, or copy them out by hand. |
| Key for the encrypted rclone config | login keyring (libsecret), entry labelled CloudFerry | Delete it after the config is gone. Open Passwords and Keys (Seahorse), search for CloudFerry, delete that one entry. Deleting the key first makes `rclone.conf` unreadable. Or from a terminal: `secret-tool clear application cloudferry kind rclone-config-key`. |
| Your choice for the tray icon at login | `~/.config/autostart/io.github.arkanarsalan.cloudferry.desktop` (only if you changed the switch or used `service install`) | Safe to delete. |
| Per-user copies, only if you used `service install` / `integration install` | `~/.config/systemd/user/cloudferry.service`, `~/.local/share/nautilus-python/extensions/cloudferry_nautilus.py`, `~/.local/share/icons/hicolor/scalable/emblems/emblem-cloudferry-*.svg` | Run `cloudferry service uninstall` and `cloudferry integration uninstall` before removing the package. |

Safe order for a full clean-up: stop the service, check the trash, remove the package, delete the config and state directories, then delete the keyring entry. Never delete the synced folders or the iCloud folder as part of this.
