# CloudFerry Nautilus extension

Status emblems and a "Sync status" column for files inside a CloudFerry sync pair.
Needs `nautilus-python` (API 4.x, Nautilus 49+). Read-only: it only asks the daemon for status.
With the daemon stopped nothing is shown and browsing is unaffected.

## Install

```
sudo dnf install nautilus-python      # once
cloudferry integration install        # writes the extension and icons under ~/.local/share
nautilus -q                           # then open Nautilus again
```

`cloudferry integration status` says installed, not installed or outdated. `cloudferry integration uninstall`
removes only files that carry the "Managed by CloudFerry" marker; a file of the same name without it is never
touched. The command never runs sudo and never restarts Nautilus.

## Right-click menu

One "CloudFerry" submenu, only inside a sync pair: Sync now, Open in iCloud (https only), Pause/Resume syncing
(folder background), Show conflict versions (files in conflict and conflict copies; opens the desktop app if
installed). The menu is built from memory; each action's request runs on a background thread, errors are only logged.

## Tests

`make nautilus-test` (or `python3 -m unittest discover integrations/nautilus/tests`). No Nautilus needed.
