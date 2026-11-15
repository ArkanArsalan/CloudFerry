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

## 3. From source (no package)

```
make build                   # bin/cloudferry
make app-deps && make app    # optional: app/build/bin/cloudferry-app
sudo dnf install rclone
./bin/cloudferry service install        # per-user systemd unit
./bin/cloudferry integration install    # per-user Nautilus extension (needs nautilus-python)
```

## After installing

```
systemctl --user enable --now cloudferry.service   # start the sync daemon (and at every login)
```

Then open **CloudFerry** from the app grid and connect iCloud. The setup syncs your home folder in home mode: nothing moves until you switch a folder on, and only the folders you choose are synced with the iCloud folder `Fedora Link` (you can change that name). No `rclone config` is needed: CloudFerry keeps its own encrypted rclone config.

To sync a folder of your home folder (for example Documents) with `Fedora Link/Documents`, switch it on in the app (Home folders screen) or from a terminal:

```
cloudferry folders home <pair>                  # list your home folders and which ones sync
cloudferry folders home on <pair> Documents     # preview, then confirm (or --yes)
cloudferry folders home off <pair> Documents    # stop; local and cloud copies stay as they are
```

Folders you do not switch on never leave the laptop. Restart Nautilus once to load the extension: `nautilus -q`.

The package ships the unit and the extension system-wide. Do not also run `cloudferry service install` or `cloudferry integration install`: with the package present they print "Not needed" and change nothing. If you used them earlier (from source), run `cloudferry service uninstall` and `cloudferry integration uninstall` first, so the per-user copies do not shadow or double the packaged ones.

## Upgrade

```
sudo dnf upgrade cloudferry     # or: dnf install the new local RPMs
systemctl --user restart cloudferry.service
nautilus -q
```

The package does not restart a running daemon for you (it is a per-user service). Pending changes are in the journal and survive the restart.

## Uninstall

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
| Per-user copies, only if you used `service install` / `integration install` | `~/.config/systemd/user/cloudferry.service`, `~/.local/share/nautilus-python/extensions/cloudferry_nautilus.py`, `~/.local/share/icons/hicolor/scalable/emblems/emblem-cloudferry-*.svg` | Run `cloudferry service uninstall` and `cloudferry integration uninstall` before removing the package. |

Safe order for a full clean-up: stop the service, check the trash, remove the package, delete the config and state directories, then delete the keyring entry. Never delete the synced folders or the iCloud folder as part of this.
