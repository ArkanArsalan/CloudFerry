# Spike T-0.6.3: Flatpak (FR-32)

Status: desk study plus a draft manifest. `flatpak` 1.18.4 is installed here, `flatpak-builder` is not, so the
manifest build is **UNVERIFIED**. Nothing was installed (no sudo, no runtimes). Claims come from reading the code
(D-035, D-038, `internal/platform/linux`, `app/internal/bridge`) and from known Flatpak behavior; CHECK marks what
needs a real run.

## 1. Runtime and purego
- `org.gnome.Platform` ships GTK 4 and `libwebkitgtk-6.0`. Use the newest runtime that has WebKitGTK 6.0
  (CHECK the version with `flatpak remote-info flathub org.gnome.Platform//<v>`; the manifest has a TODO).
  The KDE runtime is the wrong choice (no GTK 4 / WebKitGTK).
- purego `dlopen`s the GTK 4 and WebKitGTK 6.0 libraries by soname; inside the sandbox the runtime's libraries are
  on the loader path, so loading should work. The binary is static (`CGO_ENABLED=0`). CHECK: not yet run in a runtime.
- WebKit's own web-process sandbox is replaced by the Flatpak sandbox (WebKitGTK detects it). Wails serves assets
  in-process, so no network is needed. Risk: low to medium.

## 2. App-only Flatpak (daemon from the RPM on the host)
| Need | finish-arg / mechanism |
|---|---|
| Window, GPU | `--socket=wayland --socket=fallback-x11 --device=dri --share=ipc` |
| Host daemon socket | `--filesystem=xdg-run/cloudferry`. The app builds the path from `$XDG_RUNTIME_DIR` (`/run/user/UID` in the sandbox too), so `.../cloudferry/daemon.sock` resolves with no code change. Socket is 0600, same UID. CHECK: connect through the bind mount. |
| Open folders, "Open in iCloud" | `app/internal/bridge` runs `xdg-open`; the runtime's `xdg-open` uses the OpenURI portal, no permission. A host folder path the sandbox cannot see may fail: pass `file://` URIs or add `--filesystem=home:ro`. CHECK. |
| Tray | `--talk-name=org.kde.StatusNotifierWatcher` and `--own-name=org.kde.StatusNotifierItem-*`. GNOME still needs the AppIndicator extension (same as the RPM). |
| Notifications | Sent by the daemon on the host; the app needs none (the Notification portal needs no permission anyway). |
| Single instance | Wails uses a D-Bus unique id; it should equal the app id `io.github.arkanarsalan.cloudferry`. CHECK in `app/`. |

Verdict: feasible, about 8 finish-args, probably no code change (maybe the Wails unique id).

## 3. Daemon inside the Flatpak: verdict NO
- **systemd user unit:** not possible from the sandbox (no host systemd). Autostart would use the Background portal
  (`RequestBackground` with autostart), which a GUI app calls, so the daemon would run inside or be spawned by the app.
  No restart-on-failure, no `network-online` ordering; sync stops if the app is not started at login.
- **rclone:** bundling is easy (a Go module in the manifest, version pinned by us, which suits the 1.75.x pin).
- **Sync folder:** needs `--filesystem=home`. A portal-granted folder is a document-portal FUSE path, which
  `CheckSyncDir` rejects and which breaks rename/inotify semantics. `home` removes most of the sandbox's value and
  Flathub reviewers dislike it.
- **Secret Service:** `--talk-name=org.freedesktop.secrets` (or the Secret portal) works, but `secrets_linux.go`
  runs the `secret-tool` binary, which is not in the GNOME runtime: it must be bundled or replaced by D-Bus code.
  The key for `rclone.conf` (D-035) would not be shared with a host daemon: two separate setups, no migration.
- **inotify:** works on host files that are bind-mounted into the sandbox (same inodes).
- **Mount check (data safety):** `CheckSyncDir` reads `/proc/self/mountinfo`, which in a Flatpak is the sandbox's
  mount namespace, not the host's. It fails closed only if the table is unreadable, not if it is incomplete. A
  host FUSE mount (rclone mount, gvfs, network share) that is not visible or is shown differently in the sandbox could
  be accepted. Document-portal paths show up as `fuse.portal`, which is rejected (safe). So the answer is: it works
  safely only for paths whose mounts are visible in the sandbox, and that cannot be guaranteed. Before any
  Flatpak daemon ships, add a sandbox-independent check (for example `statfs` f_type on the path, FUSE magic
  `0x65735546`) and test it. Today the answer is: do not trust it.
- **Verdict:** a full Flatpak is not recommended: no systemd supervision, `--filesystem=home`, `secret-tool`
  to bundle, and a weaker mount check (I-level data-safety risk).

## 4. Nautilus extension
Confirmed: host Nautilus loads host files (`~/.local/share/nautilus-python/extensions`, `/usr/share/nautilus-python/...`)
and emblems from host icon dirs. A Flatpak cannot provide them. Users get it from the RPM sub-package
`cloudferry-nautilus` (or the per-user `cloudferry integration install` run on the host; a sandboxed app should not
get write access to `~/.local/share` for that).

## 5. Recommendation
**No Flatpak for now.** The daemon, the systemd unit and the Nautilus extension must be on the host anyway, so an
app-only Flatpak adds a second install path and two update channels (app and daemon must match the API version), with
no gain on Fedora. If Arkan wants one later: app-only with the draft manifest `packaging/flatpak/io.github.arkanarsalan.cloudferry.yml`
plus an API version check in the app. Risks: (1) app/daemon version skew; (2) purego/WebKit loading in the sandbox
untested; (3) the `xdg-run` and maybe `home:ro` permissions draw reviewer attention; (4) Flathub needs offline vendored
sources and a license (PRD Q9 open); (5) the tray needs the AppIndicator extension on GNOME.
Next step if wanted: install `flatpak-builder` and the GNOME Platform/Sdk at user level, build the draft, run it
against a fake daemon socket.
