# #11 Tray icon at login (FR-47)

Status: approved by Arkan, 2026-12-29 (D-078).

## Intent
After logging in, the user sees the tray icon, and with it the sync status, without opening anything. Extends #5 (`docs/specs/5-start-at-login.md`), which starts only the background service.

## Goals
- The existing switch "Start CloudFerry when I log in" (on by default) controls both the service and the tray icon. There is no second switch.
- No window opens at login. Opening CloudFerry from the app menu, or the tray menu, shows it.
- Upgrades get the tray icon at the next login. An explicit "off" stays off.

Non-goals: installing the GNOME AppIndicator extension; other desktops' own autostart lists. Anti-goals: a window that pops up at login; a second CloudFerry; a test copy that writes into the user's real autostart folder.

## Approaches
1. **An autostart entry that is installed with the app**, and a user file that switches it off. Works at the first login after an upgrade, on every desktop. **Chosen** (tech lead's call).
2. The daemon writes the entry when it starts: after an upgrade from 1.0.0 no daemon starts at login, and an entry written during a login only counts at the next one.
3. A second systemd user unit for the app: must wait for the graphical session, which desktops signal differently.

## Design
- **Packages** (`.deb`, `.rpm`, Arch, the spec file) install `/etc/xdg/autostart/io.github.arkanarsalan.cloudferry.desktop`: `Exec=cloudferry-app --background`, `TryExec=cloudferry-app`.
- **`.tar.gz` and source installs:** `scripts/install.sh` writes the same entry, with full paths, to `$XDG_CONFIG_HOME/autostart/`, but only if no file of that name is there. `scripts/uninstall.sh` removes it.
- **The switch.** Off: the daemon writes the user file with `Hidden=true`, which overrides the installed entry. On: it removes that file if the package's entry exists, else it writes the full entry (the path of `cloudferry-app` next to the running `cloudferry`; no app there, no entry). Only on a change of the switch, never at daemon start, so a change made in the desktop's own startup settings is respected. Only when the daemon runs as the installed service (`Managed()`). `cloudferry service install` puts the choice back to on, including this file.
- A failure to write is reported in the existing `note` of `PUT /v1/startup`; the service part is still applied.
- **`cloudferry-app --background`:** the window is created hidden. A second launch without the flag shows it; with the flag it does nothing. The app starts the service if it is not running, as today. This also closes the known gap of #5: after an upgrade of the `.deb` from 1.0.0, syncing now starts at the next login.
- Arch: 1.0.0 enabled the service globally and the new install script does not run on an Arch upgrade. The package needs a post-upgrade script that removes the global enable, otherwise "off" has no effect.
- Settings text under the switch: "Keeps your files syncing in the background and shows the tray icon after you sign in to your computer."
- `.github/workflows/release.yml`: the install tests expect the service to be enabled globally, which #5 ended. They must fail when it is enabled (written as `if ...; then exit 1; fi`), and check that the autostart entry exists. Without this the v1.1.0 release fails.

## Tests
Switch off and on with and without the package's entry; daemon start changes nothing; an unmanaged daemon writes nothing; no app, no entry; write failure becomes a note; `install.sh` keeps an existing file; flag parsing; second launch with and without the flag.

## Limits
Without tray support on the desktop the app runs without a visible icon; the app menu still opens it. The app uses memory while it runs; "Quit" in the tray ends it until the next login, and syncing goes on.
