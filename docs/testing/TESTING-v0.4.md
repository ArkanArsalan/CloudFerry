# Testing CloudFerry v0.4 (Nautilus integration) on Fedora

Use the throwaway pair from `docs/testing/TESTING-v0.1.md` (for example `~/CloudFerryTest`), with the daemon running (`cloudferry run`, or the service). Never use real documents.

## 1. Install

```bash
sudo dnf install nautilus-python
cd ~/CloudFerry-build && git pull && make build
./bin/cloudferry integration install
./bin/cloudferry integration status      # expect: installed, nautilus-python: present
nautilus -q                              # then open Nautilus again
```

Expect: install prints the next steps and does not run sudo or restart Nautilus. If a file of the same name that CloudFerry did not write exists, install refuses and says which.

## 2. Emblems and column

Open `~/CloudFerryTest`. Each file should show a small emblem:

| State | Emblem | Column "Sync status" |
|---|---|---|
| synced | green check | Synced |
| syncing | blue arrows | Syncing… |
| pending | grey clock | Waiting to sync |
| conflict | orange warning | Conflict |
| error | red cross | Error |
| outside any pair / ignored | none | empty |

Folders show the worst state below them. Right-click the column header (list view) and enable "Sync status" if it is not shown.

## 3. Live refresh

1. In a terminal: `echo more >> ~/CloudFerryTest/notes.txt`.
2. With the folder open, the emblem should go pending, then syncing, then synced, within a few seconds, without pressing F5.

## 4. Daemon stopped

Stop the daemon (Ctrl+C, or `systemctl --user stop cloudferry`). Within a moment all emblems disappear and the column is empty. Nautilus must stay responsive. Start it again: emblems come back.

## 5. Right-click menu

Right-click a file, a folder, and the empty background inside the pair. There is one "CloudFerry" submenu; outside the pair there is none.

- Sync now (all three places): triggers a sync (`cloudferry status` shows it, or watch the emblem).
- Open in iCloud (file, folder): opens icloud.com Drive in the browser.
- Pause syncing / Resume syncing (background only): flips the pair (`cloudferry status` says paused).
- Show conflict versions (only on a file in conflict and on its `.conflictN` copy): opens the desktop app (it opens on its normal view, the Conflicts tab is one click). Not shown if `cloudferry-app` is not installed. To make a conflict, change the same file on both sides before a sync.

## 6. Uninstall

```bash
./bin/cloudferry integration uninstall
nautilus -q
```

Expect: emblems, column and menu are gone; your files are untouched.

## Report back (UNVERIFIED so far)

- Do emblems draw in grid view? In list view? Are they readable at the default icon size?
- Does the "Sync status" column appear and update?
- Does the menu appear in Nautilus 51 (background and file)? Any lag when opening a big folder?
- Does "Open in iCloud" open the browser?
- Any message in `journalctl --user -t nautilus` or `nautilus` run from a terminal mentioning cloudferry?
